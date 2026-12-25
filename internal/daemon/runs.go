package daemon

import (
	"context"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"sync"
	"time"

	"github.com/google/uuid"

	"github.com/Cole-Z/harnix/internal/auth"
	"github.com/Cole-Z/harnix/internal/config"
	"github.com/Cole-Z/harnix/internal/harness"
	"github.com/Cole-Z/harnix/internal/provider"
	"github.com/Cole-Z/harnix/internal/tools"
)

type managedRun struct {
	summary RunSummary
	cancel  context.CancelFunc
	mu      sync.Mutex
}

var terminalStatuses = map[string]bool{
	StatusDone:     true,
	StatusError:    true,
	StatusCanceled: true,
}

func (d *Daemon) listRuns() []RunSummary {
	d.mu.RLock()
	defer d.mu.RUnlock()
	out := make([]RunSummary, 0, len(d.runs))
	for _, r := range d.runs {
		r.mu.Lock()
		out = append(out, r.summary)
		r.mu.Unlock()
	}
	return out
}

func (d *Daemon) getRun(id string) (*managedRun, bool) {
	d.mu.RLock()
	defer d.mu.RUnlock()
	r, ok := d.runs[id]
	return r, ok
}

func (d *Daemon) setRunStatus(id, status string, extra func(*RunSummary)) {
	d.mu.RLock()
	r, ok := d.runs[id]
	d.mu.RUnlock()
	if !ok {
		return
	}
	r.mu.Lock()
	if terminalStatuses[r.summary.Status] && status != r.summary.Status {
		// Terminal states are immutable.
		sum := r.summary
		r.mu.Unlock()
		_ = persistRunSummary(sum)
		return
	}
	r.summary.Status = status
	r.summary.UpdatedAt = time.Now().UTC()
	if extra != nil {
		extra(&r.summary)
	}
	sum := r.summary
	r.mu.Unlock()
	_ = persistRunSummary(sum)
	d.hub.publish(id, "status", map[string]any{
		"status": sum.Status, "cost_usd": sum.CostUSD,
		"tokens_in": sum.TokensIn, "tokens_out": sum.TokensOut,
		"latency_ms": sum.LatencyMs, "error": sum.Error,
	})
}

func (d *Daemon) createRun(_ context.Context, req CreateRunRequest) (*RunSummary, error) {
	if strings.TrimSpace(req.Prompt) == "" {
		return nil, fmt.Errorf("prompt required")
	}
	spaces, err := loadSpaces()
	if err != nil {
		return nil, err
	}
	var sp *Space
	for i := range spaces.Spaces {
		if spaces.Spaces[i].ID == req.SpaceID {
			sp = &spaces.Spaces[i]
			break
		}
	}
	if sp == nil {
		return nil, fmt.Errorf("space not found")
	}
	provName := req.Provider
	model := req.Model
	if provName == "" {
		provName = sp.DefaultProvider
	}
	if model == "" {
		model = sp.DefaultModel
	}
	if provName == "" {
		provName = "mock"
	}
	if model == "" {
		model = "mock-demo"
	}

	// Runs outlive the HTTP request — use Background so closing the response
	// (or the desktop window) does not cancel active agents.
	primary, err := d.startOneRun(context.Background(), sp, provName, model, req.Prompt, "", "")
	if err != nil {
		return nil, err
	}

	if cw := strings.TrimSpace(req.CompareWith); cw != "" {
		cp, cm, ok := splitProviderModel(cw)
		if !ok {
			return nil, fmt.Errorf("compare_with must be provider/model")
		}
		secondary, err := d.startOneRun(context.Background(), sp, cp, cm, req.Prompt, primary.ID, "")
		if err != nil {
			return primary, nil // primary already running
		}
		d.mu.RLock()
		pr := d.runs[primary.ID]
		d.mu.RUnlock()
		if pr != nil {
			pr.mu.Lock()
			pr.summary.CompareWith = secondary.ID
			sum := pr.summary
			pr.mu.Unlock()
			_ = persistRunSummary(sum)
		}
		primary.CompareWith = secondary.ID
	}
	return primary, nil
}

func splitProviderModel(s string) (provider, model string, ok bool) {
	i := strings.Index(s, "/")
	if i <= 0 || i >= len(s)-1 {
		return "", "", false
	}
	return s[:i], s[i+1:], true
}

