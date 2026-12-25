// Package metrics provides zero-infra local observability over run events.
package metrics

import (
	"database/sql"
	"encoding/csv"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"time"

	_ "modernc.org/sqlite"

	"github.com/Cole-Z/harnix/internal/harness"
)

// Store indexes events.jsonl into a pure-Go SQLite database.
type Store struct {
	Path string
	db   *sql.DB
}

// Row is an aggregated metrics row.
type Row struct {
	RunID           string    `json:"run_id"`
	Provider        string    `json:"provider"`
	Model           string    `json:"model"`
	Status          string    `json:"status"`
	Steps           int       `json:"steps"`
	InputTokens     int       `json:"input_tokens"`
	CachedTokens    int       `json:"cached_tokens"`
	OutputTokens    int       `json:"output_tokens"`
	ReasoningTokens int       `json:"reasoning_tokens"`
	TTFTMs          int64     `json:"ttft_ms"`
	LatencyMs       int64     `json:"latency_ms"`
	CostUSD         float64   `json:"cost_usd"`
	RawBytes        int64     `json:"raw_bytes"`
	ContextBytes    int64     `json:"context_bytes"`
	ToolErrors      int       `json:"tool_errors"`
	Retries         int       `json:"retries"`
	StartedAt       time.Time `json:"started_at"`
}

// ToolStat aggregates per-tool counts.
type ToolStat struct {
	Tool         string `json:"tool"`
	Calls        int    `json:"calls"`
	Errors       int    `json:"errors"`
	RawBytes     int64  `json:"raw_bytes"`
	ContextBytes int64  `json:"context_bytes"`
}

// Open opens (or creates) the metrics database.
func Open(harnixDir string) (*Store, error) {
	if err := os.MkdirAll(harnixDir, 0o755); err != nil {
		return nil, err
	}
	path := filepath.Join(harnixDir, "metrics.db")
	db, err := sql.Open("sqlite", path)
	if err != nil {
		return nil, err
	}
	s := &Store{Path: path, db: db}
	if err := s.migrate(); err != nil {
		_ = db.Close()
		return nil, err
	}
	return s, nil
}

func (s *Store) migrate() error {
	_, err := s.db.Exec(`
CREATE TABLE IF NOT EXISTS runs (
  run_id TEXT PRIMARY KEY,
  provider TEXT,
  model TEXT,
  status TEXT,
  steps INTEGER,
  input_tokens INTEGER,
  cached_tokens INTEGER,
  output_tokens INTEGER,
  reasoning_tokens INTEGER,
  ttft_ms INTEGER,
  latency_ms INTEGER,
  cost_usd REAL,
  raw_bytes INTEGER,
  context_bytes INTEGER,
  tool_errors INTEGER,
  retries INTEGER,
  started_at TEXT
);
CREATE TABLE IF NOT EXISTS tools (
  run_id TEXT,
  tool TEXT,
  calls INTEGER,
  errors INTEGER,
  raw_bytes INTEGER,
  context_bytes INTEGER,
  PRIMARY KEY (run_id, tool)
);
`)
	return err
}

// Close closes the database.
func (s *Store) Close() error { return s.db.Close() }

