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
	"runtime"
	"strings"
	"testing"
	"time"

	"github.com/Cole-Z/harnix/internal/daemon"
)

// sameFSPath compares paths after Abs + EvalSymlinks (macOS /var vs /private/var,
// Windows short vs long temp paths).
func sameFSPath(a, b string) bool {
	na, errA := filepath.Abs(a)
	nb, errB := filepath.Abs(b)
	if errA != nil || errB != nil {
		return filepath.Clean(a) == filepath.Clean(b)
	}
	if ea, err := filepath.EvalSymlinks(na); err == nil {
		na = ea
	}
	if eb, err := filepath.EvalSymlinks(nb); err == nil {
		nb = eb
	}
	if runtime.GOOS == "windows" {
		return strings.EqualFold(na, nb)
	}
	return na == nb
}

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
		Trust: daemon.TrustTrusted,
	})
	resp, err := client.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = resp.Body.Close() }()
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
	defer func() { _ = resp.Body.Close() }()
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
	defer func() { _ = resp.Body.Close() }()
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
	_ = resp.Body.Close()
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
	_ = resp.Body.Close()
	if resp.StatusCode != http.StatusForbidden {
		t.Fatalf("want 403 for bad origin, got %d", resp.StatusCode)
	}

	// ok
	req = authReq(t, http.MethodGet, base+"/v1/health", token, nil)
	resp, err = client.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = resp.Body.Close() }()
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
	defer func() { _ = resp.Body.Close() }()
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
	defer func() { _ = sseResp.Body.Close() }()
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
			_ = resp.Body.Close()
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
	defer func() { _ = resp.Body.Close() }()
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
	_ = resp.Body.Close()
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
	_ = resp.Body.Close()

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
		_ = resp.Body.Close()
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
				_ = sseResp.Body.Close()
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
	_ = resp.Body.Close()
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
		_ = resp.Body.Close()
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
					_ = sseResp.Body.Close()
					if latest != "" {
						req = authReq(t, http.MethodPost, base+"/v1/approvals/"+latest, token, daemon.ApprovalRequest{Decision: daemon.DecisionAllowSession})
						resp, _ = client.Do(req)
						if resp != nil {
							_ = resp.Body.Close()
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
	defer func() { _ = resp.Body.Close() }()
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
	_ = resp.Body.Close()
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
	_ = resp.Body.Close()

	req = authReq(t, http.MethodGet, base+"/v1/policy", token, nil)
	resp, err = client.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = resp.Body.Close() }()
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
	if runtime.GOOS != "windows" && st.Mode().Perm()&0o077 != 0 {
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
	defer func() { _ = resp.Body.Close() }()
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
		_ = resp.Body.Close()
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

	req, err := http.NewRequest(http.MethodPost, base+"/v1/voice/transcribe?provider=mock", &buf)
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
	defer func() { _ = resp.Body.Close() }()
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

func TestCancelWhileBlocked(t *testing.T) {
	_, addr, token, cleanup := testDaemon(t)
	defer cleanup()
	base := "http://" + addr
	client := &http.Client{Timeout: 30 * time.Second}
	dir := t.TempDir()
	_ = os.WriteFile(filepath.Join(dir, "README.md"), []byte("# x\n"), 0o644)
	sp := createSpace(t, client, base, token, dir)

	req := authReq(t, http.MethodPut, base+"/v1/policy", token, daemon.PolicyView{
		Allow: []string{"read"},
		Ask:   []string{"search", "shell", "patch"},
		Deny:  []string{},
	})
	resp, err := client.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	_ = resp.Body.Close()

	req = authReq(t, http.MethodPost, base+"/v1/runs", token, daemon.CreateRunRequest{
		SpaceID: sp.ID, Provider: "mock", Model: "mock-demo", Prompt: "go",
	})
	resp, err = client.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	var run daemon.RunSummary
	_ = json.NewDecoder(resp.Body).Decode(&run)
	_ = resp.Body.Close()

	deadline := time.Now().Add(10 * time.Second)
	blocked := false
	for time.Now().Before(deadline) {
		req = authReq(t, http.MethodGet, base+"/v1/runs", token, nil)
		resp, err = client.Do(req)
		if err != nil {
			t.Fatal(err)
		}
		var runs []daemon.RunSummary
		_ = json.NewDecoder(resp.Body).Decode(&runs)
		_ = resp.Body.Close()
		for _, r := range runs {
			if r.ID == run.ID && r.Status == daemon.StatusBlocked {
				blocked = true
				break
			}
		}
		if blocked {
			break
		}
		time.Sleep(20 * time.Millisecond)
	}
	if !blocked {
		t.Fatal("expected blocked run before cancel")
	}

	req = authReq(t, http.MethodPost, base+"/v1/runs/"+run.ID+"/cancel", token, map[string]any{})
	resp, err = client.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	if resp.StatusCode != 200 {
		b, _ := io.ReadAll(resp.Body)
		_ = resp.Body.Close()
		t.Fatalf("cancel: %d %s", resp.StatusCode, b)
	}
	_ = resp.Body.Close()

	deadline = time.Now().Add(5 * time.Second)
	for time.Now().Before(deadline) {
		req = authReq(t, http.MethodGet, base+"/v1/runs", token, nil)
		resp, err = client.Do(req)
		if err != nil {
			t.Fatal(err)
		}
		var runs []daemon.RunSummary
		_ = json.NewDecoder(resp.Body).Decode(&runs)
		_ = resp.Body.Close()
		for _, r := range runs {
			if r.ID == run.ID && r.Status == daemon.StatusCanceled {
				time.Sleep(100 * time.Millisecond) // let harness release files
				return
			}
		}
		time.Sleep(20 * time.Millisecond)
	}
	t.Fatal("expected canceled status")
}

func TestSSEUnknownRun(t *testing.T) {
	_, addr, token, cleanup := testDaemon(t)
	defer cleanup()
	base := "http://" + addr
	req := authReq(t, http.MethodGet, base+"/v1/runs/00000000-0000-4000-8000-000000000099/events", token, nil)
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = resp.Body.Close() }()
	if resp.StatusCode != 404 {
		t.Fatalf("expected 404 for unknown run, got %d", resp.StatusCode)
	}
}

func TestVoiceUploadTooLarge(t *testing.T) {
	_, addr, token, cleanup := testDaemon(t)
	defer cleanup()
	base := "http://" + addr
	// Use MaxBytesReader path with oversized Content-Length via raw body
	body := bytes.NewReader(bytes.Repeat([]byte("x"), 33<<20))
	req, err := http.NewRequest(http.MethodPost, base+"/v1/voice/transcribe?provider=mock", body)
	if err != nil {
		t.Fatal(err)
	}
	req.Header.Set("Authorization", "Bearer "+token)
	req.Header.Set("Content-Type", "audio/webm")
	req.Host = "127.0.0.1"
	req.ContentLength = 33 << 20
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = resp.Body.Close() }()
	if resp.StatusCode != 400 && resp.StatusCode != 413 {
		b, _ := io.ReadAll(resp.Body)
		t.Fatalf("expected 413/400 for oversized upload, got %d %s", resp.StatusCode, b)
	}
}