func (d *Daemon) startOneRun(parent context.Context, sp *Space, provName, model, prompt, compareOf, compareWith string) (*RunSummary, error) {
	id := uuid.NewString()
	ctx, cancel := context.WithCancel(parent)
	now := time.Now().UTC()
	mr := &managedRun{
		summary: RunSummary{
			ID: id, SpaceID: sp.ID, SpacePath: sp.Path, Status: StatusWorking,
			Provider: provName, Model: model, Prompt: prompt,
			CompareOf: compareOf, CompareWith: compareWith,
			CreatedAt: now, UpdatedAt: now,
		},
		cancel: cancel,
	}
	d.mu.Lock()
	d.runs[id] = mr
	d.sessionAllow[id] = map[string]bool{}
	d.mu.Unlock()
	_ = persistRunSummary(mr.summary)

	d.hub.publish(id, "run_start", map[string]any{
		"space_id": sp.ID, "provider": provName, "model": model, "prompt": prompt,
	})

	d.runsWG.Add(1)
	go d.executeRun(ctx, mr, sp, provName, model, prompt)
	mr.mu.Lock()
	sum := mr.summary
	mr.mu.Unlock()
	return &sum, nil
}

func (d *Daemon) executeRun(ctx context.Context, mr *managedRun, sp *Space, provName, model, prompt string) {
	defer d.runsWG.Done()
	mr.mu.Lock()
	runID := mr.summary.ID
	mr.mu.Unlock()
	start := time.Now()

	cfg := config.Default()
	driverName, baseURLHint := mapProviderDriver(provName)
	cfg.Provider.Name = driverName
	cfg.Model = model
	cfg.WorkDir = sp.Path
	pol, err := loadPolicy()
	if err != nil {
		d.setRunStatus(runID, StatusError, func(s *RunSummary) {
			s.Error = err.Error()
			s.LatencyMs = time.Since(start).Milliseconds()
		})
		d.hub.publish(runID, "error", map[string]any{"error": err.Error()})
		return
	}
	cfg.Tools = config.ToolPolicy{Allow: pol.Allow, Ask: pol.Ask, Deny: pol.Deny}

	apiKey, baseURL := resolveProviderCreds(provName)
	if baseURL == "" {
		baseURL = baseURLHint
	}
	cfg.Provider.APIKey = apiKey
	cfg.Provider.BaseURL = baseURL
	if strings.EqualFold(driverName, "mock") {
		cfg.Provider.APIKey = ""
		cfg.Provider.BaseURL = ""
	}

	prov, err := provider.New(provider.Config{
		Name: cfg.Provider.Name, BaseURL: cfg.Provider.BaseURL,
		APIKey: cfg.Provider.APIKey, Model: cfg.Model,
	})
	if err != nil {
		d.setRunStatus(runID, StatusError, func(s *RunSummary) {
			s.Error = err.Error()
			s.LatencyMs = time.Since(start).Milliseconds()
		})
		d.hub.publish(runID, "error", map[string]any{"error": err.Error()})
		return
	}

	harnixDir := filepath.Join(sp.Path, ".harnix")
	reg := tools.NewRegistry(sp.Path, filepath.Join(harnixDir, "blobs"), cfg.Tools)
	reg.Ask = d.makeAskFunc(runID)

	listener := func(ev harness.Event) {
		// Daemon already published run_start when the managed run was created.
		if ev.Type == harness.EventRunStart {
			return
		}
		payload := ev.Payload
		if payload == nil {
			payload = map[string]any{}
		}
		payload["step"] = ev.Step
		payload["seq"] = ev.Seq
		d.hub.publish(runID, string(ev.Type), payload)
	}

	h, err := harness.New(harness.Options{
		WorkDir: sp.Path, HarnixDir: harnixDir, Config: cfg,
		Provider: prov, Model: model, Tools: reg, Listener: listener,
		RunID: runID,
	})
	if err != nil {
		d.setRunStatus(runID, StatusError, func(s *RunSummary) {
			s.Error = err.Error()
			s.LatencyMs = time.Since(start).Milliseconds()
		})
		return
	}

	st, code := h.Run(ctx, prompt)
	lat := time.Since(start).Milliseconds()
	status := StatusDone
	if ctx.Err() != nil {
		status = StatusCanceled
	} else if code != 0 || (st != nil && (st.Status == "failed" || st.Status == "budget" || st.Status == "loop")) {
		status = StatusError
	}
	errMsg := ""
	if st != nil {
		errMsg = st.LastError
	}
	d.setRunStatus(runID, status, func(s *RunSummary) {
		if st != nil {
			s.CostUSD = st.TotalCost
			s.TokensIn = st.TotalUsage.InputTokens + st.TotalUsage.CachedTokens
			s.TokensOut = st.TotalUsage.OutputTokens + st.TotalUsage.ReasoningTokens
		}
		s.LatencyMs = lat
		s.Error = errMsg
	})
	d.hub.publish(runID, "run_end", map[string]any{
		"status": status, "exit_code": code, "latency_ms": lat,
	})
}

