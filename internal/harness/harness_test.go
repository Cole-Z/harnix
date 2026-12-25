package harness

import (
	"context"
	"path/filepath"
	"strings"
	"testing"

	"github.com/Cole-Z/harnix/internal/config"
	"github.com/Cole-Z/harnix/internal/provider"
	"github.com/Cole-Z/harnix/internal/tools"
)

func setup(t *testing.T, cfg *config.Config, script []provider.MockStep) (*Harness, *provider.Mock) {
	t.Helper()
	dir := t.TempDir()
	if cfg == nil {
		cfg = config.Default()
		cfg.Provider.Name = "mock"
		cfg.Model = "mock-demo"
	}
	harnixDir := filepath.Join(dir, ".harnix")
	mock := provider.NewMockWithScript(provider.Config{Name: "mock"}, script)
	reg := tools.NewRegistry(dir, filepath.Join(harnixDir, "blobs"), cfg.Tools)
	h, err := New(Options{
		WorkDir:   dir,
		HarnixDir: harnixDir,
		Config:    cfg,
		Provider:  mock,
		Model:     cfg.Model,
		Tools:     reg,
	})
	if err != nil {
		t.Fatal(err)
	}
	return h, mock
}

func TestHappyPathMockRun(t *testing.T) {
	script := []provider.MockStep{
		{
			Text: "searching",
			ToolCalls: []provider.ToolCall{
				{ID: "c1", Name: "search", Arguments: `{"query":"x","path":"."}`},
			},
			Usage: provider.Usage{InputTokens: 100, OutputTokens: 20},
		},
		{
			Text:  "done",
			Usage: provider.Usage{InputTokens: 150, OutputTokens: 10},
		},
	}
	h, _ := setup(t, nil, script)
	st, code := h.Run(context.Background(), "hello")
	if code != ExitOK {
		t.Fatalf("exit=%d status=%s err=%s", code, st.Status, st.LastError)
	}
	if st.Step < 2 {
		t.Fatalf("steps=%d", st.Step)
	}
	evs, _, err := h.Store().LoadEvents(st.RunID)
	if err != nil || len(evs) < 3 {
		t.Fatalf("events=%d err=%v", len(evs), err)
	}
	loaded, err := h.Store().LoadState(st.RunID)
	if err != nil || loaded.Status != "done" {
		t.Fatalf("%+v %v", loaded, err)
	}
}

func TestBudgetMaxStepsExit3(t *testing.T) {
	cfg := config.Default()
	cfg.Provider.Name = "mock"
	cfg.Model = "mock-demo"
	cfg.Budgets.MaxSteps = 1
	cfg.Budgets.MaxCostUSD = 100
	script := []provider.MockStep{
		{
			Text: "t",
			ToolCalls: []provider.ToolCall{
				{ID: "c1", Name: "search", Arguments: `{"query":"a"}`},
			},
			Usage: provider.Usage{InputTokens: 10, OutputTokens: 5},
		},
		{Text: "more", ToolCalls: []provider.ToolCall{{ID: "c2", Name: "search", Arguments: `{"query":"b"}`}}, Usage: provider.Usage{InputTokens: 10, OutputTokens: 5}},
		{Text: "done", Usage: provider.Usage{InputTokens: 10, OutputTokens: 5}},
	}
	h, _ := setup(t, cfg, script)
	st, code := h.Run(context.Background(), "budget")
	if code != ExitBudgetOrLoop {
		t.Fatalf("want exit 3, got %d status=%s", code, st.Status)
	}
	if st.Status != "budget" {
		t.Fatalf("status=%s", st.Status)
	}
}

func TestLoopDetectionExit3(t *testing.T) {
	cfg := config.Default()
	cfg.Provider.Name = "mock"
	cfg.Model = "mock-demo"
	cfg.Budgets.MaxSteps = 20
	same := provider.ToolCall{ID: "c", Name: "search", Arguments: `{"query":"loop"}`}
	script := []provider.MockStep{
		{Text: "1", ToolCalls: []provider.ToolCall{{ID: "1", Name: same.Name, Arguments: same.Arguments}}, Usage: provider.Usage{InputTokens: 5, OutputTokens: 2}},
		{Text: "2", ToolCalls: []provider.ToolCall{{ID: "2", Name: same.Name, Arguments: same.Arguments}}, Usage: provider.Usage{InputTokens: 5, OutputTokens: 2}},
		{Text: "3", ToolCalls: []provider.ToolCall{{ID: "3", Name: same.Name, Arguments: same.Arguments}}, Usage: provider.Usage{InputTokens: 5, OutputTokens: 2}},
	}
	h, _ := setup(t, cfg, script)
	st, code := h.Run(context.Background(), "loop")
	if code != ExitBudgetOrLoop {
		t.Fatalf("want 3 got %d (%s)", code, st.Status)
	}
	if st.Status != "loop" {
		t.Fatalf("status=%s err=%s", st.Status, st.LastError)
	}
}

