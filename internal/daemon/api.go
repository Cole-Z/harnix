package daemon

import (
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/google/uuid"

	"github.com/Cole-Z/harnix/internal/config"
	"github.com/Cole-Z/harnix/internal/connect"
	"github.com/Cole-Z/harnix/internal/harness"
	"github.com/Cole-Z/harnix/internal/metrics"
	"github.com/Cole-Z/harnix/internal/voice"
)

func (d *Daemon) routes() http.Handler {
	mux := http.NewServeMux()
	mux.HandleFunc("/v1/health", d.withAuth(false, d.handleHealth))
	mux.HandleFunc("/v1/spaces", d.withAuthMethod(true, map[string]http.HandlerFunc{
		http.MethodGet:  d.handleListSpaces,
		http.MethodPost: d.handleCreateSpace,
	}))
	mux.HandleFunc("/v1/spaces/", d.withAuth(true, d.handleSpaceID))
	mux.HandleFunc("/v1/runs", d.withAuthMethod(true, map[string]http.HandlerFunc{
		http.MethodGet:  d.handleListRuns,
		http.MethodPost: d.handleCreateRun,
	}))
	mux.HandleFunc("/v1/runs/", d.withAuth(false, d.handleRunSub))
	mux.HandleFunc("/v1/approvals/", d.withAuth(true, d.handleApproval))
	mux.HandleFunc("/v1/connections", d.withAuth(false, d.handleConnections))
	mux.HandleFunc("/v1/connections/provider", d.withAuth(true, d.handleProviderConnect))
	mux.HandleFunc("/v1/connections/mcp", d.withAuth(true, d.handleMCPConnect))
	mux.HandleFunc("/v1/connections/subscription", d.withAuth(true, d.handleSubscriptionConnect))
	mux.HandleFunc("/v1/policy", d.withAuthMethod(true, map[string]http.HandlerFunc{
		http.MethodGet: d.handleGetPolicy,
		http.MethodPut: d.handlePutPolicy,
	}))
	mux.HandleFunc("/v1/diff", d.withAuth(false, d.handleDiff))
	mux.HandleFunc("/v1/stats", d.withAuth(false, d.handleStats))
	mux.HandleFunc("/v1/voice/transcribe", d.withAuth(false, d.handleTranscribe))
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		d.applyCORS(w, r)
		if r.Method == http.MethodOptions {
			// Host check on preflight (AppSec).
			if !connect.RequestHostOK(r.Host, connect.AddrIsLoopback(d.Addr())) {
				http.Error(w, "invalid host", http.StatusForbidden)
				return
			}
			w.WriteHeader(http.StatusNoContent)
			return
		}
		mux.ServeHTTP(w, r)
	})
}

func (d *Daemon) applyCORS(w http.ResponseWriter, r *http.Request) {
	origin := r.Header.Get("Origin")
	if origin == "" {
		return
	}
	if !connect.OriginOK(origin, connect.AddrIsLoopback(d.Addr())) {
		return
	}
	w.Header().Set("Access-Control-Allow-Origin", origin)
	w.Header().Set("Vary", "Origin")
	w.Header().Set("Access-Control-Allow-Headers", "Authorization, Content-Type")
	w.Header().Set("Access-Control-Allow-Methods", "GET, POST, PUT, DELETE, OPTIONS")
}

type handlerFunc func(http.ResponseWriter, *http.Request)

func (d *Daemon) withAuth(requireJSON bool, next handlerFunc) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		needJSON := requireJSON && (r.Method == http.MethodPost || r.Method == http.MethodPut || r.Method == http.MethodPatch)
		if !connect.GuardHTTP(w, r, d.Addr(), d.token, needJSON) {
			return
		}
		next(w, r)
	}
}

func (d *Daemon) withAuthMethod(requireJSON bool, methods map[string]http.HandlerFunc) http.HandlerFunc {
	return d.withAuth(requireJSON, func(w http.ResponseWriter, r *http.Request) {
		h, ok := methods[r.Method]
		if !ok {
			http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
			return
		}
		h(w, r)
	})
}

