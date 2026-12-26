package daemon

import (
	"bufio"
	"context"
	"fmt"
	"io"
	"os/exec"
	"strings"
	"time"

	"github.com/Cole-Z/harnix/internal/harness"
	"github.com/Cole-Z/harnix/internal/subcli"
)

// executeSubscriptionCLI runs a first-party subscription CLI as the agent backend.
// Credentials are never read by Harnix — the official CLI uses its own OAuth store.
func (d *Daemon) executeSubscriptionCLI(ctx context.Context, mr *managedRun, sp *Space, provName, prompt string, continueSession bool, extraContext string) {
	defer d.runsWG.Done()
	mr.mu.Lock()
	runID := mr.summary.ID
	mr.mu.Unlock()
	start := time.Now()

	trust := spaceTrust(sp)
	argv, err := subcli.BuildRunArgv(subcli.RunOpts{
		ID:           provName,
		WorkDir:      sp.Path,
		Prompt:       prompt,
		Trust:        toSubcliTrust(trust),
		Continue:     continueSession,
		ExtraContext: extraContext,
	})
	if err != nil {
		d.setRunStatus(runID, StatusError, func(s *RunSummary) {
			s.Error = err.Error()
			s.LatencyMs = time.Since(start).Milliseconds()
		})
		d.hub.publish(runID, "error", map[string]any{"error": err.Error()})
		return
	}

	cmd := exec.CommandContext(ctx, argv[0], argv[1:]...)
	cmd.Dir = sp.Path
	stdout, err := cmd.StdoutPipe()
	if err != nil {
		d.failRun(runID, start, err)
		return
	}
	stderr, err := cmd.StderrPipe()
	if err != nil {
		d.failRun(runID, start, err)
		return
	}
	if err := cmd.Start(); err != nil {
		d.failRun(runID, start, err)
		return
	}

	errCh := make(chan string, 1)
	go func() {
		b, _ := io.ReadAll(io.LimitReader(stderr, 1<<20))
		errCh <- string(b)
	}()

	var out strings.Builder
	scanner := bufio.NewScanner(stdout)
	scanner.Buffer(make([]byte, 0, 64*1024), 2<<20)
	seq := int64(0)
	for scanner.Scan() {
		line := scanner.Text()
		out.WriteString(line)
		out.WriteByte('\n')
		seq++
		d.hub.publish(runID, string(harness.EventModelDelta), map[string]any{
			"text": line + "\n", "step": 1, "seq": seq,
		})
	}
	errBuf := <-errCh
	waitErr := cmd.Wait()
	lat := time.Since(start).Milliseconds()

	status := StatusDone
	errMsg := ""
	if ctx.Err() != nil {
		status = StatusCanceled
	} else if waitErr != nil {
		status = StatusError
		errMsg = waitErr.Error()
		if errBuf != "" && out.Len() == 0 {
			errMsg = trimErr(errBuf)
			d.hub.publish(runID, string(harness.EventModelDelta), map[string]any{
				"text": errBuf, "step": 1,
			})
		}
	}

	d.setRunStatus(runID, status, func(s *RunSummary) {
		s.LatencyMs = lat
		s.Error = errMsg
	})
	d.hub.publish(runID, "run_end", map[string]any{
		"status": status, "latency_ms": lat,
	})
}

func (d *Daemon) failRun(runID string, start time.Time, err error) {
	d.setRunStatus(runID, StatusError, func(s *RunSummary) {
		s.Error = err.Error()
		s.LatencyMs = time.Since(start).Milliseconds()
	})
	d.hub.publish(runID, "error", map[string]any{"error": err.Error()})
}

func trimErr(s string) string {
	s = strings.TrimSpace(s)
	if len(s) > 500 {
		return s[:500]
	}
	return s
}

func subscriptionConnection(st subcli.Status) ProviderConnection {
	// Only mark connected when we have a positive auth probe (e.g. codex login status).
	// Otherwise leave connected=false so the UI prompts Sign In while still showing Installed.
	connected := false
	if st.AuthOK != nil {
		connected = st.Installed && *st.AuthOK
	}
	return ProviderConnection{
		ID:          st.ID,
		Name:        st.Name,
		Kind:        "subscription",
		Auth:        "subscription",
		Connected:   connected,
		Enabled:     true,
		Detail:      st.Detail,
		InstallCmd:  st.InstallCmd,
		LoginCmd:    st.LoginCmd,
		BinaryPath:  st.Path,
		Version:     st.Version,
		Recommended: st.Recommended,
	}
}

func (d *Daemon) handleSubscriptionAction(req SubscriptionCLIRequest) (*SubscriptionCLIResponse, error) {
	id := strings.TrimSpace(req.ID)
	if id == "" {
		return nil, fmt.Errorf("id required")
	}
	if !subcli.IsSubscription(id) {
		return nil, fmt.Errorf("unknown subscription CLI %q", id)
	}
	action := strings.ToLower(strings.TrimSpace(req.Action))
	if action == "" {
		action = "recheck"
	}
	ctx := context.Background()
	st := subcli.Probe(ctx, id)
	resp := &SubscriptionCLIResponse{Status: subscriptionConnection(st)}
	switch action {
	case "recheck", "status":
		return resp, nil
	case "login", "login_argv":
		if !st.Installed {
			return resp, fmt.Errorf("CLI not installed — run: %s", st.InstallCmd)
		}
		argv, err := subcli.LoginArgv(id)
		if err != nil {
			return resp, err
		}
		resp.LoginArgv = argv
		return resp, nil
	default:
		return nil, fmt.Errorf("action must be recheck|login_argv")
	}
}
