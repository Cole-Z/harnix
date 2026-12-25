// Package provider defines the normalized streaming + tool-call contract
// and native drivers (openai, anthropic, google, mock).
package provider

import (
	"context"
	"fmt"
	"net/http"
	"strings"
	"time"

	"github.com/Cole-Z/harnix/internal/secrets"
)

// Role is a chat message role.
type Role string

const (
	RoleSystem    Role = "system"
	RoleUser      Role = "user"
	RoleAssistant Role = "assistant"
	RoleTool      Role = "tool"
)

// Message is a normalized chat message.
type Message struct {
	Role       Role       `json:"role"`
	Content    string     `json:"content,omitempty"`
	ToolCalls  []ToolCall `json:"tool_calls,omitempty"`
	ToolCallID string     `json:"tool_call_id,omitempty"`
	Name       string     `json:"name,omitempty"`
	// ThoughtSignature is Gemini-specific opaque state for thought continuity.
	ThoughtSignature string `json:"thought_signature,omitempty"`
}

// ToolCall is a model-requested tool invocation.
type ToolCall struct {
	ID               string `json:"id"`
	Name             string `json:"name"`
	Arguments        string `json:"arguments"`
	ThoughtSignature string `json:"thought_signature,omitempty"`
}

// ToolSpec describes a tool the model may call.
type ToolSpec struct {
	Name        string         `json:"name"`
	Description string         `json:"description"`
	Parameters  map[string]any `json:"parameters"`
}

// Usage captures normalized token accounting.
type Usage struct {
	InputTokens          int `json:"input_tokens"`
	CachedTokens         int `json:"cached_tokens"`
	CacheCreationTokens  int `json:"cache_creation_tokens"`
	OutputTokens         int `json:"output_tokens"`
	ReasoningTokens      int `json:"reasoning_tokens"`
}

// EventType discriminates streaming events.
type EventType string

const (
	EventTextDelta      EventType = "text_delta"
	EventReasoningDelta EventType = "reasoning_delta"
	EventToolCallStart  EventType = "tool_call_start"
	EventToolCallDelta  EventType = "tool_call_delta"
	EventToolCallEnd    EventType = "tool_call_end"
	EventUsage          EventType = "usage"
	EventDone           EventType = "done"
	EventError          EventType = "error"
	EventRetry          EventType = "retry"
)

// StreamEvent is one unit of a streaming completion.
type StreamEvent struct {
	Type         EventType `json:"type"`
	Text         string    `json:"text,omitempty"`
	ToolCall     *ToolCall `json:"tool_call,omitempty"`
	Usage        *Usage    `json:"usage,omitempty"`
	Error        string    `json:"error,omitempty"`
	FinishReason string    `json:"finish_reason,omitempty"`
	TTFTMs       int64     `json:"ttft_ms,omitempty"`
	LatencyMs    int64     `json:"latency_ms,omitempty"`
	Retries      int       `json:"retries,omitempty"`
}

// ChatRequest is a normalized completion request.
type ChatRequest struct {
	Model       string     `json:"model"`
	Messages    []Message  `json:"messages"`
	Tools       []ToolSpec `json:"tools,omitempty"`
	MaxTokens   int        `json:"max_tokens,omitempty"`
	Temperature float64    `json:"temperature,omitempty"`
}

// Provider is the streaming chat interface all drivers implement.
type Provider interface {
	Name() string
	ChatStream(ctx context.Context, req ChatRequest) (<-chan StreamEvent, error)
}

// Config is shared driver configuration.
type Config struct {
	Name    string
	BaseURL string
	APIKey  string
	Model   string
}

// AuthError indicates a missing/invalid API key (CLI should exit 2).
type AuthError struct {
	Provider string
	Hint     string
}

func (e *AuthError) Error() string {
	return fmt.Sprintf("provider %s: missing or invalid API key — %s", e.Provider, e.Hint)
}

// New constructs a provider driver by name.
func New(cfg Config) (Provider, error) {
	switch strings.ToLower(cfg.Name) {
	case "openai":
		return NewOpenAI(cfg), nil
	case "anthropic":
		return NewAnthropic(cfg), nil
	case "google":
		return NewGoogle(cfg), nil
	case "mock":
		return NewMock(cfg), nil
	default:
		return nil, fmt.Errorf("unknown provider %q", cfg.Name)
	}
}

// CollectStream drains a stream into a final assistant message + usage.
func CollectStream(ch <-chan StreamEvent) (Message, Usage, error) {
	var msg Message
	msg.Role = RoleAssistant
	var usage Usage
	toolIdx := map[string]int{}
	var finish string
	for ev := range ch {
		switch ev.Type {
		case EventTextDelta:
			msg.Content += ev.Text
		case EventReasoningDelta:
		case EventToolCallStart:
			if ev.ToolCall != nil {
				toolIdx[ev.ToolCall.ID] = len(msg.ToolCalls)
				msg.ToolCalls = append(msg.ToolCalls, *ev.ToolCall)
			}
		case EventToolCallDelta:
			if ev.ToolCall != nil {
				if i, ok := toolIdx[ev.ToolCall.ID]; ok {
					msg.ToolCalls[i].Arguments += ev.ToolCall.Arguments
					if ev.ToolCall.Name != "" {
						msg.ToolCalls[i].Name = ev.ToolCall.Name
					}
					if ev.ToolCall.ThoughtSignature != "" {
						msg.ToolCalls[i].ThoughtSignature = ev.ToolCall.ThoughtSignature
					}
				}
			}
		case EventToolCallEnd:
		case EventUsage:
			if ev.Usage != nil {
				usage = *ev.Usage
			}
		case EventError:
			return msg, usage, fmt.Errorf("%s", secrets.Redact(ev.Error))
		case EventDone:
			finish = ev.FinishReason
		case EventRetry:
		}
	}
	_ = finish
	return msg, usage, nil
}

func sendEvent(ctx context.Context, ch chan<- StreamEvent, ev StreamEvent) bool {
	select {
	case <-ctx.Done():
		return false
	case ch <- ev:
		return true
	}
}

func firstNonEmpty(a, b string) string {
	if a != "" {
		return a
	}
	return b
}

func isRetryableStatus(code int) bool {
	return code == http.StatusTooManyRequests || code >= 500
}

func backoff(attempt int) time.Duration {
	d := time.Duration(1<<attempt) * 200 * time.Millisecond
	if d > 5*time.Second {
		d = 5 * time.Second
	}
	return d
}

func redactErr(err error) string {
	return secrets.RedactError(err)
}
