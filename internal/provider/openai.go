package provider

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"strings"
	"time"
)

// OpenAI implements the OpenAI-compatible Chat Completions streaming API
// (OpenAI, xAI, OpenRouter, Ollama, vLLM, LM Studio).
type OpenAI struct {
	cfg    Config
	client *http.Client
}

// NewOpenAI constructs an OpenAI-compatible provider.
func NewOpenAI(cfg Config) *OpenAI {
	if cfg.BaseURL == "" {
		cfg.BaseURL = "https://api.openai.com/v1"
	}
	cfg.BaseURL = strings.TrimRight(cfg.BaseURL, "/")
	return &OpenAI{cfg: cfg, client: &http.Client{Timeout: 10 * time.Minute}}
}

func (o *OpenAI) Name() string { return "openai" }

type oaiRequest struct {
	Model       string         `json:"model"`
	Messages    []oaiMessage   `json:"messages"`
	Tools       []oaiTool      `json:"tools,omitempty"`
	Stream      bool           `json:"stream"`
	MaxTokens   int            `json:"max_tokens,omitempty"`
	Temperature float64        `json:"temperature,omitempty"`
	StreamOpts  *oaiStreamOpts `json:"stream_options,omitempty"`
}

type oaiStreamOpts struct {
	IncludeUsage bool `json:"include_usage"`
}

type oaiMessage struct {
	Role       string        `json:"role"`
	Content    string        `json:"content,omitempty"`
	ToolCalls  []oaiToolCall `json:"tool_calls,omitempty"`
	ToolCallID string        `json:"tool_call_id,omitempty"`
	Name       string        `json:"name,omitempty"`
}

type oaiToolCall struct {
	ID       string      `json:"id"`
	Type     string      `json:"type"`
	Function oaiFunction `json:"function"`
}

type oaiFunction struct {
	Name      string `json:"name"`
	Arguments string `json:"arguments"`
}

type oaiTool struct {
	Type     string `json:"type"`
	Function struct {
		Name        string         `json:"name"`
		Description string         `json:"description"`
		Parameters  map[string]any `json:"parameters"`
	} `json:"function"`
}

type oaiChunk struct {
	Choices []struct {
		Delta struct {
			Content   string `json:"content"`
			ToolCalls []struct {
				Index    int    `json:"index"`
				ID       string `json:"id"`
				Type     string `json:"type"`
				Function struct {
					Name      string `json:"name"`
					Arguments string `json:"arguments"`
				} `json:"function"`
			} `json:"tool_calls"`
		} `json:"delta"`
		FinishReason *string `json:"finish_reason"`
	} `json:"choices"`
	Usage *struct {
		PromptTokens        int `json:"prompt_tokens"`
		CompletionTokens    int `json:"completion_tokens"`
		PromptTokensDetails *struct {
			CachedTokens int `json:"cached_tokens"`
		} `json:"prompt_tokens_details"`
		CompletionTokensDetails *struct {
			ReasoningTokens int `json:"reasoning_tokens"`
		} `json:"completion_tokens_details"`
	} `json:"usage"`
}