func TestConcurrentSpacesSave(t *testing.T) {
	home := t.TempDir()
	daemon.SetHomeOverride(home)
	t.Cleanup(func() { daemon.SetHomeOverride("") })

	d, err := daemon.New(daemon.Options{Token: "tok", Version: "test"})
	if err != nil {
		t.Fatal(err)
	}
	addr, cleanup, err := d.StartTest()
	if err != nil {
		t.Fatal(err)
	}
	defer cleanup()
	base := "http://" + addr
	client := &http.Client{Timeout: 10 * time.Second}
	token := "tok"

	dirs := make([]string, 8)
	for i := range dirs {
		dirs[i] = t.TempDir()
	}
	errCh := make(chan error, len(dirs))
	for i, dir := range dirs {
		go func(i int, dir string) {
			req := authReq(t, http.MethodPost, base+"/v1/spaces", token, daemon.CreateSpaceRequest{
				Name: fmt.Sprintf("s%d", i), Path: dir, DefaultProvider: "mock", DefaultModel: "mock-demo",
			})
			resp, err := client.Do(req)
			if err != nil {
				errCh <- err
				return
			}
			_ = resp.Body.Close()
			if resp.StatusCode != 201 {
				errCh <- fmt.Errorf("status %d", resp.StatusCode)
				return
			}
			errCh <- nil
		}(i, dir)
	}
	for range dirs {
		if err := <-errCh; err != nil {
			t.Fatal(err)
		}
	}
	req := authReq(t, http.MethodGet, base+"/v1/spaces", token, nil)
	resp, err := client.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = resp.Body.Close() }()
	var spaces []daemon.Space
	if err := json.NewDecoder(resp.Body).Decode(&spaces); err != nil {
		t.Fatal(err)
	}
	if len(spaces) != len(dirs) {
		t.Fatalf("expected %d spaces, got %d", len(dirs), len(spaces))
	}
}

