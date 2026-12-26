package daemon_test

import (
	"encoding/json"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/Cole-Z/harnix/internal/daemon"
)

func TestCreateSpaceReusesSamePath(t *testing.T) {
	_, addr, token, cleanup := testDaemon(t)
	defer cleanup()
	base := "http://" + addr
	client := &http.Client{Timeout: 5 * time.Second}
	dir := t.TempDir()

	req1 := authReq(t, http.MethodPost, base+"/v1/spaces", token, daemon.CreateSpaceRequest{
		Name: "first", Path: dir, DefaultProvider: "mock", DefaultModel: "mock-demo",
		Trust: daemon.TrustUntrusted,
	})
	resp1, err := client.Do(req1)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = resp1.Body.Close() }()
	if resp1.StatusCode != 201 {
		b, _ := io.ReadAll(resp1.Body)
		t.Fatalf("create: %d %s", resp1.StatusCode, b)
	}
	var sp1 daemon.Space
	if err := json.NewDecoder(resp1.Body).Decode(&sp1); err != nil {
		t.Fatal(err)
	}

	// Same folder via a different string form (trailing separator / relative).
	dupPath := dir + string(filepath.Separator)
	req2 := authReq(t, http.MethodPost, base+"/v1/spaces", token, daemon.CreateSpaceRequest{
		Name: "second", Path: dupPath, DefaultProvider: "mock", DefaultModel: "mock-demo",
	})
	resp2, err := client.Do(req2)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = resp2.Body.Close() }()
	if resp2.StatusCode != 200 {
		b, _ := io.ReadAll(resp2.Body)
		t.Fatalf("expected reuse 200, got %d %s", resp2.StatusCode, b)
	}
	var sp2 daemon.Space
	if err := json.NewDecoder(resp2.Body).Decode(&sp2); err != nil {
		t.Fatal(err)
	}
	if sp2.ID != sp1.ID {
		t.Fatalf("expected same space id, got %s vs %s", sp1.ID, sp2.ID)
	}

	listReq := authReq(t, http.MethodGet, base+"/v1/spaces", token, nil)
	listResp, err := client.Do(listReq)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = listResp.Body.Close() }()
	var spaces []daemon.Space
	if err := json.NewDecoder(listResp.Body).Decode(&spaces); err != nil {
		t.Fatal(err)
	}
	count := 0
	for _, s := range spaces {
		if s.ID == sp1.ID {
			count++
		}
	}
	if count != 1 {
		t.Fatalf("expected one space for path, listed %d matching (total %d)", count, len(spaces))
	}
}

