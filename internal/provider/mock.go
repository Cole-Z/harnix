package provider

import (
	"context"
	"encoding/json"
	"fmt"
	"strings"
	"time"
)

// Mock is a deterministic provider for demos and tests with zero API keys.
type Mock struct {
	cfg     Config
	script  []MockStep
	stepIdx int
}

// MockStep describes one scripted response turn.
type MockStep struct {
	Text      string
	ToolCalls []ToolCall
	Usage     Usage
}

// NewMock returns a mock provider with a built-in demo script.
func NewMock(cfg Config) *Mock {
	return &Mock{
		cfg: cfg,
		script: []MockStep{
			{
				Text: "I'll search the workspace for relevant files.",
				ToolCalls: []ToolCall{
					{ID: "call_1", Name: "search", Arguments: `{"query":"harnix","path":"."}`},
				},
				Usage: Usage{InputTokens: 120, OutputTokens: 40},
			},
			{
				Text: "Next I'll read the README.",
				ToolCalls: []ToolCall{
					{ID: "call_2", Name: "read", Arguments: `{"path":"README.md"}`},
				},
				Usage: Usage{InputTokens: 200, CachedTokens: 80, OutputTokens: 35},
			},
			{
				Text: "Harnix is a minimal, cross-platform AI agent harness in pure Go. Demo complete.",
				Usage: Usage{InputTokens: 350, CachedTokens: 120, OutputTokens: 55, ReasoningTokens: 10},
			},
		},
	}
}

// NewMockWithScript returns a mock with a custom script (for tests).
func NewMockWithScript(cfg Config, script []MockStep) *Mock {
	return &Mock{cfg: cfg, script: script}
}

func (m *Mock) Name() string { return "mock" }

// ChatStream emits a deterministic scripted turn as streaming events.
func (m *Mock) ChatStream(ctx context.Context, req ChatRequest) (<-chan StreamEvent, error) {
	ch := make(chan StreamEvent, 32)
	go func() {
		defer close(ch)
		start := time.Now()
		step := m.nextStep(req)
		select {
		case <-ctx.Done():
			ch <- StreamEvent{Type: EventError, Error: ctx.Err().Error()}
			return
		case <-time.After(5 * time.Millisecond):
		}
		ttft := time.Since(start).Milliseconds()
		if step.Text != "" {
			words := strings.Fields(step.Text)
			for i, w := range words {
				piece := w
				if i < len(words)-1 {
					piece += " "
				}
				ch <- StreamEvent{Type: EventTextDelta, Text: piece, TTFTMs: ttft}
				select {
				case <-ctx.Done():
					ch <- StreamEvent{Type: EventError, Error: ctx.Err().Error()}
					return
				case <-time.After(1 * time.Millisecond):
				}
			}
		}
		for _, tc := range step.ToolCalls {
			ch <- StreamEvent{Type: EventToolCallStart, ToolCall: &ToolCall{ID: tc.ID, Name: tc.Name}}
			// stream args in chunks
			args := tc.Arguments
			mid := len(args) / 2
			if mid == 0 {
				mid = len(args)
			}
			ch <- StreamEvent{Type: EventToolCallDelta, ToolCall: &ToolCall{ID: tc.ID, Arguments: args[:mid]}}
			if mid < len(args) {
				ch <- StreamEvent{Type: EventToolCallDelta, ToolCall: &ToolCall{ID: tc.ID, Arguments: args[mid:]}}
			}
			ch <- StreamEvent{Type: EventToolCallEnd, ToolCall: &ToolCall{ID: tc.ID, Name: tc.Name, Arguments: tc.Arguments}}
		}
		usage := step.Usage
		if usage.InputTokens == 0 {
			usage.InputTokens = estimateTokens(req)
			usage.OutputTokens = len(strings.Fields(step.Text)) + 10
		}
		lat := time.Since(start).Milliseconds()
		ch <- StreamEvent{Type: EventUsage, Usage: &usage, TTFTMs: ttft, LatencyMs: lat}
		reason := "stop"
		if len(step.ToolCalls) > 0 {
			reason = "tool_calls"
		}
		ch <- StreamEvent{Type: EventDone, FinishReason: reason, TTFTMs: ttft, LatencyMs: lat}
	}()
	return ch, nil
}

func (m *Mock) nextStep(req ChatRequest) MockStep {
	// Advance on each assistant turn; if script exhausted, produce a done message.
	if m.stepIdx >= len(m.script) {
		return MockStep{
			Text:  "No further actions needed.",
			Usage: Usage{InputTokens: 100, OutputTokens: 10},
		}
	}
	// Detect if last message is a tool result — advance after tool rounds.
	step := m.script[m.stepIdx]
	m.stepIdx++
	_ = req
	return step
}

func estimateTokens(req ChatRequest) int {
	n := 0
	for _, m := range req.Messages {
		n += len(m.Content)/4 + 4
		for _, tc := range m.ToolCalls {
			n += len(tc.Arguments)/4 + 8
		}
	}
	if n < 50 {
		n = 50
	}
	return n
}

// ParseToolArgs is a helper used by tests/harness.
func ParseToolArgs(args string) (map[string]any, error) {
	var m map[string]any
	if err := json.Unmarshal([]byte(args), &m); err != nil {
		return nil, fmt.Errorf("tool args: %w", err)
	}
	return m, nil
}
