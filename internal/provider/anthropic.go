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

// Anthropic implements the Anthropic Messages streaming API.
type Anthropic struct {
	cfg    Config
	client *http.Client
}

func NewAnthropic(cfg Config) *Anthropic {
	if cfg.BaseURL == "" {
		cfg.BaseURL = "https://api.anthropic.com"
	}
	cfg.BaseURL = strings.TrimRight(cfg.BaseURL, "/")
	return &Anthropic{cfg: cfg, client: &http.Client{Timeout: 10 * time.Minute}}
}

func (a *Anthropic) Name() string { return "anthropic" }

type antRequest struct {
	Model     string        `json:"model"`
	MaxTokens int           `json:"max_tokens"`
	System    []antSysBlock `json:"system,omitempty"`
	Messages  []antMessage  `json:"messages"`
	Tools     []antTool     `json:"tools,omitempty"`
	Stream    bool          `json:"stream"`
}

type antSysBlock struct {
	Type         string    `json:"type"`
	Text         string    `json:"text"`
	CacheControl *antCache `json:"cache_control,omitempty"`
}

type antCache struct {
	Type string `json:"type"`
}

type antMessage struct {
	Role    string `json:"role"`
	Content any    `json:"content"`
}

type antTool struct {
	Name        string         `json:"name"`
	Description string         `json:"description"`
	InputSchema map[string]any `json:"input_schema"`
}

type antEvent struct {
	Type  string `json:"type"`
	Index int    `json:"index"`
	Delta *struct {
		Type        string `json:"type"`
		Text        string `json:"text"`
		PartialJSON string `json:"partial_json"`
		Thinking    string `json:"thinking"`
	} `json:"delta"`
	ContentBlock *struct {
		Type  string          `json:"type"`
		ID    string          `json:"id"`
		Name  string          `json:"name"`
		Input json.RawMessage `json:"input"`
	} `json:"content_block"`
	Message *struct {
		Usage *antUsage `json:"usage"`
	} `json:"message"`
	Usage *antUsage `json:"usage"`
}

type antUsage struct {
	InputTokens              int `json:"input_tokens"`
	OutputTokens             int `json:"output_tokens"`
	CacheCreationInputTokens int `json:"cache_creation_input_tokens"`
	CacheReadInputTokens     int `json:"cache_read_input_tokens"`
}

func (a *Anthropic) ChatStream(ctx context.Context, req ChatRequest) (<-chan StreamEvent, error) {
	system, messages := splitAnthropic(req.Messages)
	maxTok := req.MaxTokens
	if maxTok <= 0 {
		maxTok = 4096
	}
	body := antRequest{
		Model: firstNonEmpty(req.Model, a.cfg.Model), MaxTokens: maxTok,
		System: system, Messages: messages, Tools: toAntTools(req.Tools), Stream: true,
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
			httpReq, err := http.NewRequestWithContext(ctx, http.MethodPost, a.cfg.BaseURL+"/v1/messages", bytes.NewReader(raw))
			if err != nil {
				_ = sendEvent(ctx, ch, StreamEvent{Type: EventError, Error: redactErr(err), Retries: retries})
				return
			}
			httpReq.Header.Set("Content-Type", "application/json")
			httpReq.Header.Set("anthropic-version", "2023-06-01")
			httpReq.Header.Set("anthropic-beta", "prompt-caching-2024-07-31")
			if a.cfg.APIKey != "" {
				httpReq.Header.Set("x-api-key", a.cfg.APIKey)
			} else {
				_ = sendEvent(ctx, ch, StreamEvent{
					Type: EventError, Retries: retries,
					Error: (&AuthError{Provider: "anthropic", Hint: "set ANTHROPIC_API_KEY or provider.api_key"}).Error(),
				})
				return
			}
			resp, err := a.client.Do(httpReq)
			if err != nil {
				_ = sendEvent(ctx, ch, StreamEvent{Type: EventError, Error: redactErr(err), Retries: retries})
				return
			}
			if resp.StatusCode == http.StatusUnauthorized || resp.StatusCode == http.StatusForbidden {
				b, _ := io.ReadAll(io.LimitReader(resp.Body, 4096))
				_ = resp.Body.Close()
				_ = sendEvent(ctx, ch, StreamEvent{
					Type: EventError, Retries: retries,
					Error: redactErr(fmt.Errorf("%s: %s", (&AuthError{Provider: "anthropic", Hint: "set ANTHROPIC_API_KEY"}).Error(), string(b))),
				})
				return
			}
			if isRetryableStatus(resp.StatusCode) {
				_, _ = io.ReadAll(io.LimitReader(resp.Body, 4096))
				_ = resp.Body.Close()
				if attempt < 3 {
					continue
				}
				_ = sendEvent(ctx, ch, StreamEvent{Type: EventError, Error: redactErr(fmt.Errorf("anthropic http %d after retries", resp.StatusCode)), Retries: retries})
				return
			}
			if resp.StatusCode >= 300 {
				b, _ := io.ReadAll(io.LimitReader(resp.Body, 4096))
				_ = resp.Body.Close()
				_ = sendEvent(ctx, ch, StreamEvent{Type: EventError, Error: redactErr(fmt.Errorf("anthropic http %d: %s", resp.StatusCode, string(b))), Retries: retries})
				return
			}
			a.stream(ctx, ch, resp.Body, start, retries)
			_ = resp.Body.Close()
			return
		}
	}()
	return ch, nil
}