func (o *OpenAI) ChatStream(ctx context.Context, req ChatRequest) (<-chan StreamEvent, error) {
	body := oaiRequest{
		Model:       firstNonEmpty(req.Model, o.cfg.Model),
		Messages:    toOAIMessages(req.Messages),
		Tools:       toOAITools(req.Tools),
		Stream:      true,
		StreamOpts:  &oaiStreamOpts{IncludeUsage: true},
		MaxTokens:   req.MaxTokens,
		Temperature: req.Temperature,
	}
	raw, err := json.Marshal(body)
	if err != nil {
		return nil, err
	}

	ch := make(chan StreamEvent, 64)
	go func() {
		defer close(ch)
		start := time.Now()
		retries := 0

		for attempt := 0; attempt <= 3; attempt++ {
			if ctx.Err() != nil {
				_ = sendEvent(ctx, ch, StreamEvent{Type: EventError, Error: redactErr(ctx.Err()), Retries: retries})
				return
			}
			if attempt > 0 {
				select {
				case <-ctx.Done():
					_ = sendEvent(ctx, ch, StreamEvent{Type: EventError, Error: redactErr(ctx.Err()), Retries: retries})
					return
				case <-time.After(backoff(attempt - 1)):
				}
				if !sendEvent(ctx, ch, StreamEvent{Type: EventRetry, Retries: retries}) {
					return
				}
				retries++
			}

			httpReq, err := http.NewRequestWithContext(ctx, http.MethodPost, o.cfg.BaseURL+"/chat/completions", bytes.NewReader(raw))
			if err != nil {
				_ = sendEvent(ctx, ch, StreamEvent{Type: EventError, Error: redactErr(err), Retries: retries})
				return
			}
			httpReq.Header.Set("Content-Type", "application/json")
			if o.cfg.APIKey != "" {
				httpReq.Header.Set("Authorization", "Bearer "+o.cfg.APIKey)
			}

			resp, err := o.client.Do(httpReq)
			if err != nil {
				_ = sendEvent(ctx, ch, StreamEvent{Type: EventError, Error: redactErr(err), Retries: retries})
				return
			}

			if resp.StatusCode == http.StatusUnauthorized || resp.StatusCode == http.StatusForbidden {
				b, _ := io.ReadAll(io.LimitReader(resp.Body, 4096))
				_ = resp.Body.Close()
				ae := &AuthError{Provider: "openai", Hint: "set OPENAI_API_KEY or provider.api_key in config"}
				_ = bodyBits(b)
				_ = sendEvent(ctx, ch, StreamEvent{
					Type:    EventError,
					Error:   redactErr(fmt.Errorf("%s: %s", ae.Error(), string(b))),
					Retries: retries,
				})
				return
			}

			if isRetryableStatus(resp.StatusCode) {
				_, _ = io.ReadAll(io.LimitReader(resp.Body, 4096))
				_ = resp.Body.Close()
				if attempt < 3 {
					continue
				}
				_ = sendEvent(ctx, ch, StreamEvent{
					Type:    EventError,
					Error:   redactErr(fmt.Errorf("openai http %d after retries", resp.StatusCode)),
					Retries: retries,
				})
				return
			}

			if resp.StatusCode >= 300 {
				b, _ := io.ReadAll(io.LimitReader(resp.Body, 4096))
				_ = resp.Body.Close()
				_ = sendEvent(ctx, ch, StreamEvent{
					Type:    EventError,
					Error:   redactErr(fmt.Errorf("openai http %d: %s", resp.StatusCode, string(b))),
					Retries: retries,
				})
				return
			}

			o.streamChunks(ctx, ch, resp.Body, start, retries)
			_ = resp.Body.Close()
			return
		}
	}()
	return ch, nil
}

func bodyBits(_ []byte) int { return 0 }