func writeJSON(w http.ResponseWriter, status int, v any) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(v)
}

func writeErr(w http.ResponseWriter, status int, msg string) {
	writeJSON(w, status, map[string]any{"error": msg})
}

func (d *Daemon) handleHealth(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodGet {
		http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
		return
	}
	writeJSON(w, 200, map[string]any{"ok": true, "version": d.version, "addr": d.Addr()})
}

func (d *Daemon) handleListSpaces(w http.ResponseWriter, r *http.Request) {
	st, err := loadSpaces()
	if err != nil {
		writeErr(w, 500, err.Error())
		return
	}
	out := make([]Space, len(st.Spaces))
	for i := range st.Spaces {
		out[i] = st.Spaces[i]
		out[i].Trust = spaceTrust(&st.Spaces[i])
	}
	writeJSON(w, 200, out)
}

func (d *Daemon) handleCreateSpace(w http.ResponseWriter, r *http.Request) {
	var req CreateSpaceRequest
	if err := json.NewDecoder(io.LimitReader(r.Body, 1<<20)).Decode(&req); err != nil {
		writeErr(w, 400, "invalid json")
		return
	}
	abs, err := normalizeSpacePath(req.Path)
	if err != nil {
		writeErr(w, 400, err.Error())
		return
	}
	if st, err := os.Stat(abs); err != nil || !st.IsDir() {
		writeErr(w, 400, "path must be an existing directory")
		return
	}
	name := strings.TrimSpace(req.Name)
	if name == "" || name == string(filepath.Separator) || isFilesystemRoot(abs) {
		name = filepath.Base(abs)
		if name == "" || name == string(filepath.Separator) || isFilesystemRoot(abs) {
			name = "workspace"
		}
	}
	trust := TrustUntrusted
	if req.Trust != "" {
		t, err := validateTrustValue(req.Trust)
		if err != nil {
			writeErr(w, 400, err.Error())
			return
		}
		trust = t
	}

	var out Space
	reused := false
	if err := mutateSpaces(func(st *SpaceStore) error {
		for i := range st.Spaces {
			if sameSpacePath(st.Spaces[i].Path, abs) {
				// Reuse existing Space for the same folder (no duplicates).
				if name != "" && st.Spaces[i].Name != name && strings.TrimSpace(req.Name) != "" {
					st.Spaces[i].Name = name
				}
				// Normalize stored path to the canonical form.
				st.Spaces[i].Path = abs
				out = st.Spaces[i]
				reused = true
				return nil
			}
		}
		sp := Space{
			ID: uuid.NewString(), Name: name, Path: abs,
			DefaultProvider: firstNonEmpty(req.DefaultProvider, "mock"),
			DefaultModel:    firstNonEmpty(req.DefaultModel, "mock-demo"),
			Trust:           trust,
		}
		st.Spaces = append(st.Spaces, sp)
		out = sp
		return nil
	}); err != nil {
		writeErr(w, 500, err.Error())
		return
	}
	if reused {
		writeJSON(w, 200, out)
		return
	}
	writeJSON(w, 201, out)
}

func (d *Daemon) handleSpaceID(w http.ResponseWriter, r *http.Request) {
	path := strings.TrimPrefix(r.URL.Path, "/v1/spaces/")
	path = strings.Trim(path, "/")
	if path == "" {
		writeErr(w, 404, "not found")
		return
	}
	parts := strings.Split(path, "/")
	id := parts[0]
	if len(parts) == 2 && parts[1] == "trust" {
		if r.Method != http.MethodPost {
			http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
			return
		}
		d.handleSpaceTrust(w, r, id)
		return
	}
	if len(parts) != 1 || r.Method != http.MethodDelete {
		http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
		return
	}
	found := false
	if err := mutateSpaces(func(st *SpaceStore) error {
		out := st.Spaces[:0]
		for _, s := range st.Spaces {
			if s.ID == id {
				found = true
				continue
			}
			out = append(out, s)
		}
		if !found {
			return fmt.Errorf("space not found")
		}
		st.Spaces = out
		return nil
	}); err != nil {
		if err.Error() == "space not found" {
			writeErr(w, 404, "space not found")
			return
		}
		writeErr(w, 500, err.Error())
		return
	}
	writeJSON(w, 200, map[string]any{"ok": true})
}