// IndexRun indexes a completed (or in-progress) run from the harness store.
func (s *Store) IndexRun(hs *harness.Store, runID string) (*Row, error) {
	st, err := hs.LoadState(runID)
	if err != nil {
		return nil, err
	}
	evs, _, err := hs.LoadEvents(runID)
	if err != nil {
		return nil, err
	}
	row := &Row{
		RunID:           runID,
		Provider:        st.Provider,
		Model:           st.Model,
		Status:          st.Status,
		Steps:           st.Step,
		InputTokens:     st.TotalUsage.InputTokens,
		CachedTokens:    st.TotalUsage.CachedTokens,
		OutputTokens:    st.TotalUsage.OutputTokens,
		ReasoningTokens: st.TotalUsage.ReasoningTokens,
		CostUSD:         st.TotalCost,
		ToolErrors:      st.ToolErrors,
		StartedAt:       st.StartedAt,
	}
	toolStats := map[string]*ToolStat{}
	for _, ev := range evs {
		switch ev.Type {
		case harness.EventModelDone:
			if v, ok := asInt64(ev.Payload["ttft_ms"]); ok && (row.TTFTMs == 0 || v < row.TTFTMs) {
				row.TTFTMs = v
			}
			if v, ok := asInt64(ev.Payload["latency_ms"]); ok {
				row.LatencyMs += v
			}
		case harness.EventToolEnd:
			name, _ := ev.Payload["name"].(string)
			if name == "" {
				name = "unknown"
			}
			ts := toolStats[name]
			if ts == nil {
				ts = &ToolStat{Tool: name}
				toolStats[name] = ts
			}
			ts.Calls++
			if errStr, _ := ev.Payload["error"].(string); errStr != "" {
				ts.Errors++
			}
			if v, ok := asInt64(ev.Payload["raw_bytes"]); ok {
				ts.RawBytes += v
				row.RawBytes += v
			}
			if v, ok := asInt64(ev.Payload["context_bytes"]); ok {
				ts.ContextBytes += v
				row.ContextBytes += v
			}
		}
	}
	_, err = s.db.Exec(`INSERT OR REPLACE INTO runs
(run_id,provider,model,status,steps,input_tokens,cached_tokens,output_tokens,reasoning_tokens,ttft_ms,latency_ms,cost_usd,raw_bytes,context_bytes,tool_errors,retries,started_at)
VALUES(?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?)`,
		row.RunID, row.Provider, row.Model, row.Status, row.Steps,
		row.InputTokens, row.CachedTokens, row.OutputTokens, row.ReasoningTokens,
		row.TTFTMs, row.LatencyMs, row.CostUSD, row.RawBytes, row.ContextBytes,
		row.ToolErrors, row.Retries, row.StartedAt.Format(time.RFC3339Nano),
	)
	if err != nil {
		return nil, err
	}
	for _, ts := range toolStats {
		_, err = s.db.Exec(`INSERT OR REPLACE INTO tools(run_id,tool,calls,errors,raw_bytes,context_bytes) VALUES(?,?,?,?,?,?)`,
			runID, ts.Tool, ts.Calls, ts.Errors, ts.RawBytes, ts.ContextBytes)
		if err != nil {
			return nil, err
		}
	}
	return row, nil
}

// IndexAll indexes every run under the harness store.
func (s *Store) IndexAll(hs *harness.Store) ([]*Row, error) {
	ids, err := hs.ListRuns()
	if err != nil {
		return nil, err
	}
	var rows []*Row
	for _, id := range ids {
		r, err := s.IndexRun(hs, id)
		if err != nil {
			continue
		}
		rows = append(rows, r)
	}
	return rows, nil
}

// Stats returns all run rows.
func (s *Store) Stats() ([]Row, error) {
	rs, err := s.db.Query(`SELECT run_id,provider,model,status,steps,input_tokens,cached_tokens,output_tokens,reasoning_tokens,ttft_ms,latency_ms,cost_usd,raw_bytes,context_bytes,tool_errors,retries,started_at FROM runs ORDER BY started_at DESC`)
	if err != nil {
		return nil, err
	}
	defer func() { _ = rs.Close() }()
	var out []Row
	for rs.Next() {
		var r Row
		var started string
		if err := rs.Scan(&r.RunID, &r.Provider, &r.Model, &r.Status, &r.Steps,
			&r.InputTokens, &r.CachedTokens, &r.OutputTokens, &r.ReasoningTokens,
			&r.TTFTMs, &r.LatencyMs, &r.CostUSD, &r.RawBytes, &r.ContextBytes,
			&r.ToolErrors, &r.Retries, &started); err != nil {
			return nil, err
		}
		r.StartedAt, _ = time.Parse(time.RFC3339Nano, started)
		out = append(out, r)
	}
	return out, rs.Err()
}

// ToolStats returns aggregate tool breakdown.
func (s *Store) ToolStats() ([]ToolStat, error) {
	rs, err := s.db.Query(`SELECT tool, SUM(calls), SUM(errors), SUM(raw_bytes), SUM(context_bytes) FROM tools GROUP BY tool ORDER BY SUM(calls) DESC`)
	if err != nil {
		return nil, err
	}
	defer func() { _ = rs.Close() }()
	var out []ToolStat
	for rs.Next() {
		var t ToolStat
		if err := rs.Scan(&t.Tool, &t.Calls, &t.Errors, &t.RawBytes, &t.ContextBytes); err != nil {
			return nil, err
		}
		out = append(out, t)
	}
	return out, rs.Err()
}