func TestTraceReplayUsesDaemonRunID(t *testing.T) {
	_, addr, token, cleanup := testDaemon(t)
	defer cleanup()
	base := "http://" + addr
	client := &http.Client{Timeout: 30 * time.Second}
	dir := t.TempDir()
	_ = os.WriteFile(filepath.Join(dir, "README.md"), []byte("hi"), 0o644)
	sp := createSpace(t, client, base, token, dir)

	req := authReq(t, http.MethodPost, base+"/v1/runs", token, daemon.CreateRunRequest{
		SpaceID: sp.ID, Provider: "mock", Model: "mock-demo", Prompt: "trace me",
	})
	resp, err := client.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	var run daemon.RunSummary
	_ = json.NewDecoder(resp.Body).Decode(&run)
	_ = resp.Body.Close()

	deadline := time.Now().Add(15 * time.Second)
	for time.Now().Before(deadline) {
		req = authReq(t, http.MethodGet, base+"/v1/runs", token, nil)
		resp, err = client.Do(req)
		if err != nil {
			t.Fatal(err)
		}
		var runs []daemon.RunSummary
		_ = json.NewDecoder(resp.Body).Decode(&runs)
		_ = resp.Body.Close()
		for _, r := range runs {
			if r.ID == run.ID && (r.Status == daemon.StatusDone || r.Status == daemon.StatusError) {
				goto done
			}
		}
		time.Sleep(30 * time.Millisecond)
	}
	t.Fatal("run did not finish")
done:
	req = authReq(t, http.MethodGet, base+"/v1/runs/"+run.ID+"/replay", token, nil)
	resp, err = client.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = resp.Body.Close() }()
	if resp.StatusCode != 200 {
		b, _ := io.ReadAll(resp.Body)
		t.Fatalf("replay: %d %s", resp.StatusCode, b)
	}
	var out map[string]any
	if err := json.NewDecoder(resp.Body).Decode(&out); err != nil {
		t.Fatal(err)
	}
	if fmt.Sprint(out["run_id"]) != run.ID {
		t.Fatalf("replay run_id mismatch: %v vs %s", out["run_id"], run.ID)
	}
}