func mapProviderDriver(name string) (driver, baseURL string) {
	switch strings.ToLower(name) {
	case "xai", "grok":
		return "openai", "https://api.x.ai/v1"
	case "openrouter":
		return "openai", "https://openrouter.ai/api/v1"
	case "ollama":
		return "openai", "http://127.0.0.1:11434/v1"
	case "mock", "openai", "anthropic", "google":
		return strings.ToLower(name), ""
	default:
		return "openai", ""
	}
}

func resolveProviderCreds(name string) (apiKey, baseURL string) {
	n := strings.ToLower(name)
	switch n {
	case "xai", "grok":
		r := auth.ResolveAPIKey("xai", "https://api.x.ai/v1", "")
		return r.APIKey, firstNonEmpty(r.BaseURL, "https://api.x.ai/v1")
	case "openrouter":
		r := auth.ResolveAPIKey("openrouter", "https://openrouter.ai/api/v1", "")
		return r.APIKey, firstNonEmpty(r.BaseURL, "https://openrouter.ai/api/v1")
	case "ollama":
		return "ollama", "http://127.0.0.1:11434/v1"
	case "mock":
		return "", ""
	default:
		r := auth.ResolveAPIKey(n, "", "")
		return r.APIKey, r.BaseURL
	}
}

func firstNonEmpty(vals ...string) string {
	for _, v := range vals {
		if strings.TrimSpace(v) != "" {
			return v
		}
	}
	return ""
}

func (d *Daemon) makeAskFunc(runID string) tools.AskFunc {
	return func(ctx context.Context, name string, args map[string]any) bool {
		d.mu.RLock()
		sess := d.sessionAllow[runID]
		d.mu.RUnlock()
		if sess != nil && sess[name] {
			return true
		}

		approvalID := uuid.NewString()
		ch := make(chan string, 1)
		pa := &pendingApproval{
			Approval: Approval{
				ID: approvalID, RunID: runID, Tool: name, Args: args,
				CreatedAt: time.Now().UTC(),
			},
			result: ch,
		}
		d.mu.Lock()
		d.approvals[approvalID] = pa
		d.mu.Unlock()

		d.setRunStatus(runID, StatusBlocked, nil)
		d.hub.publish(runID, "approval_requested", map[string]any{
			"approval_id": approvalID,
			"tool":        name,
			"args":        args,
			"arguments":   args,
		})

		var decision string
		select {
		case decision = <-ch:
		case <-ctx.Done():
			d.mu.Lock()
			delete(d.approvals, approvalID)
			d.mu.Unlock()
			d.hub.publish(runID, "approval_resolved", map[string]any{
				"approval_id": approvalID, "decision": DecisionDeny, "tool": name, "canceled": true,
			})
			return false
		}

		d.mu.Lock()
		delete(d.approvals, approvalID)
		d.mu.Unlock()

		switch decision {
		case DecisionAllow:
			d.setRunStatus(runID, StatusWorking, nil)
			return true
		case DecisionAllowSession:
			d.mu.Lock()
			if d.sessionAllow[runID] == nil {
				d.sessionAllow[runID] = map[string]bool{}
			}
			d.sessionAllow[runID][name] = true
			d.mu.Unlock()
			d.setRunStatus(runID, StatusWorking, nil)
			return true
		default:
			d.setRunStatus(runID, StatusWorking, nil)
			return false
		}
	}
}