// Diff compares two runs.
func Diff(a, b *Row) string {
	var sb strings.Builder
	fmt.Fprintf(&sb, "%-18s %14s %14s %14s\n", "metric", short(a.RunID), short(b.RunID), "delta")
	fmt.Fprintf(&sb, "%s\n", strings.Repeat("-", 64))
	row := func(name string, av, bv float64, fmtInt bool) {
		d := bv - av
		if fmtInt {
			fmt.Fprintf(&sb, "%-18s %14.0f %14.0f %14.0f\n", name, av, bv, d)
		} else {
			fmt.Fprintf(&sb, "%-18s %14.6f %14.6f %14.6f\n", name, av, bv, d)
		}
	}
	fmt.Fprintf(&sb, "%-18s %14s %14s\n", "provider", a.Provider, b.Provider)
	fmt.Fprintf(&sb, "%-18s %14s %14s\n", "model", a.Model, b.Model)
	row("steps", float64(a.Steps), float64(b.Steps), true)
	row("input_tokens", float64(a.InputTokens), float64(b.InputTokens), true)
	row("cached_tokens", float64(a.CachedTokens), float64(b.CachedTokens), true)
	row("output_tokens", float64(a.OutputTokens), float64(b.OutputTokens), true)
	row("reasoning_tokens", float64(a.ReasoningTokens), float64(b.ReasoningTokens), true)
	row("latency_ms", float64(a.LatencyMs), float64(b.LatencyMs), true)
	row("ttft_ms", float64(a.TTFTMs), float64(b.TTFTMs), true)
	row("cost_usd", a.CostUSD, b.CostUSD, false)
	row("tool_errors", float64(a.ToolErrors), float64(b.ToolErrors), true)
	row("raw_bytes", float64(a.RawBytes), float64(b.RawBytes), true)
	row("context_bytes", float64(a.ContextBytes), float64(b.ContextBytes), true)
	return sb.String()
}

// FormatStats renders an aggregate human table.
func FormatStats(rows []Row, tools []ToolStat) string {
	var sb strings.Builder
	byProv := map[string]int{}
	byModel := map[string]int{}
	var cost float64
	var inTok, outTok int
	for _, r := range rows {
		byProv[r.Provider]++
		byModel[r.Model]++
		cost += r.CostUSD
		inTok += r.InputTokens
		outTok += r.OutputTokens
	}
	fmt.Fprintf(&sb, "runs=%d  cost_usd=%.6f  input_tokens=%d  output_tokens=%d\n\n", len(rows), cost, inTok, outTok)
	sb.WriteString("by provider:\n")
	for k, v := range byProv {
		fmt.Fprintf(&sb, "  %-16s %d\n", k, v)
	}
	sb.WriteString("\nby model:\n")
	for k, v := range byModel {
		fmt.Fprintf(&sb, "  %-24s %d\n", k, v)
	}
	if len(tools) > 0 {
		sb.WriteString("\nby tool:\n")
		fmt.Fprintf(&sb, "  %-16s %6s %6s %10s %10s\n", "tool", "calls", "errors", "raw_B", "ctx_B")
		for _, t := range tools {
			fmt.Fprintf(&sb, "  %-16s %6d %6d %10d %10d\n", t.Tool, t.Calls, t.Errors, t.RawBytes, t.ContextBytes)
		}
	}
	return sb.String()
}

// ExportJSON writes rows as JSON.
func ExportJSON(path string, rows []Row) error {
	data, err := json.MarshalIndent(rows, "", "  ")
	if err != nil {
		return err
	}
	return os.WriteFile(path, data, 0o644)
}

// ExportJSONWriter writes rows as JSON to w.
func ExportJSONWriter(w interface{ Write([]byte) (int, error) }, rows []Row) error {
	enc := json.NewEncoder(w)
	enc.SetIndent("", "  ")
	return enc.Encode(rows)
}

// ExportCSV writes rows as CSV.
func ExportCSV(path string, rows []Row) error {
	f, err := os.Create(path)
	if err != nil {
		return err
	}
	defer func() { _ = f.Close() }()
	w := csv.NewWriter(f)
	_ = w.Write([]string{"run_id", "provider", "model", "status", "steps", "input_tokens", "cached_tokens", "output_tokens", "reasoning_tokens", "ttft_ms", "latency_ms", "cost_usd", "raw_bytes", "context_bytes", "tool_errors"})
	for _, r := range rows {
		_ = w.Write([]string{
			r.RunID, r.Provider, r.Model, r.Status,
			fmt.Sprintf("%d", r.Steps),
			fmt.Sprintf("%d", r.InputTokens), fmt.Sprintf("%d", r.CachedTokens),
			fmt.Sprintf("%d", r.OutputTokens), fmt.Sprintf("%d", r.ReasoningTokens),
			fmt.Sprintf("%d", r.TTFTMs), fmt.Sprintf("%d", r.LatencyMs),
			fmt.Sprintf("%.8f", r.CostUSD),
			fmt.Sprintf("%d", r.RawBytes), fmt.Sprintf("%d", r.ContextBytes),
			fmt.Sprintf("%d", r.ToolErrors),
		})
	}
	w.Flush()
	return w.Error()
}

func asInt64(v any) (int64, bool) {
	switch n := v.(type) {
	case float64:
		return int64(n), true
	case int64:
		return n, true
	case int:
		return int64(n), true
	case json.Number:
		i, err := n.Int64()
		return i, err == nil
	default:
		return 0, false
	}
}

func short(id string) string {
	if len(id) > 8 {
		return id[:8]
	}
	return id
}
