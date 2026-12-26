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
	"github.com/Cole-Z/harnix/internal/subcli"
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
	trust := spaceTrust(sp)
	if trust == TrustUntrusted {
		return nil, fmt.Errorf("workspace is untrusted — trust this folder before running agents")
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
	if subcli.IsSubscription(provName) {
		model = firstNonEmpty(model, provName)
	}

	sessionID := strings.TrimSpace(req.SessionID)
	if sessionID == "" {
		sessionID = uuid.NewString()
	} else if err := harness.SafeRunID(sessionID); err != nil {
		// Session IDs reuse SafeRunID rules (no path traversal).
		return nil, fmt.Errorf("invalid session_id: %w", err)
	}

	// Runs outlive the HTTP request — use Background so closing the response
	// (or the desktop window) does not cancel active agents.
	primary, err := d.startOneRun(context.Background(), sp, provName, model, req.Prompt, "", "", sessionID)
	if err != nil {
		return nil, err
	}

	if cw := strings.TrimSpace(req.CompareWith); cw != "" {
		cp, cm, ok := splitProviderModel(cw)
		if !ok {
			return nil, fmt.Errorf("compare_with must be provider/model")
		}
		if subcli.IsSubscription(cp) {
			return nil, fmt.Errorf("compare_with does not support subscription CLIs")
		}
		secondary, err := d.startOneRun(context.Background(), sp, cp, cm, req.Prompt, primary.ID, "", sessionID)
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

func (d *Daemon) startOneRun(parent context.Context, sp *Space, provName, model, prompt, compareOf, compareWith, sessionID string) (*RunSummary, error) {
	id := uuid.NewString()
	ctx, cancel := context.WithCancel(parent)
	now := time.Now().UTC()
	mr := &managedRun{
		summary: RunSummary{
			ID: id, SpaceID: sp.ID, SpacePath: sp.Path, SessionID: sessionID,
			Status: StatusWorking,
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
		"space_id": sp.ID, "session_id": sessionID, "provider": provName, "model": model, "prompt": prompt,
	})

	d.runsWG.Add(1)
	go d.executeRun(ctx, mr, sp, provName, model, prompt, sessionID)
	mr.mu.Lock()
	sum := mr.summary
	mr.mu.Unlock()
	return &sum, nil
}

func (d *Daemon) executeRun(ctx context.Context, mr *managedRun, sp *Space, provName, model, prompt, sessionID string) {
	mr.mu.Lock()
	runID := mr.summary.ID
	mr.mu.Unlock()
	start := time.Now()

	trust := spaceTrust(sp)
	if trust == TrustUntrusted {
		d.runsWG.Done()
		d.setRunStatus(runID, StatusError, func(s *RunSummary) {
			s.Error = "workspace is untrusted"
			s.LatencyMs = time.Since(start).Milliseconds()
		})
		d.hub.publish(runID, "error", map[string]any{"error": "workspace is untrusted"})
		return
	}

	prior := d.findPriorSessionRun(sp.ID, sessionID, runID)
	continueCLI := prior != nil && subcli.IsSubscription(provName)

	if subcli.IsSubscription(provName) {
		extra := ""
		if prior != nil && !continueCLI {
			extra = d.loadSessionContext(sp, prior)
		}
		d.executeSubscriptionCLI(ctx, mr, sp, provName, prompt, continueCLI, extra)
		return
	}

	defer d.runsWG.Done()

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
	cfg.Tools = policyForTrust(config.ToolPolicy{Allow: pol.Allow, Ask: pol.Ask, Deny: pol.Deny}, trust)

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

	var seed []provider.Message
	if prior != nil {
		seed = d.loadSessionMessages(sp, prior)
	}

	h, err := harness.New(harness.Options{
		WorkDir: sp.Path, HarnixDir: harnixDir, Config: cfg,
		Provider: prov, Model: model, Tools: reg, Listener: listener,
		RunID: runID, SeedMessages: seed,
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

func (d *Daemon) findPriorSessionRun(spaceID, sessionID, excludeID string) *RunSummary {
	if sessionID == "" {
		return nil
	}
	var best *RunSummary
	d.mu.RLock()
	defer d.mu.RUnlock()
	for _, r := range d.runs {
		r.mu.Lock()
		sum := r.summary
		r.mu.Unlock()
		if sum.ID == excludeID || sum.SpaceID != spaceID || sum.SessionID != sessionID {
			continue
		}
		if sum.CompareOf != "" {
			continue // skip compare secondary legs
		}
		if !terminalStatuses[sum.Status] {
			continue
		}
		if best == nil || sum.CreatedAt.After(best.CreatedAt) {
			cp := sum
			best = &cp
		}
	}
	return best
}

func (d *Daemon) loadSessionMessages(sp *Space, prior *RunSummary) []provider.Message {
	if sp == nil || prior == nil {
		return nil
	}
	store, err := harness.NewStore(filepath.Join(sp.Path, ".harnix"))
	if err != nil {
		return nil
	}
	st, err := store.LoadState(prior.ID)
	if err != nil || st == nil {
		return nil
	}
	out := make([]provider.Message, 0, len(st.Messages))
	for _, m := range st.Messages {
		if m.Role == provider.RoleSystem || m.Role == provider.RoleUser || m.Role == provider.RoleAssistant {
			// Drop incomplete tool-call turns for seed safety.
			if m.Role == provider.RoleAssistant && len(m.ToolCalls) > 0 {
				if m.Content == "" {
					continue
				}
				m.ToolCalls = nil
			}
			out = append(out, m)
		}
	}
	return out
}

func (d *Daemon) loadSessionContext(sp *Space, prior *RunSummary) string {
	msgs := d.loadSessionMessages(sp, prior)
	if len(msgs) == 0 && prior != nil {
		return "User: " + prior.Prompt
	}
	var b strings.Builder
	for _, m := range msgs {
		if m.Content == "" {
			continue
		}
		switch m.Role {
		case provider.RoleUser:
			b.WriteString("User: ")
		case provider.RoleAssistant:
			b.WriteString("Assistant: ")
		default:
			continue
		}
		b.WriteString(m.Content)
		b.WriteByte('\n')
	}
	s := b.String()
	if len(s) > 8000 {
		return s[len(s)-8000:]
	}
	return s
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

	subs := make([]ProviderConnection, 0, 4)
	for _, st := range subcli.ProbeAll(context.Background()) {
		subs = append(subs, subscriptionConnection(st))
	}

	// Agents kept for backward-compatible clients; OpenCode now lives in subscriptions.
	agents := []ProviderConnection{}

	return ConnectionsResponse{Providers: providers, Subscriptions: subs, MCP: mcp, Agents: agents}
}

func (d *Daemon) saveProvider(req ProviderConnectRequest) (*ProviderConnectResponse, error) {
	name := strings.ToLower(strings.TrimSpace(req.Provider))
	if name == "" {
		return nil, fmt.Errorf("provider required")
	}
	action := strings.ToLower(strings.TrimSpace(req.Action))
	if action == "" {
		if req.OAuth {
			action = "oauth_login"
		} else {
			action = "connect"
		}
	}
	st, err := auth.Load()
	if err != nil {
		return nil, err
	}
	if st.Credentials == nil {
		st.Credentials = map[string]auth.Credential{}
	}
	switch action {
	case "disconnect", "remove", "delete":
		delete(st.Credentials, name)
		if err := auth.Save(st); err != nil {
			return nil, err
		}
		return &ProviderConnectResponse{OK: true}, nil
	case "oauth_login":
		argv, cmd, err := oauthLoginArgv(name)
		if err != nil {
			return nil, err
		}
		return &ProviderConnectResponse{OK: true, LoginArgv: argv, LoginCmd: cmd}, nil
	case "connect", "update":
		if req.OAuth {
			argv, cmd, err := oauthLoginArgv(name)
			if err != nil {
				return nil, err
			}
			return &ProviderConnectResponse{OK: true, LoginArgv: argv, LoginCmd: cmd}, nil
		}
		if strings.TrimSpace(req.APIKey) == "" {
			return nil, fmt.Errorf("api_key required")
		}
		st.Credentials[name] = auth.Credential{
			Provider:  name,
			APIKey:    req.APIKey,
			BaseURL:   req.BaseURL,
			Method:    "api_key",
			UpdatedAt: time.Now().UTC(),
		}
		if err := auth.Save(st); err != nil {
			return nil, err
		}
		return &ProviderConnectResponse{OK: true}, nil
	default:
		return nil, fmt.Errorf("action must be connect|disconnect|oauth_login")
	}
}

// oauthLoginArgv returns argv to run first-party OAuth via `harnix auth login`
// in an interactive terminal (Desktop opens it; credentials stay in the auth store).
func oauthLoginArgv(provider string) (argv []string, loginCmd string, err error) {
	prov := strings.ToLower(strings.TrimSpace(provider))
	switch prov {
	case "openrouter", "google":
		// supported browser PKCE providers
	default:
		return nil, "", fmt.Errorf("oauth login is not available for %s — paste an API key instead", prov)
	}
	bin, err := os.Executable()
	if err != nil || bin == "" {
		if p, lookErr := exec.LookPath("harnix"); lookErr == nil {
			bin = p
		} else {
			return nil, "", fmt.Errorf("could not locate harnix binary for OAuth login")
		}
	}
	if eval, e := filepath.EvalSymlinks(bin); e == nil {
		bin = eval
	}
	loginCmd = fmt.Sprintf("harnix auth login %s", prov)
	return []string{bin, "auth", "login", prov}, loginCmd, nil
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