func TestSpaceTrustPersistsAcrossList(t *testing.T) {
	_, addr, token, cleanup := testDaemon(t)
	defer cleanup()
	base := "http://" + addr
	client := &http.Client{Timeout: 5 * time.Second}
	dir := t.TempDir()

	req := authReq(t, http.MethodPost, base+"/v1/spaces", token, daemon.CreateSpaceRequest{
		Name: "desk", Path: dir, DefaultProvider: "mock", DefaultModel: "mock-demo",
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
		t.Fatalf("want untrusted, got %q", sp.Trust)
	}

	for _, next := range []string{daemon.TrustReadOnly, daemon.TrustTrusted} {
		trustReq := authReq(t, http.MethodPost, base+"/v1/spaces/"+sp.ID+"/trust", token, daemon.SpaceTrustRequest{
			Trust: next,
		})
		trustResp, err := client.Do(trustReq)
		if err != nil {
			t.Fatal(err)
		}
		if trustResp.StatusCode != 200 {
			b, _ := io.ReadAll(trustResp.Body)
			_ = trustResp.Body.Close()
			t.Fatalf("trust %s: %d %s", next, trustResp.StatusCode, b)
		}
		var updated daemon.Space
		if err := json.NewDecoder(trustResp.Body).Decode(&updated); err != nil {
			_ = trustResp.Body.Close()
			t.Fatal(err)
		}
		_ = trustResp.Body.Close()
		if updated.Trust != next {
			t.Fatalf("response trust=%q want %q", updated.Trust, next)
		}
		if updated.ID != sp.ID {
			t.Fatalf("id changed")
		}

		listReq := authReq(t, http.MethodGet, base+"/v1/spaces", token, nil)
		listResp, err := client.Do(listReq)
		if err != nil {
			t.Fatal(err)
		}
		var spaces []daemon.Space
		if err := json.NewDecoder(listResp.Body).Decode(&spaces); err != nil {
			_ = listResp.Body.Close()
			t.Fatal(err)
		}
		_ = listResp.Body.Close()
		found := false
		for _, s := range spaces {
			if s.ID == sp.ID {
				found = true
				if s.Trust != next {
					t.Fatalf("listed trust=%q want %q", s.Trust, next)
				}
			}
		}
		if !found {
			t.Fatal("space missing from list")
		}
	}
}

func TestMigrateSpacesDedupeCollapsesDuplicates(t *testing.T) {
	home := t.TempDir()
	daemon.SetHomeOverride(home)
	t.Cleanup(func() { daemon.SetHomeOverride("") })

	dir := t.TempDir()
	// Seed duplicate paths as a v0.2.0 user would have on disk.
	storePath := filepath.Join(home, "spaces.json")
	raw := map[string]any{
		"version": 1,
		"spaces": []map[string]any{
			{"id": "a", "name": "Desktop", "path": dir, "trust": "untrusted"},
			{"id": "b", "name": "Desktop", "path": dir + string(filepath.Separator), "trust": "trusted"},
			{"id": "c", "name": "Desktop", "path": dir, "trust": "read_only"},
		},
	}
	b, err := json.MarshalIndent(raw, "", "  ")
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(storePath, b, 0o600); err != nil {
		t.Fatal(err)
	}
	if err := daemon.MigrateSpacesDedupe(); err != nil {
		t.Fatal(err)
	}

	data, err := os.ReadFile(storePath)
	if err != nil {
		t.Fatal(err)
	}
	var st struct {
		Spaces []daemon.Space `json:"spaces"`
	}
	if err := json.Unmarshal(data, &st); err != nil {
		t.Fatal(err)
	}
	if len(st.Spaces) != 1 {
		t.Fatalf("expected 1 space after migration, got %d (%+v)", len(st.Spaces), st.Spaces)
	}
	if st.Spaces[0].Trust != daemon.TrustTrusted {
		t.Fatalf("expected highest trust kept, got %q", st.Spaces[0].Trust)
	}
	if st.Spaces[0].ID != "b" {
		t.Fatalf("expected trusted duplicate id=b kept, got %s", st.Spaces[0].ID)
	}
}

func TestEnsureDefaultSpaceUsesHarnixDemoNotCwd(t *testing.T) {
	home := t.TempDir()
	daemon.SetHomeOverride(home)
	t.Cleanup(func() { daemon.SetHomeOverride("") })

	wd, err := os.Getwd()
	if err != nil {
		t.Fatal(err)
	}
	if err := os.Chdir("/"); err != nil {
		t.Skip("cannot chdir to /")
	}
	t.Cleanup(func() { _ = os.Chdir(wd) })

	sp, err := daemon.EnsureDefaultSpace()
	if err != nil {
		t.Fatal(err)
	}
	if sp == nil {
		t.Fatal("expected space")
	}
	if sp.Path == "/" || sp.Name == "/" || sp.Name == "desktop" {
		t.Fatalf("default space must not mirror cwd: %+v", sp)
	}
	want := filepath.Join(home, "harnix-demo")
	if !sameFSPath(sp.Path, want) {
		// Fall back: path must still live under the (symlink-resolved) home.
		homeEval := home
		if e, err := filepath.EvalSymlinks(home); err == nil {
			homeEval = e
		}
		if !strings.HasPrefix(sp.Path, homeEval+string(filepath.Separator)) && sp.Path != homeEval {
			t.Fatalf("expected path under %s (or %s), got %s", home, homeEval, sp.Path)
		}
	}
	if sp.Name != "harnix-demo" {
		t.Fatalf("name=%q", sp.Name)
	}
}