func (d *Daemon) handleSpaceTrust(w http.ResponseWriter, r *http.Request, id string) {
	id = strings.TrimSpace(id)
	if id == "" {
		writeErr(w, 404, "space not found")
		return
	}
	var req SpaceTrustRequest
	if err := json.NewDecoder(io.LimitReader(r.Body, 1<<20)).Decode(&req); err != nil {
		writeErr(w, 400, "invalid json")
		return
	}
	trust, err := validateTrustValue(req.Trust)
	if err != nil {
		writeErr(w, 400, err.Error())
		return
	}
	var updated Space
	found := false
	if err := mutateSpaces(func(st *SpaceStore) error {
		for i := range st.Spaces {
			if st.Spaces[i].ID == id {
				st.Spaces[i].Trust = trust
				// Re-normalize empty/legacy trust representations on write.
				st.Spaces[i].Trust = spaceTrust(&st.Spaces[i])
				updated = st.Spaces[i]
				found = true
				return nil
			}
		}
		return fmt.Errorf("space not found")
	}); err != nil {
		if err.Error() == "space not found" {
			writeErr(w, 404, "space not found")
			return
		}
		writeErr(w, 500, err.Error())
		return
	}
	if !found {
		writeErr(w, 404, "space not found")
		return
	}
	writeJSON(w, 200, updated)
}

func (d *Daemon) handleListRuns(w http.ResponseWriter, r *http.Request) {
	writeJSON(w, 200, d.listRuns())
}

func (d *Daemon) handleCreateRun(w http.ResponseWriter, r *http.Request) {
	var req CreateRunRequest
	if err := json.NewDecoder(io.LimitReader(r.Body, 4<<20)).Decode(&req); err != nil {
		writeErr(w, 400, "invalid json")
		return
	}
	sum, err := d.createRun(r.Context(), req)
	if err != nil {
		writeErr(w, 400, err.Error())
		return
	}
	writeJSON(w, 201, sum)
}

func (d *Daemon) handleRunSub(w http.ResponseWriter, r *http.Request) {
	path := strings.TrimPrefix(r.URL.Path, "/v1/runs/")
	parts := strings.Split(strings.Trim(path, "/"), "/")
	if len(parts) < 2 {
		writeErr(w, 404, "not found")
		return
	}
	runID, action := parts[0], parts[1]
	switch action {
	case "events":
		if r.Method != http.MethodGet {
			http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
			return
		}
		d.handleSSE(w, r, runID)
	case "cancel":
		if r.Method != http.MethodPost {
			http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
			return
		}
		if err := d.cancelRun(runID); err != nil {
			writeErr(w, 404, err.Error())
			return
		}
		writeJSON(w, 200, map[string]any{"ok": true})
	case "trace":
		if r.Method != http.MethodGet {
			http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
			return
		}
		d.handleTrace(w, r, runID)
	case "replay":
		if r.Method != http.MethodGet {
			http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
			return
		}
		d.handleReplay(w, r, runID)
	default:
		writeErr(w, 404, "not found")
	}
}

