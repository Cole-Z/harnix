package provider

import "testing"

func TestAnthropicCoalesceToolResults(t *testing.T) {
	msgs := []Message{
		{Role: RoleSystem, Content: "sys"},
		{Role: RoleUser, Content: "hi"},
		{Role: RoleAssistant, Content: "calling", ToolCalls: []ToolCall{
			{ID: "t1", Name: "search", Arguments: `{"q":"a"}`},
			{ID: "t2", Name: "read", Arguments: `{"path":"x"}`},
		}},
		{Role: RoleTool, ToolCallID: "t1", Content: "res1"},
		{Role: RoleTool, ToolCallID: "t2", Content: "res2"},
		{Role: RoleUser, Content: "thanks"},
	}
	sys, out := splitAnthropic(msgs)
	if len(sys) != 1 || sys[0].Text != "sys" {
		t.Fatalf("system=%+v", sys)
	}
	// user, assistant, coalesced tool user, user
	if len(out) != 4 {
		t.Fatalf("messages=%d %+v", len(out), out)
	}
	toolMsg := out[2]
	if toolMsg.Role != "user" {
		t.Fatalf("role=%s", toolMsg.Role)
	}
	blocks, ok := toolMsg.Content.([]map[string]any)
	if !ok || len(blocks) != 2 {
		t.Fatalf("expected 2 coalesced tool_result blocks, got %#v", toolMsg.Content)
	}
	if blocks[0]["type"] != "tool_result" || blocks[0]["tool_use_id"] != "t1" {
		t.Fatalf("%v", blocks[0])
	}
	if blocks[1]["tool_use_id"] != "t2" {
		t.Fatalf("%v", blocks[1])
	}
}