func TestDoubleApprovalRejected(t *testing.T) {
	_, addr, token, cleanup := testDaemon(t)
	defer cleanup()
	base := "http://" + addr
	client := &http.Client{Timeout: 30 * time.Second}
	dir := t.TempDir()
	_ = os.WriteFile(filepath.Join(dir, "README.md"), []byte("# x\n"), 0o644)
	sp := createSpace(t, client, base, token, dir)

	req := authReq(t, http.MethodPut, base+"/v1/policy", token, daemon.PolicyView{
		Allow: []string{"read"}, Ask: []string{"search", "shell", "patch"}, Deny: []string{},
	})
	resp, err := client.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	_ = resp.Body.Close()

	req = authReq(t, http.MethodPost, base+"/v1/runs", token, daemon.CreateRunRequest{
		SpaceID: sp.ID, Provider: "mock", Model: "mock-demo", Prompt: "go",
	})
	resp, err = client.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	var run daemon.RunSummary
	_ = json.NewDecoder(resp.Body).Decode(&run)
	_ = resp.Body.Close()

	var approvalID string
	deadline := time.Now().Add(10 * time.Second)
	for time.Now().Before(deadline) && approvalID == "" {
		ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
		sseReq, _ := http.NewRequestWithContext(ctx, http.MethodGet, base+"/v1/runs/"+run.ID+"/events", nil)
		sseReq.Header.Set("Authorization", "Bearer "+token)
		sseReq.Host = "127.0.0.1"
		sseResp, err := http.DefaultClient.Do(sseReq)
		if err != nil {
			cancel()
			time.Sleep(20 * time.Millisecond)
			continue
		}
		sc := bufio.NewScanner(sseResp.Body)
		for sc.Scan() {
			line := sc.Text()
			const key = `"approval_id":"`
			if i := strings.Index(line, key); i >= 0 {
				rest := line[i+len(key):]
				if j := strings.Index(rest, `"`); j >= 0 {
					approvalID = rest[:j]
					break
				}
			}
		}
		_ = sseResp.Body.Close()
		cancel()
		if approvalID == "" {
			time.Sleep(20 * time.Millisecond)
		}
	}
	if approvalID == "" {
		t.Fatal("no approval")
	}
	req = authReq(t, http.MethodPost, base+"/v1/approvals/"+approvalID, token, daemon.ApprovalRequest{Decision: daemon.DecisionAllow})
	resp, err = client.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	_ = resp.Body.Close()
	req = authReq(t, http.MethodPost, base+"/v1/approvals/"+approvalID, token, daemon.ApprovalRequest{Decision: daemon.DecisionDeny})
	resp, err = client.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = resp.Body.Close() }()
	if resp.StatusCode == 200 {
		t.Fatal("second approval resolve should fail")
	}
	// Stop the run so harness releases temp workspace files before cleanup.
	req = authReq(t, http.MethodPost, base+"/v1/runs/"+run.ID+"/cancel", token, map[string]any{})
	resp2, err := client.Do(req)
	if err == nil {
		_ = resp2.Body.Close()
	}
	time.Sleep(50 * time.Millisecond)
}

func TestMCPEnvRedacted(t *testing.T) {
	_, addr, token, cleanup := testDaemon(t)
	defer cleanup()
	base := "http://" + addr
	client := &http.Client{Timeout: 5 * time.Second}
	en := true
	req := authReq(t, http.MethodPost, base+"/v1/connections/mcp", token, daemon.MCPConnectRequest{
		Action: "add", Name: "secret-mcp", Transport: "stdio",
		Command: []string{"echo"}, Env: map[string]string{"TOKEN": "super-secret"}, Enabled: &en,
	})
	resp, err := client.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	_ = resp.Body.Close()

	req = authReq(t, http.MethodGet, base+"/v1/connections", token, nil)
	resp, err = client.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = resp.Body.Close() }()
	var conn daemon.ConnectionsResponse
	if err := json.NewDecoder(resp.Body).Decode(&conn); err != nil {
		t.Fatal(err)
	}
	found := false
	for _, m := range conn.MCP {
		if m.Name == "secret-mcp" {
			found = true
			if m.Env["TOKEN"] != "" {
				t.Fatalf("env value should be redacted, got %q", m.Env["TOKEN"])
			}
			if _, ok := m.Env["TOKEN"]; !ok {
				t.Fatal("env key name should still be present")
			}
		}
	}
	if !found {
		t.Fatal("mcp server missing")
	}
}

