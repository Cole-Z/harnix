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

// Anthropic implements the Anthropic Messages streaming API with prompt
// caching headers and reasoning/thinking token accounting.
type Anthropic struct {
	cfg    Config
	client *http.Client
}

// NewAnthropic constructs an Anthropic provider.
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
	Type         string `json:"type"`
	Text         string `json:"text"`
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
		Type        string          `json:"type"`
		Text        string          `json:"text"`
		PartialJSON string          `json:"partial_json"`
		Thinking    string          `json:"thinking"`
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
		Model:     firstNonEmpty(req.Model, a.cfg.Model),
		MaxTokens: maxTok,
		System:    system,
		Messages:  messages,
		Tools:     toAntTools(req.Tools),
		Stream:    true,
	}
	raw, err := json.Marshal(body)
	if err != nil {
		return nil, err
	}
	httpReq, err := http.NewRequestWithContext(ctx, http.MethodPost, a.cfg.BaseURL+"/v1/messages", bytes.NewReader(raw))
	if err != nil {
		return nil, err
	}
	httpReq.Header.Set("Content-Type", "application/json")
	httpReq.Header.Set("anthropic-version", "2023-06-01")
	httpReq.Header.Set("anthropic-beta", "prompt-caching-2024-07-31")
	if a.cfg.APIKey != "" {
		httpReq.Header.Set("x-api-key", a.cfg.APIKey)
	}

	ch := make(chan StreamEvent, 64)
	go func() {
		defer close(ch)
		start := time.Now()
		var ttft int64
		resp, err := a.client.Do(httpReq)
		if err != nil {
			ch <- StreamEvent{Type: EventError, Error: err.Error()}
			return
		}
		defer resp.Body.Close()
		if resp.StatusCode >= 300 {
			b, _ := io.ReadAll(io.LimitReader(resp.Body, 4096))
			ch <- StreamEvent{Type: EventError, Error: fmt.Sprintf("anthropic http %d: %s", resp.StatusCode, string(b))}
			return
		}
		scanner := bufio.NewScanner(resp.Body)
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
					usage.InputTokens = ev.Message.Usage.InputTokens
					usage.CachedTokens = ev.Message.Usage.CacheReadInputTokens
				}
			case "content_block_start":
				if ev.ContentBlock != nil && ev.ContentBlock.Type == "tool_use" {
					toolIDs[ev.Index] = ev.ContentBlock.ID
					ch <- StreamEvent{Type: EventToolCallStart, ToolCall: &ToolCall{ID: ev.ContentBlock.ID, Name: ev.ContentBlock.Name}}
				}
			case "content_block_delta":
				if ev.Delta == nil {
					continue
				}
				switch ev.Delta.Type {
				case "text_delta":
					ch <- StreamEvent{Type: EventTextDelta, Text: ev.Delta.Text, TTFTMs: ttft}
				case "thinking_delta":
					ch <- StreamEvent{Type: EventReasoningDelta, Text: ev.Delta.Thinking, TTFTMs: ttft}
					usage.ReasoningTokens += len(ev.Delta.Thinking)/4 + 1
				case "input_json_delta":
					id := toolIDs[ev.Index]
					ch <- StreamEvent{Type: EventToolCallDelta, ToolCall: &ToolCall{ID: id, Arguments: ev.Delta.PartialJSON}}
				}
			case "content_block_stop":
				if id, ok := toolIDs[ev.Index]; ok {
					ch <- StreamEvent{Type: EventToolCallEnd, ToolCall: &ToolCall{ID: id}}
				}
			case "message_delta":
				if ev.Usage != nil {
					usage.OutputTokens = ev.Usage.OutputTokens
					if ev.Usage.InputTokens > 0 {
						usage.InputTokens = ev.Usage.InputTokens
					}
					usage.CachedTokens += ev.Usage.CacheReadInputTokens
				}
			case "message_stop":
				ch <- StreamEvent{Type: EventUsage, Usage: &usage, TTFTMs: ttft, LatencyMs: time.Since(start).Milliseconds()}
				ch <- StreamEvent{Type: EventDone, FinishReason: "stop", TTFTMs: ttft, LatencyMs: time.Since(start).Milliseconds()}
			case "error":
				ch <- StreamEvent{Type: EventError, Error: payload}
			}
		}
	}()
	return ch, nil
}

func splitAnthropic(msgs []Message) ([]antSysBlock, []antMessage) {
	var system []antSysBlock
	var out []antMessage
	for i, m := range msgs {
		switch m.Role {
		case RoleSystem:
			blk := antSysBlock{Type: "text", Text: m.Content}
			// Cache the last system block when present.
			if i == 0 || (i+1 < len(msgs) && msgs[i+1].Role != RoleSystem) {
				blk.CacheControl = &antCache{Type: "ephemeral"}
			}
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
				content = append(content, map[string]any{
					"type": "tool_use", "id": tc.ID, "name": tc.Name, "input": input,
				})
			}
			out = append(out, antMessage{Role: "assistant", Content: content})
		case RoleTool:
			out = append(out, antMessage{Role: "user", Content: []map[string]any{{
				"type": "tool_result", "tool_use_id": m.ToolCallID, "content": m.Content,
			}}})
		default:
			out = append(out, antMessage{Role: "user", Content: m.Content})
		}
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
