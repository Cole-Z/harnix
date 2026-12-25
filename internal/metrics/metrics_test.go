package metrics

import (
	"context"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strings"
	"testing"

	"github.com/Cole-Z/harnix/internal/config"
	"github.com/Cole-Z/harnix/internal/harness"
	"github.com/Cole-Z/harnix/internal/provider"
	"github.com/Cole-Z/harnix/internal/tools"
)

func runMock(t *testing.T, dir string) (*harness.State, *harness.Store) {
	t.Helper()
	cfg := config.Default()
	cfg.Provider.Name = "mock"
	cfg.Model = "mock-demo"
	harnixDir := filepath.Join(dir, ".harnix")
	script := []provider.MockStep{
		{
			Text: "go",
			ToolCalls: []provider.ToolCall{
				{ID: "1", Name: "search", Arguments: `{"query":"harnix"}`},
			},
			Usage: provider.Usage{InputTokens: 100, OutputTokens: 20},
		},
		{Text: "done", Usage: provider.Usage{InputTokens: 120, CachedTokens: 40, OutputTokens: 15}},
	}
	mock := provider.NewMockWithScript(provider.Config{}, script)
	reg := tools.NewRegistry(dir, filepath.Join(harnixDir, "blobs"), cfg.Tools)
	h, err := harness.New(harness.Options{
		WorkDir: dir, HarnixDir: harnixDir, Config: cfg, Provider: mock, Model: cfg.Model, Tools: reg,
	})
	if err != nil {
		t.Fatal(err)
	}
	st, code := h.Run(context.Background(), "demo")
	if code != 0 {
		t.Fatalf("exit %d: %s", code, st.LastError)
	}
	return st, h.Store()
}

func TestIndexDiffTraceStats(t *testing.T) {
	dir := t.TempDir()
	st, hs := runMock(t, dir)
	ms, err := Open(filepath.Join(dir, ".harnix"))
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = ms.Close() }()
	row, err := ms.IndexRun(hs, st.RunID)
	if err != nil {
		t.Fatal(err)
	}
	if row.InputTokens == 0 || row.Steps < 2 {
		t.Fatalf("%+v", row)
	}
	// second run for diff
	st2, hs2 := runMock(t, dir)
	row2, err := ms.IndexRun(hs2, st2.RunID)
	if err != nil {
		t.Fatal(err)
	}
	table := Diff(row, row2)
	if !strings.Contains(table, "input_tokens") {
		t.Fatalf("diff=%s", table)
	}
	evs, _, _ := hs.LoadEvents(st.RunID)
	tr := FormatTrace(st, evs)
	if !strings.Contains(tr, "step") {
		t.Fatalf("trace=%s", tr)
	}
	rows, err := ms.Stats()
	if err != nil || len(rows) < 2 {
		t.Fatalf("%v %d", err, len(rows))
	}
	tools, err := ms.ToolStats()
	if err != nil {
		t.Fatal(err)
	}
	out := FormatStats(rows, tools)
	if !strings.Contains(out, "by provider") {
		t.Fatalf("%s", out)
	}
}

func TestExportOTLP(t *testing.T) {
	var got bool
	ts := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		got = true
		w.WriteHeader(200)
	}))
	defer ts.Close()
	err := ExportOTLP(context.Background(), ts.URL, nil, []Row{{
		RunID: "r1", Provider: "mock", Model: "mock-demo", InputTokens: 10, OutputTokens: 5, LatencyMs: 12,
	}})
	if err != nil {
		t.Fatal(err)
	}
	if !got {
		t.Fatal("otlp not hit")
	}
}