func (d *Daemon) resolveApproval(id string, decision string) error {
	switch decision {
	case DecisionAllow, DecisionAllowSession, DecisionDeny:
	default:
		return fmt.Errorf("invalid decision %q", decision)
	}
	d.mu.Lock()
	pa, ok := d.approvals[id]
	d.mu.Unlock()
	if !ok {
		return fmt.Errorf("approval not found")
	}
	select {
	case pa.result <- decision:
		d.hub.publish(pa.RunID, "approval_resolved", map[string]any{
			"approval_id": id, "decision": decision, "tool": pa.Tool,
		})
		return nil
	default:
		return fmt.Errorf("approval already resolved")
	}
}

func (d *Daemon) cancelRun(id string) error {
	r, ok := d.getRun(id)
	if !ok {
		return fmt.Errorf("run not found")
	}
	r.mu.Lock()
	if terminalStatuses[r.summary.Status] {
		r.mu.Unlock()
		return nil
	}
	r.mu.Unlock()

	// Deny & clear any pending approvals for this run before canceling.
	d.mu.Lock()
	var pending []*pendingApproval
	for approvalID, pa := range d.approvals {
		if pa.RunID == id {
			pending = append(pending, pa)
			delete(d.approvals, approvalID)
		}
	}
	d.mu.Unlock()
	for _, pa := range pending {
		select {
		case pa.result <- DecisionDeny:
		default:
		}
		d.hub.publish(id, "approval_resolved", map[string]any{
			"approval_id": pa.ID, "decision": DecisionDeny, "tool": pa.Tool, "canceled": true,
		})
	}

	r.cancel()
	d.setRunStatus(id, StatusCanceled, nil)
	return nil
}

func (d *Daemon) cancelAllRuns() {
	d.mu.RLock()
	ids := make([]string, 0, len(d.runs))
	for id := range d.runs {
		ids = append(ids, id)
	}
	d.mu.RUnlock()
	for _, id := range ids {
		_ = d.cancelRun(id)
	}
}

func (d *Daemon) hydrateRunsFromDisk() {
	idx, err := loadRunsIndex()
	if err != nil || idx == nil {
		return
	}
	d.mu.Lock()
	defer d.mu.Unlock()
	for _, sum := range idx.Runs {
		if _, exists := d.runs[sum.ID]; exists {
			continue
		}
		// Restored runs are terminal from the previous process.
		if !terminalStatuses[sum.Status] {
			sum.Status = StatusCanceled
			sum.Error = "daemon restarted"
			sum.UpdatedAt = time.Now().UTC()
		}
		d.runs[sum.ID] = &managedRun{
			summary: sum,
			cancel:  func() {},
		}
	}
}

