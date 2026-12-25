package provider

import (
	"context"
	"strings"
	"testing"
)

func TestMockStreamingAndToolCalls(t *testing.T) {
	m := NewMock(Config{Name: "mock", Model: "mock-demo"})
	ch, err := m.ChatStream(context.Background(), ChatRequest{
		Model:    "mock-demo",
		Messages: []Message{{Role: RoleUser, Content: "demo"}},
		Tools:    []ToolSpec{{Name: "search", Description: "search", Parameters: map[string]any{"type": "object"}}},
	})
	if err != nil {
		t.Fatal(err)
	}
	msg, usage, err := CollectStream(ch)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(msg.Content, "search") {
		t.Fatalf("expected search mention, got %q", msg.Content)
	}
	if len(msg.ToolCalls) != 1 || msg.ToolCalls[0].Name != "search" {
		t.Fatalf("tool calls = %+v", msg.ToolCalls)
	}
	if usage.InputTokens == 0 || usage.OutputTokens == 0 {
		t.Fatalf("usage empty: %+v", usage)
	}
}

func TestMockMultiTurnScript(t *testing.T) {
	m := NewMock(Config{})
	ctx := context.Background()
	for i := 0; i < 3; i++ {
		ch, err := m.ChatStream(ctx, ChatRequest{Messages: []Message{{Role: RoleUser, Content: "go"}}})
		if err != nil {
			t.Fatal(err)
		}
		msg, _, err := CollectStream(ch)
		if err != nil {
			t.Fatal(err)
		}
		if i < 2 && len(msg.ToolCalls) == 0 {
			t.Fatalf("step %d expected tool call", i)
		}
		if i == 2 && len(msg.ToolCalls) != 0 {
			t.Fatalf("final step should not tool-call")
		}
	}
}

func TestNewProviderNames(t *testing.T) {
	for _, name := range []string{"openai", "anthropic", "google", "mock"} {
		p, err := New(Config{Name: name})
		if err != nil {
			t.Fatalf("%s: %v", name, err)
		}
		if p.Name() != name {
			t.Fatalf("got %s", p.Name())
		}
	}
	if _, err := New(Config{Name: "nope"}); err == nil {
		t.Fatal("expected error")
	}
}
