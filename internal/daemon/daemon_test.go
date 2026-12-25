package daemon_test

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/Cole-Z/harnix/internal/daemon"
)

func testDaemon(t *testing.T) (*daemon.Daemon, string, string, func()) {
	t.Helper()
	home := t.TempDir()
	daemon.SetHomeOverride(home)
	t.Cleanup(func() { daemon.SetHomeOverride("") })

	d, err := daemon.New(daemon.Options{Token: "test-token-please-ignore", Version: "test"})
	if err != nil {
		t.Fatal(err)
	}
	addr, cleanup, err := d.StartTest()
	if err != nil {
		t.Fatal(err)
	}
	return d, addr, "test-token-please-ignore", cleanup
}

func authReq(t *testing.T, method, url, token string, body any) *http.Request {
	t.Helper()
	var r io.Reader
	if body != nil {
		b, err := json.Marshal(body)
		if err != nil {
			t.Fatal(err)
		}
		r = bytes.NewReader(b)
	}
	req, err := http.NewRequest(method, url, r)
	if err != nil {
		t.Fatal(err)
	}
	req.Header.Set("Authorization", "Bearer "+token)
	req.Host = "127.0.0.1"
	if body != nil {
		req.Header.Set("Content-Type", "application/json")
	}
	return req
}

func createSpace(t *testing.T, client *http.Client, base, token, dir string) daemon.Space {
	t.Helper()
	req := authReq(t, http.MethodPost, base+"/v1/spaces", token, daemon.CreateSpaceRequest{
		Name: "demo", Path: dir, DefaultProvider: "mock", DefaultModel: "mock-demo",
	})
	resp, err := client.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	defer resp.Body.Close()
	if resp.StatusCode != 201 {
		b, _ := io.ReadAll(resp.Body)
		t.Fatalf("create space: %d %s", resp.StatusCode, b)
	}
	var sp daemon.Space
	if err := json.NewDecoder(resp.Body).Decode(&sp); err != nil {
		t.Fatal(err)
	}
	return sp
}

func TestSpacesCRUD(t *testing.T) {
	_, addr, token, cleanup := testDaemon(t)
	defer cleanup()
	base := "http://" + addr
	client := &http.Client{Timeout: 5 * time.Second}
	dir := t.TempDir()

	sp := createSpace(t, client, base, token, dir)

	req := authReq(t, http.MethodGet, base+"/v1/spaces", token, nil)
	resp, err := client.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	defer resp.Body.Close()
	var spaces []daemon.Space
	if err := json.NewDecoder(resp.Body).Decode(&spaces); err != nil {
		t.Fatal(err)
	}
	if len(spaces) != 1 || spaces[0].ID != sp.ID {
		t.Fatalf("expected 1 space, got %+v", spaces)
	}

	req = authReq(t, http.MethodDelete, base+"/v1/spaces/"+sp.ID, token, nil)
	resp, err = client.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	defer resp.Body.Close()
	if resp.StatusCode != 200 {
		t.Fatalf("delete: %d", resp.StatusCode)
	}
}

func TestBearerAndOriginRejection(t *testing.T) {
	_, addr, token, cleanup := testDaemon(t)
	defer cleanup()
	base := "http://" + addr
	client := &http.Client{Timeout: 5 * time.Second}

	// missing token
	req, _ := http.NewRequest(http.MethodGet, base+"/v1/health", nil)
	req.Host = "127.0.0.1"
	resp, err := client.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	resp.Body.Close()
	if resp.StatusCode != http.StatusUnauthorized {
		t.Fatalf("want 401, got %d", resp.StatusCode)
	}

	// bad origin
	req = authReq(t, http.MethodGet, base+"/v1/health", token, nil)
	req.Header.Set("Origin", "https://evil.example")
	resp, err = client.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	resp.Body.Close()
	if resp.StatusCode != http.StatusForbidden {
		t.Fatalf("want 403 for bad origin, got %d", resp.StatusCode)
	}

	// ok
	req = authReq(t, http.MethodGet, base+"/v1/health", token, nil)
	resp, err = client.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	defer resp.Body.Close()
	if resp.StatusCode != 200 {
		t.Fatalf("want 200, got %d", resp.StatusCode)
	}
}