func TestTerminalStatusImmutable(t *testing.T) {
	_, addr, token, cleanup := testDaemon(t)
	defer cleanup()
	base := "http://" + addr
	client := &http.Client{Timeout: 30 * time.Second}
	dir := t.TempDir()
	_ = os.WriteFile(filepath.Join(dir, "README.md"), []byte("hi"), 0o644)
	sp := createSpace(t, client, base, token, dir)
	req := authReq(t, http.MethodPost, base+"/v1/runs", token, daemon.CreateRunRequest{
		SpaceID: sp.ID, Provider: "mock", Model: "mock-demo", Prompt: "done soon",
	})
	resp, err := client.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	var run daemon.RunSummary
	_ = json.NewDecoder(resp.Body).Decode(&run)
	_ = resp.Body.Close()

	deadline := time.Now().Add(15 * time.Second)
	for time.Now().Before(deadline) {
		req = authReq(t, http.MethodGet, base+"/v1/runs", token, nil)
		resp, err = client.Do(req)
		if err != nil {
			t.Fatal(err)
		}
		var runs []daemon.RunSummary
		_ = json.NewDecoder(resp.Body).Decode(&runs)
		_ = resp.Body.Close()
		for _, r := range runs {
			if r.ID == run.ID && (r.Status == daemon.StatusDone || r.Status == daemon.StatusError) {
				// late cancel should not change terminal status
				req = authReq(t, http.MethodPost, base+"/v1/runs/"+run.ID+"/cancel", token, map[string]any{})
				resp, err = client.Do(req)
				if err != nil {
					t.Fatal(err)
				}
				_ = resp.Body.Close()
				req = authReq(t, http.MethodGet, base+"/v1/runs", token, nil)
				resp, err = client.Do(req)
				if err != nil {
					t.Fatal(err)
				}
				_ = json.NewDecoder(resp.Body).Decode(&runs)
				_ = resp.Body.Close()
				for _, r2 := range runs {
					if r2.ID == run.ID && r2.Status == daemon.StatusCanceled {
						t.Fatal("terminal status mutated to canceled")
					}
				}
				return
			}
		}
		time.Sleep(20 * time.Millisecond)
	}
	t.Fatal("run did not finish")
}

func TestProviderDisconnect(t *testing.T) {
	_, addr, token, cleanup := testDaemon(t)
	defer cleanup()
	base := "http://" + addr
	client := &http.Client{Timeout: 5 * time.Second}

	req := authReq(t, http.MethodPost, base+"/v1/connections/provider", token, daemon.ProviderConnectRequest{
		Provider: "openai", APIKey: "sk-test-key", Action: "connect",
	})
	resp, err := client.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	_ = resp.Body.Close()
	if resp.StatusCode != 200 {
		t.Fatalf("connect: %d", resp.StatusCode)
	}

	req = authReq(t, http.MethodPost, base+"/v1/connections/provider", token, daemon.ProviderConnectRequest{
		Provider: "openai", Action: "disconnect",
	})
	resp, err = client.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = resp.Body.Close() }()
	if resp.StatusCode != 200 {
		b, _ := io.ReadAll(resp.Body)
		t.Fatalf("disconnect: %d %s", resp.StatusCode, b)
	}
}

func TestTraceReplayAcrossRestart(t *testing.T) {
	home := t.TempDir()
	daemon.SetHomeOverride(home)
	t.Cleanup(func() { daemon.SetHomeOverride("") })

	dir := t.TempDir()
	_ = os.WriteFile(filepath.Join(dir, "README.md"), []byte("hi"), 0o644)

	d1, err := daemon.New(daemon.Options{Token: "restart-token", Version: "test"})
	if err != nil {
		t.Fatal(err)
	}
	addr, cleanup1, err := d1.StartTest()
	if err != nil {
		t.Fatal(err)
	}
	base := "http://" + addr
	client := &http.Client{Timeout: 30 * time.Second}
	token := "restart-token"
	sp := createSpace(t, client, base, token, dir)

	req := authReq(t, http.MethodPost, base+"/v1/runs", token, daemon.CreateRunRequest{
		SpaceID: sp.ID, Provider: "mock", Model: "mock-demo", Prompt: "persist me",
	})
	resp, err := client.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	var run daemon.RunSummary
	_ = json.NewDecoder(resp.Body).Decode(&run)
	_ = resp.Body.Close()

	deadline := time.Now().Add(15 * time.Second)
	for time.Now().Before(deadline) {
		req = authReq(t, http.MethodGet, base+"/v1/runs", token, nil)
		resp, err = client.Do(req)
		if err != nil {
			t.Fatal(err)
		}
		var runs []daemon.RunSummary
		_ = json.NewDecoder(resp.Body).Decode(&runs)
		_ = resp.Body.Close()
		for _, r := range runs {
			if r.ID == run.ID && (r.Status == daemon.StatusDone || r.Status == daemon.StatusError) {
				goto finished
			}
		}
		time.Sleep(30 * time.Millisecond)
	}
	t.Fatal("run did not finish")
finished:
	cleanup1()

	d2, err := daemon.New(daemon.Options{Token: "restart-token", Version: "test"})
	if err != nil {
		t.Fatal(err)
	}
	addr2, cleanup2, err := d2.StartTest()
	if err != nil {
		t.Fatal(err)
	}
	defer cleanup2()
	base2 := "http://" + addr2

	req = authReq(t, http.MethodGet, base2+"/v1/runs/"+run.ID+"/replay", token, nil)
	resp, err = client.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = resp.Body.Close() }()
	if resp.StatusCode != 200 {
		b, _ := io.ReadAll(resp.Body)
		t.Fatalf("replay after restart: %d %s", resp.StatusCode, b)
	}
	var out map[string]any
	if err := json.NewDecoder(resp.Body).Decode(&out); err != nil {
		t.Fatal(err)
	}
	if fmt.Sprint(out["run_id"]) != run.ID {
		t.Fatalf("run_id mismatch: %v", out["run_id"])
	}

	req = authReq(t, http.MethodGet, base2+"/v1/runs/"+run.ID+"/trace", token, nil)
	resp, err = client.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = resp.Body.Close() }()
	if resp.StatusCode != 200 {
		b, _ := io.ReadAll(resp.Body)
		t.Fatalf("trace after restart: %d %s", resp.StatusCode, b)
	}
}