func (d *Daemon) handleSSE(w http.ResponseWriter, r *http.Request, runID string) {
	if _, ok := d.getRun(runID); !ok {
		writeErr(w, 404, "unknown run")
		return
	}
	flusher, ok := w.(http.Flusher)
	if !ok {
		writeErr(w, 500, "streaming unsupported")
		return
	}
	w.Header().Set("Content-Type", "text/event-stream")
	w.Header().Set("Cache-Control", "no-cache")
	w.Header().Set("Connection", "keep-alive")
	w.WriteHeader(200)
	flusher.Flush()

	ch, hist, unsub := d.hub.subscribe(runID)
	defer unsub()

	writeEv := func(ev StreamEvent) {
		b, _ := json.Marshal(ev)
		_, _ = fmt.Fprintf(w, "event: %s\ndata: %s\n\n", ev.Type, b)
		flusher.Flush()
	}
	for _, ev := range hist {
		writeEv(ev)
	}

	ticker := time.NewTicker(15 * time.Second)
	defer ticker.Stop()

	for {
		select {
		case <-r.Context().Done():
			return
		case <-ticker.C:
			_, _ = fmt.Fprintf(w, ": ping\n\n")
			flusher.Flush()
		case ev, ok := <-ch:
			if !ok {
				return
			}
			writeEv(ev)
		}
	}
}

func (d *Daemon) handleApproval(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
		return
	}
	id := strings.TrimPrefix(r.URL.Path, "/v1/approvals/")
	id = strings.Trim(id, "/")
	var req ApprovalRequest
	if err := json.NewDecoder(io.LimitReader(r.Body, 1<<20)).Decode(&req); err != nil {
		writeErr(w, 400, "invalid json")
		return
	}
	if err := d.resolveApproval(id, req.Decision); err != nil {
		writeErr(w, 400, err.Error())
		return
	}
	writeJSON(w, 200, map[string]any{"ok": true})
}

func (d *Daemon) handleConnections(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodGet {
		http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
		return
	}
	writeJSON(w, 200, d.connections())
}

func (d *Daemon) handleProviderConnect(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
		return
	}
	var req ProviderConnectRequest
	if err := json.NewDecoder(io.LimitReader(r.Body, 1<<20)).Decode(&req); err != nil {
		writeErr(w, 400, "invalid json")
		return
	}
	resp, err := d.saveProvider(req)
	if err != nil {
		writeErr(w, 400, err.Error())
		return
	}
	writeJSON(w, 200, resp)
}

func (d *Daemon) handleMCPConnect(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
		return
	}
	var req MCPConnectRequest
	if err := json.NewDecoder(io.LimitReader(r.Body, 1<<20)).Decode(&req); err != nil {
		writeErr(w, 400, "invalid json")
		return
	}
	if err := d.mutateMCP(req); err != nil {
		writeErr(w, 400, err.Error())
		return
	}
	writeJSON(w, 200, map[string]any{"ok": true})
}

func (d *Daemon) handleSubscriptionConnect(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
		return
	}
	var req SubscriptionCLIRequest
	if err := json.NewDecoder(io.LimitReader(r.Body, 1<<20)).Decode(&req); err != nil {
		writeErr(w, 400, "invalid json")
		return
	}
	resp, err := d.handleSubscriptionAction(req)
	if err != nil {
		if resp != nil {
			writeJSON(w, 400, map[string]any{"error": err.Error(), "status": resp.Status})
			return
		}
		writeErr(w, 400, err.Error())
		return
	}
	writeJSON(w, 200, resp)
}

func (d *Daemon) handleGetPolicy(w http.ResponseWriter, r *http.Request) {
	pol, err := loadPolicy()
	if err != nil {
		writeErr(w, 500, err.Error())
		return
	}
	writeJSON(w, 200, pol)
}

func (d *Daemon) handlePutPolicy(w http.ResponseWriter, r *http.Request) {
	var pol PolicyView
	if err := json.NewDecoder(io.LimitReader(r.Body, 1<<20)).Decode(&pol); err != nil {
		writeErr(w, 400, "invalid json")
		return
	}
	if err := savePolicy(pol); err != nil {
		writeErr(w, 500, err.Error())
		return
	}
	writeJSON(w, 200, pol)
}