func TestMockRunSSEAndStats(t *testing.T) {
	_, addr, token, cleanup := testDaemon(t)
	defer cleanup()
	base := "http://" + addr
	client := &http.Client{Timeout: 30 * time.Second}
	dir := t.TempDir()
	_ = os.WriteFile(filepath.Join(dir, "README.md"), []byte("# harnix\n"), 0o644)
	sp := createSpace(t, client, base, token, dir)

	req := authReq(t, http.MethodPost, base+"/v1/runs", token, daemon.CreateRunRequest{
		SpaceID: sp.ID, Provider: "mock", Model: "mock-demo", Prompt: "Summarize this repository",
	})
	resp, err := client.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	defer resp.Body.Close()
	if resp.StatusCode != 201 {
		b, _ := io.ReadAll(resp.Body)
		t.Fatalf("create run: %d %s", resp.StatusCode, b)
	}
	var run daemon.RunSummary
	if err := json.NewDecoder(resp.Body).Decode(&run); err != nil {
		t.Fatal(err)
	}

	// SSE subscribe
	ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
	defer cancel()
	sseReq, _ := http.NewRequestWithContext(ctx, http.MethodGet, base+"/v1/runs/"+run.ID+"/events", nil)
	sseReq.Header.Set("Authorization", "Bearer "+token)
	sseReq.Host = "127.0.0.1"
	sseResp, err := client.Do(sseReq)
	if err != nil {
		t.Fatal(err)
	}
	defer sseResp.Body.Close()
	if sseResp.StatusCode != 200 {
		t.Fatalf("sse: %d", sseResp.StatusCode)
	}

	sawEnd := false
	sc := bufio.NewScanner(sseResp.Body)
	sc.Buffer(make([]byte, 0, 64*1024), 1024*1024)
	for sc.Scan() {
		line := sc.Text()
		if strings.HasPrefix(line, "event: run_end") {
			sawEnd = true
			break
		}
		if strings.HasPrefix(line, "event: status") && strings.Contains(line, "done") {
			sawEnd = true
			break
		}
		// also detect via data lines
		if strings.HasPrefix(line, "data: ") && strings.Contains(line, `"type":"run_end"`) {
			sawEnd = true
			break
		}
	}
	if !sawEnd {
		// poll list runs as fallback
		deadline := time.Now().Add(10 * time.Second)
		for time.Now().Before(deadline) {
			req = authReq(t, http.MethodGet, base+"/v1/runs", token, nil)
			resp, err = client.Do(req)
			if err != nil {
				t.Fatal(err)
			}
			var runs []daemon.RunSummary
			_ = json.NewDecoder(resp.Body).Decode(&runs)
			resp.Body.Close()
			for _, r := range runs {
				if r.ID == run.ID && (r.Status == daemon.StatusDone || r.Status == daemon.StatusError) {
					sawEnd = true
					break
				}
			}
			if sawEnd {
				break
			}
			time.Sleep(50 * time.Millisecond)
		}
	}
	if !sawEnd {
		t.Fatal("did not observe run completion via SSE or list")
	}

	req = authReq(t, http.MethodGet, base+"/v1/stats", token, nil)
	resp, err = client.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	defer resp.Body.Close()
	if resp.StatusCode != 200 {
		t.Fatalf("stats: %d", resp.StatusCode)
	}
}