func (a *Anthropic) stream(ctx context.Context, ch chan<- StreamEvent, body io.Reader, start time.Time, retries int) {
	var ttft int64
	scanner := bufio.NewScanner(body)
	scanner.Buffer(make([]byte, 0, 64*1024), 1024*1024)
	toolIDs := map[int]string{}
	var usage Usage
	for scanner.Scan() {
		line := scanner.Text()
		if !strings.HasPrefix(line, "data: ") {
			continue
		}
		payload := strings.TrimPrefix(line, "data: ")
		var ev antEvent
		if err := json.Unmarshal([]byte(payload), &ev); err != nil {
			continue
		}
		if ttft == 0 && (ev.Type == "content_block_delta" || ev.Type == "content_block_start") {
			ttft = time.Since(start).Milliseconds()
		}
		switch ev.Type {
		case "message_start":
			if ev.Message != nil && ev.Message.Usage != nil {
				// Anthropic input_tokens excludes cache reads — store separately.
				usage.InputTokens = ev.Message.Usage.InputTokens
				usage.CachedTokens = ev.Message.Usage.CacheReadInputTokens
				usage.CacheCreationTokens = ev.Message.Usage.CacheCreationInputTokens
			}
		case "content_block_start":
			if ev.ContentBlock != nil && ev.ContentBlock.Type == "tool_use" {
				toolIDs[ev.Index] = ev.ContentBlock.ID
				_ = sendEvent(ctx, ch, StreamEvent{Type: EventToolCallStart, ToolCall: &ToolCall{ID: ev.ContentBlock.ID, Name: ev.ContentBlock.Name}, Retries: retries})
			}
		case "content_block_delta":
			if ev.Delta == nil {
				continue
			}
			switch ev.Delta.Type {
			case "text_delta":
				_ = sendEvent(ctx, ch, StreamEvent{Type: EventTextDelta, Text: ev.Delta.Text, TTFTMs: ttft, Retries: retries})
			case "thinking_delta":
				_ = sendEvent(ctx, ch, StreamEvent{Type: EventReasoningDelta, Text: ev.Delta.Thinking, TTFTMs: ttft, Retries: retries})
			case "input_json_delta":
				id := toolIDs[ev.Index]
				_ = sendEvent(ctx, ch, StreamEvent{Type: EventToolCallDelta, ToolCall: &ToolCall{ID: id, Arguments: ev.Delta.PartialJSON}, Retries: retries})
			}
		case "content_block_stop":
			if id, ok := toolIDs[ev.Index]; ok {
				_ = sendEvent(ctx, ch, StreamEvent{Type: EventToolCallEnd, ToolCall: &ToolCall{ID: id}, Retries: retries})
			}
		case "message_delta":
			if ev.Usage != nil {
				usage.OutputTokens = ev.Usage.OutputTokens
				if ev.Usage.InputTokens > 0 {
					usage.InputTokens = ev.Usage.InputTokens
				}
				// Do NOT add CacheRead into InputTokens — already excluded by Anthropic.
				if ev.Usage.CacheReadInputTokens > 0 {
					usage.CachedTokens = ev.Usage.CacheReadInputTokens
				}
				if ev.Usage.CacheCreationInputTokens > 0 {
					usage.CacheCreationTokens = ev.Usage.CacheCreationInputTokens
				}
			}
		case "message_stop":
			_ = sendEvent(ctx, ch, StreamEvent{Type: EventUsage, Usage: &usage, TTFTMs: ttft, LatencyMs: time.Since(start).Milliseconds(), Retries: retries})
			_ = sendEvent(ctx, ch, StreamEvent{Type: EventDone, FinishReason: "stop", TTFTMs: ttft, LatencyMs: time.Since(start).Milliseconds(), Retries: retries})
		case "error":
			_ = sendEvent(ctx, ch, StreamEvent{Type: EventError, Error: redactErr(fmt.Errorf("%s", payload)), Retries: retries})
		}
	}
	if err := scanner.Err(); err != nil {
		_ = sendEvent(ctx, ch, StreamEvent{Type: EventError, Error: redactErr(err), Retries: retries})
	}
}