func (d *Daemon) spaceForRun(runID string) (*Space, error) {
	r, ok := d.getRun(runID)
	if !ok {
		return nil, fmt.Errorf("run not found")
	}
	r.mu.Lock()
	spaceID := r.summary.SpaceID
	spacePath := r.summary.SpacePath
	r.mu.Unlock()
	st, err := loadSpaces()
	if err != nil {
		return nil, err
	}
	for i := range st.Spaces {
		if st.Spaces[i].ID == spaceID {
			return &st.Spaces[i], nil
		}
	}
	if spacePath != "" {
		return &Space{ID: spaceID, Path: spacePath}, nil
	}
	return nil, fmt.Errorf("space not found")
}

func (d *Daemon) handleTrace(w http.ResponseWriter, r *http.Request, runID string) {
	sp, err := d.spaceForRun(runID)
	if err != nil {
		// Fall back to scanning all spaces for a persisted harness run.
		if row, err2 := d.findPersistedRun(runID); err2 == nil {
			writeJSON(w, 200, row)
			return
		}
		writeErr(w, 404, err.Error())
		return
	}
	hs, err := harness.NewStore(filepath.Join(sp.Path, ".harnix"))
	if err != nil {
		writeErr(w, 500, err.Error())
		return
	}
	ms, err := metrics.Open(filepath.Join(sp.Path, ".harnix"))
	if err != nil {
		writeErr(w, 500, err.Error())
		return
	}
	defer func() { _ = ms.Close() }()
	row, err := ms.IndexRun(hs, runID)
	if err != nil {
		evs := d.hub.history(runID)
		writeJSON(w, 200, map[string]any{"run_id": runID, "events": evs, "note": "live buffer"})
		return
	}
	writeJSON(w, 200, row)
}

func (d *Daemon) handleReplay(w http.ResponseWriter, r *http.Request, runID string) {
	evs := d.hub.history(runID)
	if len(evs) > 0 {
		writeJSON(w, 200, map[string]any{"run_id": runID, "events": evs})
		return
	}
	if events, err := d.loadPersistedEvents(runID); err == nil {
		writeJSON(w, 200, map[string]any{"run_id": runID, "events": events})
		return
	}
	if row, err := d.findPersistedRun(runID); err == nil {
		writeJSON(w, 200, map[string]any{"run_id": runID, "trace": row, "note": "persisted after restart"})
		return
	}
	writeErr(w, 404, "run not found")
}

func (d *Daemon) loadPersistedEvents(runID string) ([]harness.Event, error) {
	if sp, err := d.spaceForRun(runID); err == nil {
		hs, err := harness.NewStore(filepath.Join(sp.Path, ".harnix"))
		if err == nil {
			events, _, err := hs.LoadEvents(runID)
			if err == nil {
				return events, nil
			}
		}
	}
	st, err := loadSpaces()
	if err != nil {
		return nil, err
	}
	for _, sp := range st.Spaces {
		hs, err := harness.NewStore(filepath.Join(sp.Path, ".harnix"))
		if err != nil {
			continue
		}
		events, _, err := hs.LoadEvents(runID)
		if err == nil {
			return events, nil
		}
	}
	// Also scan persisted run index for space path after restart or space deletion.
	if mr, ok := d.getRun(runID); ok {
		mr.mu.Lock()
		spaceID := mr.summary.SpaceID
		spacePath := mr.summary.SpacePath
		mr.mu.Unlock()
		if spacePath != "" {
			hs, err := harness.NewStore(filepath.Join(spacePath, ".harnix"))
			if err == nil {
				events, _, err := hs.LoadEvents(runID)
				if err == nil {
					return events, nil
				}
			}
		}
		for _, sp := range st.Spaces {
			if sp.ID != spaceID {
				continue
			}
			hs, err := harness.NewStore(filepath.Join(sp.Path, ".harnix"))
			if err != nil {
				break
			}
			events, _, err := hs.LoadEvents(runID)
			if err == nil {
				return events, nil
			}
		}
	}
	return nil, fmt.Errorf("not found")
}