func TestShutdownJoinsRunWriters(t *testing.T) {
	home := t.TempDir()
	daemon.SetHomeOverride(home)
	t.Cleanup(func() { daemon.SetHomeOverride("") })

	d, err := daemon.New(daemon.Options{Token: "shutdown-token", Version: "test"})
	if err != nil {
		t.Fatal(err)
	}
	addr, cleanup, err := d.StartTest()
	if err != nil {
		t.Fatal(err)
	}
	base := "http://" + addr
	client := &http.Client{Timeout: 30 * time.Second}
	token := "shutdown-token"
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
	if resp.StatusCode != 201 {
		b, _ := io.ReadAll(resp.Body)
		_ = resp.Body.Close()
		t.Fatalf("create run: %d %s", resp.StatusCode, b)
	}
	_ = resp.Body.Close()

	cleanup()

	if err := os.RemoveAll(home); err != nil {
		t.Fatalf("home dir still busy after shutdown: %v", err)
	}
	if err := os.RemoveAll(dir); err != nil {
		t.Fatalf("space dir still busy after shutdown: %v", err)
	}
}

func waitRunDone(t *testing.T, client *http.Client, base, token, runID string) daemon.RunSummary {
	t.Helper()
	deadline := time.Now().Add(15 * time.Second)
	for time.Now().Before(deadline) {
		req := authReq(t, http.MethodGet, base+"/v1/runs", token, nil)
		resp, err := client.Do(req)
		if err != nil {
			t.Fatal(err)
		}
		var runs []daemon.RunSummary
		_ = json.NewDecoder(resp.Body).Decode(&runs)
		_ = resp.Body.Close()
		for _, r := range runs {
			if r.ID == runID && (r.Status == daemon.StatusDone || r.Status == daemon.StatusError || r.Status == daemon.StatusCanceled) {
				return r
			}
		}
		time.Sleep(30 * time.Millisecond)
	}
	t.Fatal("run did not finish")
	return daemon.RunSummary{}
}