func splitAnthropic(msgs []Message) ([]antSysBlock, []antMessage) {
	var system []antSysBlock
	var out []antMessage
	for i := 0; i < len(msgs); i++ {
		m := msgs[i]
		switch m.Role {
		case RoleSystem:
			blk := antSysBlock{Type: "text", Text: m.Content}
			system = append(system, blk)
		case RoleAssistant:
			content := []map[string]any{}
			if m.Content != "" {
				content = append(content, map[string]any{"type": "text", "text": m.Content})
			}
			for _, tc := range m.ToolCalls {
				var input any
				_ = json.Unmarshal([]byte(tc.Arguments), &input)
				if input == nil {
					input = map[string]any{}
				}
				content = append(content, map[string]any{"type": "tool_use", "id": tc.ID, "name": tc.Name, "input": input})
			}
			out = append(out, antMessage{Role: "assistant", Content: content})
		case RoleTool:
			// Coalesce consecutive tool results into one user message.
			blocks := []map[string]any{{
				"type": "tool_result", "tool_use_id": m.ToolCallID, "content": m.Content,
			}}
			for i+1 < len(msgs) && msgs[i+1].Role == RoleTool {
				i++
				blocks = append(blocks, map[string]any{
					"type": "tool_result", "tool_use_id": msgs[i].ToolCallID, "content": msgs[i].Content,
				})
			}
			out = append(out, antMessage{Role: "user", Content: blocks})
		default:
			out = append(out, antMessage{Role: "user", Content: m.Content})
		}
	}
	if n := len(system); n > 0 {
		system[n-1].CacheControl = &antCache{Type: "ephemeral"}
	}
	return system, out
}

func toAntTools(tools []ToolSpec) []antTool {
	if len(tools) == 0 {
		return nil
	}
	out := make([]antTool, 0, len(tools))
	for _, t := range tools {
		schema := t.Parameters
		if schema == nil {
			schema = map[string]any{"type": "object", "properties": map[string]any{}}
		}
		out = append(out, antTool{Name: t.Name, Description: t.Description, InputSchema: schema})
	}
	return out
}