func (o *OpenAI) streamChunks(ctx context.Context, ch chan<- StreamEvent, body io.Reader, start time.Time, retries int) {
	var ttft int64
	scanner := bufio.NewScanner(body)
	scanner.Buffer(make([]byte, 0, 64*1024), 1024*1024)
	toolIDs := map[int]string{}
	toolNames := map[int]string{}
	started := map[int]bool{}
	var finishReason string
	gotDone := false

	for scanner.Scan() {
		line := scanner.Text()
		if !strings.HasPrefix(line, "data: ") {
			continue
		}
		payload := strings.TrimPrefix(line, "data: ")
		if payload == "[DONE]" {
			gotDone = true
			break
		}
		var chunk oaiChunk
		if err := json.Unmarshal([]byte(payload), &chunk); err != nil {
			continue
		}
		if ttft == 0 {
			ttft = time.Since(start).Milliseconds()
		}
		if chunk.Usage != nil {
			u := &Usage{
				InputTokens:  chunk.Usage.PromptTokens,
				OutputTokens: chunk.Usage.CompletionTokens,
			}
			if chunk.Usage.PromptTokensDetails != nil {
				u.CachedTokens = chunk.Usage.PromptTokensDetails.CachedTokens
			}
			if chunk.Usage.CompletionTokensDetails != nil {
				u.ReasoningTokens = chunk.Usage.CompletionTokensDetails.ReasoningTokens
			}
			_ = sendEvent(ctx, ch, StreamEvent{
				Type: EventUsage, Usage: u, TTFTMs: ttft,
				LatencyMs: time.Since(start).Milliseconds(), Retries: retries,
			})
		}
		if len(chunk.Choices) == 0 {
			continue
		}
		choice := chunk.Choices[0]
		delta := choice.Delta
		if delta.Content != "" {
			if !sendEvent(ctx, ch, StreamEvent{Type: EventTextDelta, Text: delta.Content, TTFTMs: ttft, Retries: retries}) {
				return
			}
		}
		for _, tc := range delta.ToolCalls {
			id := tc.ID
			if id == "" {
				id = toolIDs[tc.Index]
			} else {
				toolIDs[tc.Index] = id
			}
			if id == "" {
				id = fmt.Sprintf("tool_%d", tc.Index)
				toolIDs[tc.Index] = id
			}
			if tc.Function.Name != "" {
				toolNames[tc.Index] = tc.Function.Name
			}
			if !started[tc.Index] && tc.Function.Name != "" {
				started[tc.Index] = true
				if !sendEvent(ctx, ch, StreamEvent{
					Type: EventToolCallStart, ToolCall: &ToolCall{ID: id, Name: tc.Function.Name}, Retries: retries,
				}) {
					return
				}
			}
			if tc.Function.Arguments != "" || tc.Function.Name != "" {
				if !sendEvent(ctx, ch, StreamEvent{
					Type:     EventToolCallDelta,
					ToolCall: &ToolCall{ID: id, Name: tc.Function.Name, Arguments: tc.Function.Arguments},
					Retries:  retries,
				}) {
					return
				}
			}
		}
		if choice.FinishReason != nil && *choice.FinishReason != "" {
			finishReason = *choice.FinishReason
			for idx, id := range toolIDs {
				name := toolNames[idx]
				_ = sendEvent(ctx, ch, StreamEvent{Type: EventToolCallEnd, ToolCall: &ToolCall{ID: id, Name: name}, Retries: retries})
			}
			_ = sendEvent(ctx, ch, StreamEvent{
				Type:         EventDone,
				FinishReason: finishReason,
				TTFTMs:       ttft,
				LatencyMs:    time.Since(start).Milliseconds(),
				Retries:      retries,
			})
		}
	}
	if err := scanner.Err(); err != nil {
		_ = sendEvent(ctx, ch, StreamEvent{Type: EventError, Error: redactErr(err), Retries: retries})
		return
	}
	if gotDone && finishReason == "" {
		_ = sendEvent(ctx, ch, StreamEvent{
			Type:         EventDone,
			FinishReason: "stop",
			TTFTMs:       ttft,
			LatencyMs:    time.Since(start).Milliseconds(),
			Retries:      retries,
		})
	}
}

func toOAIMessages(msgs []Message) []oaiMessage {
	out := make([]oaiMessage, 0, len(msgs))
	for _, m := range msgs {
		om := oaiMessage{Role: string(m.Role), Content: m.Content, ToolCallID: m.ToolCallID, Name: m.Name}
		for _, tc := range m.ToolCalls {
			om.ToolCalls = append(om.ToolCalls, oaiToolCall{
				ID: tc.ID, Type: "function",
				Function: oaiFunction{Name: tc.Name, Arguments: tc.Arguments},
			})
		}
		out = append(out, om)
	}
	return out
}

func toOAITools(tools []ToolSpec) []oaiTool {
	if len(tools) == 0 {
		return nil
	}
	out := make([]oaiTool, 0, len(tools))
	for _, t := range tools {
		ot := oaiTool{Type: "function"}
		ot.Function.Name = t.Name
		ot.Function.Description = t.Description
		ot.Function.Parameters = t.Parameters
		if ot.Function.Parameters == nil {
			ot.Function.Parameters = map[string]any{"type": "object", "properties": map[string]any{}}
		}
		out = append(out, ot)
	}
	return out
}