func TestApprovalBlockedResume(t *testing.T) {
	_, addr, token, cleanup := testDaemon(t)
	defer cleanup()
	base := "http://" + addr
	client := &http.Client{Timeout: 30 * time.Second}
	dir := t.TempDir()
	_ = os.WriteFile(filepath.Join(dir, "README.md"), []byte("# harnix\n"), 0o644)
	sp := createSpace(t, client, base, token, dir)

	// Put search on ask so mock's first tool blocks.
	req := authReq(t, http.MethodPut, base+"/v1/policy", token, daemon.PolicyView{
		Allow: []string{"read"},
		Ask:   []string{"search", "shell", "patch"},
		Deny:  []string{},
	})
	resp, err := client.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	resp.Body.Close()
	if resp.StatusCode != 200 {
		t.Fatalf("policy: %d", resp.StatusCode)
	}

	req = authReq(t, http.MethodPost, base+"/v1/runs", token, daemon.CreateRunRequest{
		SpaceID: sp.ID, Provider: "mock", Model: "mock-demo", Prompt: "go",
	})
	resp, err = client.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	var run daemon.RunSummary
	_ = json.NewDecoder(resp.Body).Decode(&run)
	resp.Body.Close()

	var approvalID string
	deadline := time.Now().Add(10 * time.Second)
	for time.Now().Before(deadline) && approvalID == "" {
		req = authReq(t, http.MethodGet, base+"/v1/runs", token, nil)
		resp, err = client.Do(req)
		if err != nil {
			t.Fatal(err)
		}
		var runs []daemon.RunSummary
		_ = json.NewDecoder(resp.Body).Decode(&runs)
		resp.Body.Close()
		for _, r := range runs {
			if r.ID == run.ID && r.Status == daemon.StatusBlocked {
				// fetch approval id from event history via SSE short read
				ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
				sseReq, _ := http.NewRequestWithContext(ctx, http.MethodGet, base+"/v1/runs/"+run.ID+"/events", nil)
				sseReq.Header.Set("Authorization", "Bearer "+token)
				sseReq.Host = "127.0.0.1"
				sseResp, err := http.DefaultClient.Do(sseReq)
				if err != nil {
					cancel()
					continue
				}
				sc := bufio.NewScanner(sseResp.Body)
				for sc.Scan() {
					line := sc.Text()
					if strings.HasPrefix(line, "data: ") && strings.Contains(line, "approval_requested") {
						var ev daemon.StreamEvent
						if err := json.Unmarshal([]byte(strings.TrimPrefix(line, "data: ")), &ev); err == nil {
							if id, ok := ev.Payload["approval_id"].(string); ok {
								approvalID = id
								break
							}
						}
					}
					if strings.Contains(line, "approval_id") {
						// crude extract
						const key = `"approval_id":"`
						if i := strings.Index(line, key); i >= 0 {
							rest := line[i+len(key):]
							if j := strings.Index(rest, `"`); j >= 0 {
								approvalID = rest[:j]
								break
							}
						}
					}
				}
				sseResp.Body.Close()
				cancel()
			}
		}
		if approvalID == "" {
			time.Sleep(30 * time.Millisecond)
		}
	}
	if approvalID == "" {
		t.Fatal("expected blocked approval")
	}

	req = authReq(t, http.MethodPost, base+"/v1/approvals/"+approvalID, token, daemon.ApprovalRequest{Decision: daemon.DecisionAllow})
	resp, err = client.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	resp.Body.Close()
	if resp.StatusCode != 200 {
		t.Fatalf("approve: %d", resp.StatusCode)
	}

	// Wait for done (may block again on later ask tools — allow those too)
	deadline = time.Now().Add(20 * time.Second)
	for time.Now().Before(deadline) {
		req = authReq(t, http.MethodGet, base+"/v1/runs", token, nil)
		resp, err = client.Do(req)
		if err != nil {
			t.Fatal(err)
		}
		var runs []daemon.RunSummary
		_ = json.NewDecoder(resp.Body).Decode(&runs)
		resp.Body.Close()
		for _, r := range runs {
			if r.ID != run.ID {
				continue
			}
			switch r.Status {
			case daemon.StatusDone, daemon.StatusError, daemon.StatusCanceled:
				return
			case daemon.StatusBlocked:
				// auto-allow subsequent approvals for this test
				ctx, cancel := context.WithTimeout(context.Background(), 1*time.Second)
				sseReq, _ := http.NewRequestWithContext(ctx, http.MethodGet, base+"/v1/runs/"+run.ID+"/events", nil)
				sseReq.Header.Set("Authorization", "Bearer "+token)
				sseReq.Host = "127.0.0.1"
				sseResp, err := http.DefaultClient.Do(sseReq)
				if err == nil {
					sc := bufio.NewScanner(sseResp.Body)
					var latest string
					for sc.Scan() {
						line := sc.Text()
						const key = `"approval_id":"`
						if i := strings.Index(line, key); i >= 0 {
							rest := line[i+len(key):]
							if j := strings.Index(rest, `"`); j >= 0 {
								latest = rest[:j]
							}
						}
					}
					sseResp.Body.Close()
					if latest != "" {
						req = authReq(t, http.MethodPost, base+"/v1/approvals/"+latest, token, daemon.ApprovalRequest{Decision: daemon.DecisionAllowSession})
						resp, _ = client.Do(req)
						if resp != nil {
							resp.Body.Close()
						}
					}
				}
				cancel()
			}
		}
		time.Sleep(40 * time.Millisecond)
	}
	t.Fatal("run did not finish after approvals")
}

func TestConnectionsAndPolicy(t *testing.T) {
	_, addr, token, cleanup := testDaemon(t)
	defer cleanup()
	base := "http://" + addr
	client := &http.Client{Timeout: 5 * time.Second}

	req := authReq(t, http.MethodGet, base+"/v1/connections", token, nil)
	resp, err := client.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	defer resp.Body.Close()
	if resp.StatusCode != 200 {
		t.Fatalf("connections: %d", resp.StatusCode)
	}
	var conn daemon.ConnectionsResponse
	if err := json.NewDecoder(resp.Body).Decode(&conn); err != nil {
		t.Fatal(err)
	}
	if len(conn.Providers) < 3 {
		t.Fatalf("expected provider cards, got %+v", conn.Providers)
	}

	req = authReq(t, http.MethodPost, base+"/v1/connections/mcp", token, daemon.MCPConnectRequest{
		Action: "add", Name: "demo", Transport: "stdio", Command: []string{"echo"},
	})
	resp, err = client.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	resp.Body.Close()
	if resp.StatusCode != 200 {
		t.Fatalf("mcp add: %d", resp.StatusCode)
	}

	enabled := false
	req = authReq(t, http.MethodPost, base+"/v1/connections/mcp", token, daemon.MCPConnectRequest{
		Action: "toggle", Name: "demo", Enabled: &enabled,
	})
	resp, err = client.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	resp.Body.Close()

	req = authReq(t, http.MethodGet, base+"/v1/policy", token, nil)
	resp, err = client.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	defer resp.Body.Close()
	var pol daemon.PolicyView
	if err := json.NewDecoder(resp.Body).Decode(&pol); err != nil {
		t.Fatal(err)
	}
	if len(pol.Allow) == 0 && len(pol.Ask) == 0 {
		t.Fatal("expected default policy")
	}
}

