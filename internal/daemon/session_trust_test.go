package daemon_test

import (
	"encoding/json"
	"io"
	"net/http"
	"testing"
	"time"

	"github.com/Cole-Z/harnix/internal/daemon"
)

func TestUntrustedSpaceRefusesRun(t *testing.T) {
	_, addr, token, cleanup := testDaemon(t)
	defer cleanup()
	base := "http://" + addr
	client := &http.Client{Timeout: 5 * time.Second}
	dir := t.TempDir()

	req := authReq(t, http.MethodPost, base+"/v1/spaces", token, daemon.CreateSpaceRequest{
		Name: "locked", Path: dir, DefaultProvider: "mock", DefaultModel: "mock-demo",
		Trust: daemon.TrustUntrusted,
	})
	resp, err := client.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = resp.Body.Close() }()
	var sp daemon.Space
	if err := json.NewDecoder(resp.Body).Decode(&sp); err != nil {
		t.Fatal(err)
	}
	if sp.Trust != daemon.TrustUntrusted {
		t.Fatalf("trust=%q", sp.Trust)
	}

	runReq := authReq(t, http.MethodPost, base+"/v1/runs", token, daemon.CreateRunRequest{
		SpaceID: sp.ID, Provider: "mock", Model: "mock-demo", Prompt: "hello",
	})
	runResp, err := client.Do(runReq)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = runResp.Body.Close() }()
	if runResp.StatusCode == 201 {
		t.Fatal("untrusted space must refuse runs")
	}
	body, _ := io.ReadAll(runResp.Body)
	if !contains(string(body), "untrusted") {
		t.Fatalf("expected untrusted error, got %s", body)
	}
}

func TestSpaceTrustUpdateAndSessionContinuation(t *testing.T) {
	_, addr, token, cleanup := testDaemon(t)
	defer cleanup()
	base := "http://" + addr
	client := &http.Client{Timeout: 30 * time.Second}
	dir := t.TempDir()

	sp := createSpace(t, client, base, token, dir)

	// Revoke to read_only then trust again.
	trustReq := authReq(t, http.MethodPost, base+"/v1/spaces/"+sp.ID+"/trust", token, daemon.SpaceTrustRequest{
		Trust: daemon.TrustReadOnly,
	})
	trustResp, err := client.Do(trustReq)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = trustResp.Body.Close() }()
	if trustResp.StatusCode != 200 {
		b, _ := io.ReadAll(trustResp.Body)
		t.Fatalf("trust update: %d %s", trustResp.StatusCode, b)
	}
	var updated daemon.Space
	if err := json.NewDecoder(trustResp.Body).Decode(&updated); err != nil {
		t.Fatal(err)
	}
	if updated.Trust != daemon.TrustReadOnly {
		t.Fatalf("got trust %q", updated.Trust)
	}

	trustReq2 := authReq(t, http.MethodPost, base+"/v1/spaces/"+sp.ID+"/trust", token, daemon.SpaceTrustRequest{
		Trust: daemon.TrustTrusted,
	})
	trustResp2, err := client.Do(trustReq2)
	if err != nil {
		t.Fatal(err)
	}
	_ = trustResp2.Body.Close()

	runReq := authReq(t, http.MethodPost, base+"/v1/runs", token, daemon.CreateRunRequest{
		SpaceID: sp.ID, Provider: "mock", Model: "mock-demo", Prompt: "turn one",
	})
	runResp, err := client.Do(runReq)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = runResp.Body.Close() }()
	if runResp.StatusCode != 201 {
		b, _ := io.ReadAll(runResp.Body)
		t.Fatalf("create run: %d %s", runResp.StatusCode, b)
	}
	var run1 daemon.RunSummary
	if err := json.NewDecoder(runResp.Body).Decode(&run1); err != nil {
		t.Fatal(err)
	}
	if run1.SessionID == "" {
		t.Fatal("expected session_id")
	}
	waitTerminal(t, client, base, token, run1.ID)

	runReq2 := authReq(t, http.MethodPost, base+"/v1/runs", token, daemon.CreateRunRequest{
		SpaceID: sp.ID, Provider: "mock", Model: "mock-demo", Prompt: "turn two",
		SessionID: run1.SessionID,
	})
	runResp2, err := client.Do(runReq2)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = runResp2.Body.Close() }()
	if runResp2.StatusCode != 201 {
		b, _ := io.ReadAll(runResp2.Body)
		t.Fatalf("follow-up run: %d %s", runResp2.StatusCode, b)
	}
	var run2 daemon.RunSummary
	if err := json.NewDecoder(runResp2.Body).Decode(&run2); err != nil {
		t.Fatal(err)
	}
	if run2.SessionID != run1.SessionID {
		t.Fatalf("session mismatch %q vs %q", run2.SessionID, run1.SessionID)
	}
	waitTerminal(t, client, base, token, run2.ID)
}

func waitTerminal(t *testing.T, client *http.Client, base, token, id string) {
	t.Helper()
	deadline := time.Now().Add(20 * time.Second)
	for time.Now().Before(deadline) {
		req := authReq(t, http.MethodGet, base+"/v1/runs", token, nil)
		resp, err := client.Do(req)
		if err != nil {
			t.Fatal(err)
		}
		var runs []daemon.RunSummary
		if err := json.NewDecoder(resp.Body).Decode(&runs); err != nil {
			_ = resp.Body.Close()
			t.Fatal(err)
		}
		_ = resp.Body.Close()
		for _, r := range runs {
			if r.ID == id && (r.Status == daemon.StatusDone || r.Status == daemon.StatusError || r.Status == daemon.StatusCanceled) {
				return
			}
		}
		time.Sleep(50 * time.Millisecond)
	}
	t.Fatalf("run %s did not finish", id)
}

func contains(s, sub string) bool {
	return len(s) >= len(sub) && (s == sub || len(sub) == 0 ||
		(len(s) > 0 && (func() bool {
			for i := 0; i+len(sub) <= len(s); i++ {
				if s[i:i+len(sub)] == sub {
					return true
				}
			}
			return false
		})()))
}
