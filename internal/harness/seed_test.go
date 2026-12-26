package harness

import (
	"context"
	"path/filepath"
	"testing"

	"github.com/Cole-Z/harnix/internal/config"
	"github.com/Cole-Z/harnix/internal/provider"
	"github.com/Cole-Z/harnix/internal/tools"
)

func TestSeedMessagesMultiTurn(t *testing.T) {
	dir := t.TempDir()
	cfg := config.Default()
	cfg.Budgets.MaxSteps = 2
	cfg.Budgets.MaxWallSecs = 30
	cfg.Tools = config.ToolPolicy{Allow: []string{"read"}, Ask: []string{}, Deny: []string{"shell", "patch"}}

	prov := provider.NewMockWithScript(provider.Config{Name: "mock", Model: "mock-demo"}, []provider.MockStep{
		{Text: "second reply", Usage: provider.Usage{InputTokens: 10, OutputTokens: 5}},
	})
	reg := tools.NewRegistry(dir, filepath.Join(dir, ".harnix", "blobs"), cfg.Tools)
	h, err := New(Options{
		WorkDir: dir, HarnixDir: filepath.Join(dir, ".harnix"),
		Config: cfg, Provider: prov, Model: "mock-demo", Tools: reg,
		SeedMessages: []provider.Message{
			{Role: provider.RoleSystem, Content: "sys"},
			{Role: provider.RoleUser, Content: "first"},
			{Role: provider.RoleAssistant, Content: "first reply"},
		},
	})
	if err != nil {
		t.Fatal(err)
	}
	st, code := h.Run(context.Background(), "second")
	if code != 0 {
		t.Fatalf("exit %d err=%s", code, st.LastError)
	}
	if st == nil || len(st.Messages) < 4 {
		t.Fatalf("expected seeded history + new turn, got %#v", st.Messages)
	}
	if st.Messages[1].Content != "first" || st.Messages[3].Role != provider.RoleUser || st.Messages[3].Content != "second" {
		t.Fatalf("seed/append mismatch: %#v", st.Messages)
	}
}