func (d *Daemon) connections() ConnectionsResponse {
	providers := []ProviderConnection{
		{ID: "mock", Name: "Mock Demo", Kind: "provider", Auth: "none", Connected: true, Enabled: true, Detail: "Zero-key demo provider"},
		{ID: "openai", Name: "OpenAI", Kind: "provider", Auth: "api_key", Enabled: true},
		{ID: "anthropic", Name: "Anthropic", Kind: "provider", Auth: "api_key", Enabled: true},
		{ID: "google", Name: "Google Gemini", Kind: "provider", Auth: "api_key", Enabled: true},
		{ID: "xai", Name: "xAI Grok", Kind: "provider", Auth: "api_key", Enabled: true, BaseURL: "https://api.x.ai/v1"},
		{ID: "openrouter", Name: "OpenRouter", Kind: "provider", Auth: "oauth", Enabled: true, BaseURL: "https://openrouter.ai/api/v1"},
		{ID: "ollama", Name: "Ollama", Kind: "provider", Auth: "none", Enabled: true, BaseURL: "http://127.0.0.1:11434/v1"},
	}
	st, _ := auth.Load()
	for i := range providers {
		p := &providers[i]
		switch p.ID {
		case "mock":
			p.Connected = true
		case "ollama":
			p.Connected = true
			p.Auth = "available"
		default:
			key, _ := resolveProviderCreds(p.ID)
			if key != "" {
				p.Connected = true
			}
			if st != nil {
				if c, ok := st.Credentials[p.ID]; ok && (c.APIKey != "" || c.AccessToken != "") {
					p.Connected = true
					if c.Method != "" {
						p.Auth = c.Method
					}
				}
				if !p.Connected && p.ID == "openai" {
					if c, ok := st.Credentials["openai"]; ok && c.APIKey != "" {
						p.Connected = true
					}
				}
			}
			if os.Getenv(strings.ToUpper(p.ID)+"_API_KEY") != "" {
				p.Connected = true
				p.Auth = "env"
			}
		}
	}

	mcpStore, _ := loadMCP()
	mcp := []MCPConnection{}
	if mcpStore != nil {
		for _, s := range mcpStore.Servers {
			redacted := s
			if len(s.Env) > 0 {
				keys := make(map[string]string, len(s.Env))
				for k := range s.Env {
					keys[k] = ""
				}
				redacted.Env = keys
			}
			mcp = append(mcp, redacted)
		}
	}

	agents := []ProviderConnection{
		{ID: "claude-code", Name: "Claude Code", Kind: "cli", Auth: "available", Enabled: true, Connected: commandExists("claude")},
		{ID: "codex", Name: "Codex", Kind: "cli", Auth: "available", Enabled: true, Connected: commandExists("codex")},
		{ID: "opencode", Name: "OpenCode", Kind: "cli", Auth: "available", Enabled: true, Connected: commandExists("opencode")},
	}

	return ConnectionsResponse{Providers: providers, MCP: mcp, Agents: agents}
}

func commandExists(name string) bool {
	_, err := exec.LookPath(name)
	return err == nil
}

func (d *Daemon) saveProvider(req ProviderConnectRequest) error {
	name := strings.ToLower(strings.TrimSpace(req.Provider))
	if name == "" {
		return fmt.Errorf("provider required")
	}
	action := strings.ToLower(strings.TrimSpace(req.Action))
	if action == "" {
		action = "connect"
	}
	st, err := auth.Load()
	if err != nil {
		return err
	}
	if st.Credentials == nil {
		st.Credentials = map[string]auth.Credential{}
	}
	switch action {
	case "disconnect", "remove", "delete":
		delete(st.Credentials, name)
		return auth.Save(st)
	case "connect", "update":
		if req.OAuth {
			return fmt.Errorf("oauth pkce must be completed via harnix auth login %s", name)
		}
		if strings.TrimSpace(req.APIKey) == "" {
			return fmt.Errorf("api_key required")
		}
		st.Credentials[name] = auth.Credential{
			Provider:  name,
			APIKey:    req.APIKey,
			BaseURL:   req.BaseURL,
			Method:    "api_key",
			UpdatedAt: time.Now().UTC(),
		}
		return auth.Save(st)
	default:
		return fmt.Errorf("action must be connect|disconnect")
	}
}

func (d *Daemon) mutateMCP(req MCPConnectRequest) error {
	return mutateMCPStore(func(st *mcpStore) error {
		switch strings.ToLower(req.Action) {
		case "add":
			if req.Name == "" {
				return fmt.Errorf("name required")
			}
			for _, s := range st.Servers {
				if s.Name == req.Name {
					return fmt.Errorf("mcp server %q already exists", req.Name)
				}
			}
			enabled := true
			if req.Enabled != nil {
				enabled = *req.Enabled
			}
			st.Servers = append(st.Servers, MCPConnection{
				Name: req.Name, Transport: req.Transport, Command: req.Command,
				URL: req.URL, Env: req.Env, Enabled: enabled,
			})
		case "toggle":
			found := false
			for i := range st.Servers {
				if st.Servers[i].Name == req.Name {
					if req.Enabled != nil {
						st.Servers[i].Enabled = *req.Enabled
					} else {
						st.Servers[i].Enabled = !st.Servers[i].Enabled
					}
					found = true
					break
				}
			}
			if !found {
				return fmt.Errorf("mcp server %q not found", req.Name)
			}
		case "remove":
			out := st.Servers[:0]
			for _, s := range st.Servers {
				if s.Name != req.Name {
					out = append(out, s)
				}
			}
			st.Servers = out
		default:
			return fmt.Errorf("action must be add|toggle|remove")
		}
		return nil
	})
}