func TestLoopDetectedHelper(t *testing.T) {
	if loopDetected([]string{"a", "b"}) {
		t.Fatal("short")
	}
	if !loopDetected([]string{"x", "x", "x"}) {
		t.Fatal("triple")
	}
	if !loopDetected([]string{"a", "b", "a", "b", "a", "b", "a", "c"}) {
		t.Fatal("frequency")
	}
}

func TestStateJSONRedactsSecrets(t *testing.T) {
	script := []provider.MockStep{
		{Text: "ok", Usage: provider.Usage{InputTokens: 4, OutputTokens: 2}},
	}
	h, _ := setup(t, nil, script)
	st, code := h.Run(context.Background(), "use sk-abcdefghijklmnopqrstuvwxyz1234 please")
	if code != ExitOK {
		t.Fatalf("exit=%d %s", code, st.LastError)
	}
	loaded, err := h.Store().LoadState(st.RunID)
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(loaded.Prompt, "sk-abcdefghijklmnopqrstuvwxyz1234") {
		t.Fatalf("prompt not redacted: %s", loaded.Prompt)
	}
}

func TestExternalToolDenyAndAsk(t *testing.T) {
	cfg := config.Default()
	cfg.Provider.Name = "mock"
	cfg.Model = "mock-demo"
	cfg.Tools.Allow = []string{"read", "search"}
	cfg.Tools.Deny = []string{"peer_*"}
	cfg.Tools.Ask = []string{"agent_*"}
	script := []provider.MockStep{
		{Text: "call", ToolCalls: []provider.ToolCall{{ID: "c1", Name: "peer_remote", Arguments: `{"task":"x"}`}}, Usage: provider.Usage{InputTokens: 4, OutputTokens: 2}},
		{Text: "done", Usage: provider.Usage{InputTokens: 4, OutputTokens: 2}},
	}
	h, _ := setup(t, cfg, script)
	h.opts.External = stubExternal{}
	st, code := h.Run(context.Background(), "deny")
	if code != ExitOK {
		t.Fatalf("exit=%d %s", code, st.LastError)
	}
	found := false
	for _, m := range st.Messages {
		if m.Role == provider.RoleTool && strings.Contains(m.Content, "denied by policy") {
			found = true
		}
	}
	if !found {
		t.Fatalf("expected deny, messages=%+v", st.Messages)
	}

	cfg.Tools.Deny = nil
	script = []provider.MockStep{
		{Text: "call", ToolCalls: []provider.ToolCall{{ID: "c2", Name: "agent_cli", Arguments: `{"prompt":"x"}`}}, Usage: provider.Usage{InputTokens: 4, OutputTokens: 2}},
		{Text: "done", Usage: provider.Usage{InputTokens: 4, OutputTokens: 2}},
	}
	h, _ = setup(t, cfg, script)
	h.opts.External = stubExternal{}
	st, _ = h.Run(context.Background(), "ask")
	found = false
	for _, m := range st.Messages {
		if m.Role == provider.RoleTool && strings.Contains(m.Content, "requires confirmation") {
			found = true
		}
	}
	if !found {
		t.Fatalf("expected ask without tty/--yes, messages=%+v", st.Messages)
	}
}

type stubExternal struct{}

func (stubExternal) Specs() []provider.ToolSpec { return nil }
func (stubExternal) Execute(ctx context.Context, call provider.ToolCall) tools.Result {
	return tools.Result{Output: "should-not-run"}
}

func TestCostMock(t *testing.T) {
	c := DefaultCost("mock", "mock-demo", provider.Usage{InputTokens: 1_000_000, OutputTokens: 1_000_000})
	if c <= 0 {
		t.Fatalf("cost=%v", c)
	}
}