func (d *Daemon) findPersistedRun(runID string) (any, error) {
	if sp, err := d.spaceForRun(runID); err == nil && sp.Path != "" {
		hs, err := harness.NewStore(filepath.Join(sp.Path, ".harnix"))
		if err == nil {
			ms, err := metrics.Open(filepath.Join(sp.Path, ".harnix"))
			if err == nil {
				row, err := ms.IndexRun(hs, runID)
				_ = ms.Close()
				if err == nil {
					return row, nil
				}
			}
		}
	}
	st, err := loadSpaces()
	if err != nil {
		return nil, err
	}
	for _, sp := range st.Spaces {
		hs, err := harness.NewStore(filepath.Join(sp.Path, ".harnix"))
		if err != nil {
			continue
		}
		ms, err := metrics.Open(filepath.Join(sp.Path, ".harnix"))
		if err != nil {
			continue
		}
		row, err := ms.IndexRun(hs, runID)
		_ = ms.Close()
		if err == nil {
			return row, nil
		}
	}
	return nil, fmt.Errorf("not found")
}

func (d *Daemon) handleDiff(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodGet {
		http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
		return
	}
	aID := r.URL.Query().Get("a")
	bID := r.URL.Query().Get("b")
	if aID == "" || bID == "" {
		writeErr(w, 400, "a and b query params required")
		return
	}
	aSum, aOK := d.getRun(aID)
	bSum, bOK := d.getRun(bID)
	if aOK && bOK {
		aSum.mu.Lock()
		as := aSum.summary
		aSum.mu.Unlock()
		bSum.mu.Lock()
		bs := bSum.summary
		bSum.mu.Unlock()
		writeJSON(w, 200, map[string]any{"a": as, "b": bs})
		return
	}
	writeJSON(w, 200, map[string]any{
		"a":    map[string]any{"run_id": aID},
		"b":    map[string]any{"run_id": bID},
		"note": "run summaries unavailable; compare via CLI harnix diff",
	})
}

func (d *Daemon) handleStats(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodGet {
		http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
		return
	}
	runs := d.listRuns()
	byProv := map[string]map[string]any{}
	var totalCost float64
	var totalTokens int
	for _, run := range runs {
		key := run.Provider + "/" + run.Model
		row, ok := byProv[key]
		if !ok {
			row = map[string]any{"provider": run.Provider, "model": run.Model, "runs": 0, "cost_usd": 0.0, "tokens": 0, "latency_ms": int64(0)}
			byProv[key] = row
		}
		row["runs"] = row["runs"].(int) + 1
		row["cost_usd"] = row["cost_usd"].(float64) + run.CostUSD
		row["tokens"] = row["tokens"].(int) + run.TokensIn + run.TokensOut
		row["latency_ms"] = row["latency_ms"].(int64) + run.LatencyMs
		totalCost += run.CostUSD
		totalTokens += run.TokensIn + run.TokensOut
	}
	rows := make([]map[string]any, 0, len(byProv))
	for _, v := range byProv {
		rows = append(rows, v)
	}
	writeJSON(w, 200, map[string]any{
		"total_cost_usd": totalCost,
		"total_tokens":   totalTokens,
		"runs":           len(runs),
		"by_provider":    rows,
	})
}

const maxVoiceUploadBytes = 32 << 20

func sanitizeVoiceExt(name string) string {
	ext := strings.ToLower(filepath.Ext(name))
	switch ext {
	case ".webm", ".wav", ".mp3", ".m4a", ".ogg", ".flac", ".mp4", ".mpeg", ".mpga":
		return ext
	default:
		return ".webm"
	}
}