func TestDiscoveryFilePerms(t *testing.T) {
	_, _, _, cleanup := testDaemon(t)
	defer cleanup()
	df, err := daemon.ReadDiscovery()
	if err != nil {
		t.Fatal(err)
	}
	if df.Token == "" || df.Addr == "" {
		t.Fatalf("incomplete discovery: %+v", df)
	}
	p := filepath.Join(func() string {
		h, _ := daemon.HomeDir()
		return h
	}(), "daemon.json")
	st, err := os.Stat(p)
	if err != nil {
		t.Fatal(err)
	}
	if st.Mode().Perm()&0o077 != 0 {
		t.Fatalf("daemon.json perms too open: %v", st.Mode())
	}
}

func TestCompareModeCreatesPair(t *testing.T) {
	_, addr, token, cleanup := testDaemon(t)
	defer cleanup()
	base := "http://" + addr
	client := &http.Client{Timeout: 30 * time.Second}
	dir := t.TempDir()
	_ = os.WriteFile(filepath.Join(dir, "README.md"), []byte("hi"), 0o644)
	sp := createSpace(t, client, base, token, dir)

	req := authReq(t, http.MethodPost, base+"/v1/runs", token, daemon.CreateRunRequest{
		SpaceID: sp.ID, Provider: "mock", Model: "mock-demo",
		Prompt: "compare me", CompareWith: "mock/mock-demo",
	})
	resp, err := client.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	defer resp.Body.Close()
	var run daemon.RunSummary
	_ = json.NewDecoder(resp.Body).Decode(&run)
	if run.CompareWith == "" {
		t.Fatal("expected compare_with sibling id")
	}

	deadline := time.Now().Add(15 * time.Second)
	for time.Now().Before(deadline) {
		req = authReq(t, http.MethodGet, base+"/v1/runs", token, nil)
		resp, err = client.Do(req)
		if err != nil {
			t.Fatal(err)
		}
		var runs []daemon.RunSummary
		_ = json.NewDecoder(resp.Body).Decode(&runs)
		resp.Body.Close()
		if len(runs) < 2 {
			time.Sleep(30 * time.Millisecond)
			continue
		}
		done := 0
		for _, r := range runs {
			switch r.Status {
			case daemon.StatusDone, daemon.StatusError, daemon.StatusCanceled:
				done++
			}
		}
		if done >= 2 {
			return
		}
		time.Sleep(30 * time.Millisecond)
	}
	t.Fatal("expected two compare runs to finish")
}

func TestVoiceTranscribeMock(t *testing.T) {
	_, addr, token, cleanup := testDaemon(t)
	defer cleanup()
	base := "http://" + addr

	var buf bytes.Buffer
	buf.WriteString("--bound\r\n")
	buf.WriteString("Content-Disposition: form-data; name=\"audio\"; filename=\"a.webm\"\r\n")
	buf.WriteString("Content-Type: audio/webm\r\n\r\n")
	buf.WriteString("fake-audio")
	buf.WriteString("\r\n--bound--\r\n")

	req, err := http.NewRequest(http.MethodPost, base+"/v1/voice/transcribe", &buf)
	if err != nil {
		t.Fatal(err)
	}
	req.Header.Set("Authorization", "Bearer "+token)
	req.Header.Set("Content-Type", "multipart/form-data; boundary=bound")
	req.Host = "127.0.0.1"
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	defer resp.Body.Close()
	if resp.StatusCode != 200 {
		b, _ := io.ReadAll(resp.Body)
		t.Fatalf("transcribe: %d %s", resp.StatusCode, b)
	}
	var out map[string]any
	if err := json.NewDecoder(resp.Body).Decode(&out); err != nil {
		t.Fatal(err)
	}
	if fmt.Sprint(out["text"]) == "" {
		t.Fatal("expected transcript text")
	}
}