func TestReplayAfterSpaceDeleted(t *testing.T) {
	_, addr, token, cleanup := testDaemon(t)
	defer cleanup()
	base := "http://" + addr
	client := &http.Client{Timeout: 30 * time.Second}
	dir := t.TempDir()
	_ = os.WriteFile(filepath.Join(dir, "README.md"), []byte("hi"), 0o644)
	sp := createSpace(t, client, base, token, dir)

	req := authReq(t, http.MethodPost, base+"/v1/runs", token, daemon.CreateRunRequest{
		SpaceID: sp.ID, Provider: "mock", Model: "mock-demo", Prompt: "keep replay",
	})
	resp, err := client.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	var run daemon.RunSummary
	_ = json.NewDecoder(resp.Body).Decode(&run)
	_ = resp.Body.Close()
	// createSpace canonicalizes via Abs+EvalSymlinks (macOS /var→/private/var, Windows 8.3).
	if !sameFSPath(run.SpacePath, dir) {
		t.Fatalf("space_path: got %q want %q (or symlink-equivalent)", run.SpacePath, dir)
	}
	finished := waitRunDone(t, client, base, token, run.ID)
	if !sameFSPath(finished.SpacePath, dir) {
		t.Fatalf("persisted space_path: got %q want equivalent of %q", finished.SpacePath, dir)
	}

	req = authReq(t, http.MethodDelete, base+"/v1/spaces/"+sp.ID, token, nil)
	resp, err = client.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	_ = resp.Body.Close()
	if resp.StatusCode != 200 {
		t.Fatalf("delete space: %d", resp.StatusCode)
	}
	cleanup()

	d2, err := daemon.New(daemon.Options{Token: token, Version: "test"})
	if err != nil {
		t.Fatal(err)
	}
	addr2, cleanup2, err := d2.StartTest()
	if err != nil {
		t.Fatal(err)
	}
	defer cleanup2()

	req = authReq(t, http.MethodGet, "http://"+addr2+"/v1/runs/"+run.ID+"/replay", token, nil)
	resp, err = client.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = resp.Body.Close() }()
	if resp.StatusCode != 200 {
		b, _ := io.ReadAll(resp.Body)
		t.Fatalf("replay after space delete: %d %s", resp.StatusCode, b)
	}
	var out map[string]any
	if err := json.NewDecoder(resp.Body).Decode(&out); err != nil {
		t.Fatal(err)
	}
	if fmt.Sprint(out["run_id"]) != run.ID {
		t.Fatalf("run_id mismatch: %v", out["run_id"])
	}
}

func TestDaemonEventsIncludeSeq(t *testing.T) {
	_, addr, token, cleanup := testDaemon(t)
	defer cleanup()
	base := "http://" + addr
	client := &http.Client{Timeout: 30 * time.Second}
	dir := t.TempDir()
	_ = os.WriteFile(filepath.Join(dir, "README.md"), []byte("# harnix\n"), 0o644)
	sp := createSpace(t, client, base, token, dir)

	req := authReq(t, http.MethodPost, base+"/v1/runs", token, daemon.CreateRunRequest{
		SpaceID: sp.ID, Provider: "mock", Model: "mock-demo", Prompt: "seq please",
	})
	resp, err := client.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	var run daemon.RunSummary
	_ = json.NewDecoder(resp.Body).Decode(&run)
	_ = resp.Body.Close()
	_ = waitRunDone(t, client, base, token, run.ID)

	req = authReq(t, http.MethodGet, base+"/v1/runs/"+run.ID+"/replay", token, nil)
	resp, err = client.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = resp.Body.Close() }()
	if resp.StatusCode != 200 {
		b, _ := io.ReadAll(resp.Body)
		t.Fatalf("replay: %d %s", resp.StatusCode, b)
	}
	var out struct {
		Events []daemon.StreamEvent `json:"events"`
	}
	if err := json.NewDecoder(resp.Body).Decode(&out); err != nil {
		t.Fatal(err)
	}
	if len(out.Events) == 0 {
		t.Fatal("expected buffered events")
	}
	seen := map[int64]bool{}
	var sawStart, sawEnd bool
	for _, ev := range out.Events {
		if ev.Seq <= 0 {
			t.Fatalf("event %s missing seq: %+v", ev.Type, ev)
		}
		if seen[ev.Seq] {
			t.Fatalf("duplicate seq %d", ev.Seq)
		}
		seen[ev.Seq] = true
		if ev.Type == "run_start" {
			sawStart = true
		}
		if ev.Type == "run_end" {
			sawEnd = true
		}
	}
	if !sawStart || !sawEnd {
		t.Fatalf("missing run_start/run_end in %+v", out.Events)
	}
}