func (d *Daemon) handleTranscribe(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
		return
	}
	r.Body = http.MaxBytesReader(w, r.Body, maxVoiceUploadBytes)
	if err := r.ParseMultipartForm(maxVoiceUploadBytes); err != nil {
		// also accept raw body with content-type audio/*
		ct := r.Header.Get("Content-Type")
		if strings.HasPrefix(ct, "audio/") || ct == "application/octet-stream" {
			tmp, err := os.CreateTemp("", "harnix-voice-*.webm")
			if err != nil {
				writeErr(w, 500, err.Error())
				return
			}
			defer func() { _ = os.Remove(tmp.Name()); _ = tmp.Close() }()
			if _, err := io.Copy(tmp, r.Body); err != nil {
				writeErr(w, 400, err.Error())
				return
			}
			_ = tmp.Close()
			d.doTranscribe(w, r, tmp.Name())
			return
		}
		if strings.Contains(err.Error(), "request body too large") || strings.Contains(err.Error(), "http: request body too large") {
			writeErr(w, 413, "audio upload exceeds 32MB limit")
			return
		}
		writeErr(w, 400, "multipart form or audio body required")
		return
	}
	f, hdr, err := r.FormFile("audio")
	if err != nil {
		f, hdr, err = r.FormFile("file")
	}
	if err != nil {
		writeErr(w, 400, "audio file field required")
		return
	}
	defer func() { _ = f.Close() }()
	ext := sanitizeVoiceExt(hdr.Filename)
	tmp, err := os.CreateTemp("", "harnix-voice-*"+ext)
	if err != nil {
		writeErr(w, 500, err.Error())
		return
	}
	defer func() { _ = os.Remove(tmp.Name()); _ = tmp.Close() }()
	limited := io.LimitReader(f, maxVoiceUploadBytes+1)
	n, err := io.Copy(tmp, limited)
	if err != nil {
		writeErr(w, 400, err.Error())
		return
	}
	if n > maxVoiceUploadBytes {
		writeErr(w, 413, "audio upload exceeds 32MB limit")
		return
	}
	_ = tmp.Close()
	d.doTranscribe(w, r, tmp.Name())
}

func loadVoiceConfig() config.VoiceConfig {
	vcfg := config.Default().Voice
	candidates := []string{
		"harnix.yaml",
		filepath.Join(".", "harnix.yaml"),
	}
	if home, err := os.UserHomeDir(); err == nil {
		candidates = append(candidates, filepath.Join(home, ".harnix", "harnix.yaml"))
	}
	if dir, err := HomeDir(); err == nil {
		candidates = append(candidates, filepath.Join(dir, "harnix.yaml"))
	}
	for _, p := range candidates {
		cfg, err := config.Load(p)
		if err != nil {
			continue
		}
		if cfg.Voice.STTProvider != "" || cfg.Voice.STTModel != "" || cfg.Voice.STTAPIKey != "" {
			return cfg.Voice
		}
	}
	return vcfg
}

func (d *Daemon) doTranscribe(w http.ResponseWriter, r *http.Request, path string) {
	vcfg := loadVoiceConfig()
	q := r.URL.Query().Get("provider")
	if q != "" {
		vcfg.STTProvider = q
	}
	if vcfg.STTProvider == "" {
		vcfg.STTProvider = "openai"
	}
	keyProv := vcfg.STTProvider
	if keyProv == "mock" {
		keyProv = "openai"
	}
	key := strings.TrimSpace(vcfg.STTAPIKey)
	if key == "" {
		key, _ = resolveProviderCreds(keyProv)
	}
	tr, err := voice.Transcribe(r.Context(), voice.TranscribeOptions{
		Config: vcfg, APIKey: key, AudioPath: path,
		MockText: "mock transcript: summarize this repository",
	})
	if err != nil {
		writeErr(w, 500, err.Error())
		return
	}
	writeJSON(w, 200, map[string]any{
		"text": tr.Text, "provider": tr.Provider, "model": tr.Model,
		"latency_ms": tr.Latency.Milliseconds(),
	})
}
