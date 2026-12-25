package harness

import (
	"context"
	"path/filepath"
	"testing"

	"github.com/Cole-Z/harnix/internal/config"
	"github.com/Cole-Z/harnix/internal/provider"
	"github.com/Cole-Z/harnix/internal/tools"
)

func TestSafeRunIDRejectsTraversal(t *testing.T) {
	bad := []string{"", ".", "..", "../x", "..\\x", "a/b", `a\b`, "/abs", `C:\abs`, "run.id"}
	for _, id := range bad {
		if err := SafeRunID(id); err == nil {
			t.Fatalf("expected reject for %q", id)
		}
	}
	if err := SafeRunID("run-ok-123"); err != nil {
		t.Fatal(err)
	}
}

func TestResumeContinuesFromCheckpoint(t *testing.T) {
	dir := t.TempDir()
	cfg := config.Default()
	cfg.Provider.Name = "mock"
	cfg.Model = "mock-demo"
	harnixDir := filepath.Join(dir, ".harnix")

	script1 := []provider.MockStep{
		{
			Text:      "step1",
			ToolCalls: []provider.ToolCall{{ID: "c1", Name: "search", Arguments: `{"query":"a"}`}},
			Usage:     provider.Usage{InputTokens: 10, OutputTokens: 5},
		},
		// Force a mid-run stop by exhausting steps after first tool round.
	}
	cfg.Budgets.MaxSteps = 1
	cfg.Budgets.MaxCostUSD = 100
	mock := provider.NewMockWithScript(provider.Config{Name: "mock"}, script1)
	reg := tools.NewRegistry(dir, filepath.Join(harnixDir, "blobs"), cfg.Tools)
	h, err := New(Options{
		WorkDir: dir, HarnixDir: harnixDir, Config: cfg, Provider: mock, Model: cfg.Model, Tools: reg,
	})
	if err != nil {
		t.Fatal(err)
	}
	st, code := h.Run(context.Background(), "resume-me")
	if code != ExitBudgetOrLoop {
		t.Fatalf("want budget trip, got %d %s", code, st.Status)
	}
	runID := st.RunID

	// Resume with room to finish.
	cfg2 := config.Default()
	cfg2.Provider.Name = "mock"
	cfg2.Model = "mock-demo"
	cfg2.Budgets.MaxSteps = 10
	script2 := []provider.MockStep{
		{Text: "finished after resume", Usage: provider.Usage{InputTokens: 5, OutputTokens: 5}},
	}
	mock2 := provider.NewMockWithScript(provider.Config{Name: "mock"}, script2)
	reg2 := tools.NewRegistry(dir, filepath.Join(harnixDir, "blobs"), cfg2.Tools)
	h2, err := New(Options{
		WorkDir: dir, HarnixDir: harnixDir, Config: cfg2, Provider: mock2, Model: cfg2.Model, Tools: reg2,
		ResumeID: runID,
	})
	if err != nil {
		t.Fatal(err)
	}
	st2, code2 := h2.Run(context.Background(), "ignored-on-resume")
	if code2 != ExitOK {
		t.Fatalf("resume exit=%d status=%s err=%s", code2, st2.Status, st2.LastError)
	}
	if st2.RunID != runID {
		t.Fatalf("run id changed: %s -> %s", runID, st2.RunID)
	}
	evs, _, err := h2.Store().LoadEvents(runID)
	if err != nil {
		t.Fatal(err)
	}
	foundResume := false
	for _, e := range evs {
		if e.Type == EventRunResume {
			foundResume = true
			break
		}
	}
	if !foundResume {
		t.Fatal("missing run_resume event")
	}
}

func TestResumeRejectsTraversalID(t *testing.T) {
	dir := t.TempDir()
	cfg := config.Default()
	cfg.Provider.Name = "mock"
	cfg.Model = "mock-demo"
	mock := provider.NewMock(provider.Config{Name: "mock"})
	reg := tools.NewRegistry(dir, filepath.Join(dir, ".harnix", "blobs"), cfg.Tools)
	h, err := New(Options{
		WorkDir: dir, HarnixDir: filepath.Join(dir, ".harnix"), Config: cfg,
		Provider: mock, Model: cfg.Model, Tools: reg, ResumeID: "../evil",
	})
	if err != nil {
		t.Fatal(err)
	}
	st, code := h.Run(context.Background(), "x")
	if code == ExitOK || st.LastError == "" {
		t.Fatalf("expected resume id rejection, got exit=%d err=%q", code, st.LastError)
	}
}

func TestFoldStateReplay(t *testing.T) {
	h, _ := setup(t, nil, []provider.MockStep{
		{Text: "done", Usage: provider.Usage{InputTokens: 10, OutputTokens: 5}},
	})
	st, code := h.Run(context.Background(), "fold")
	if code != ExitOK {
		t.Fatal(code)
	}
	evs, _, err := h.Store().LoadEvents(st.RunID)
	if err != nil {
		t.Fatal(err)
	}
	folded := FoldState(evs)
	if folded.Status != "done" || folded.RunID != st.RunID {
		t.Fatalf("%+v", folded)
	}
}
