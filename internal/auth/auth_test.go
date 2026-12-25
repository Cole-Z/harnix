package auth

import (
	"context"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
	"time"
)

func TestStorePermsAndRedaction(t *testing.T) {
	dir := t.TempDir()
	SetPathOverride(filepath.Join(dir, "auth.json"))
	t.Cleanup(func() { SetPathOverride("") })

	c := Credential{Provider: "openai", APIKey: "sk-test-secret-value-1234", Method: "api_key"}
	if err := Put(c); err != nil {
		t.Fatal(err)
	}
	p, err := Path()
	if err != nil {
		t.Fatal(err)
	}
	fi, err := os.Stat(p)
	if err != nil {
		t.Fatal(err)
	}
	if runtime.GOOS != "windows" {
		if fi.Mode().Perm()&0o077 != 0 {
			t.Fatalf("auth.json perms too open: %o", fi.Mode().Perm())
		}
	}
	dirFi, err := os.Stat(filepath.Dir(p))
	if err != nil {
		t.Fatal(err)
	}
	if runtime.GOOS != "windows" {
		if dirFi.Mode().Perm()&0o077 != 0 {
			t.Fatalf("auth dir perms too open: %o", dirFi.Mode().Perm())
		}
	}
	got, ok, err := Get("openai")
	if err != nil || !ok || got.APIKey != "sk-test-secret-value-1234" {
		t.Fatalf("%+v ok=%v err=%v", got, ok, err)
	}
	red := RedactCredential(got)
	if strings.Contains(red.APIKey, "sk-test") {
		t.Fatalf("not redacted: %s", red.APIKey)
	}
}

func TestResolvePrecedenceEnvOverStore(t *testing.T) {
	dir := t.TempDir()
	SetPathOverride(filepath.Join(dir, "auth.json"))
	t.Cleanup(func() { SetPathOverride("") })
	_ = Put(Credential{Provider: "openai", APIKey: "from-store", Method: "api_key"})

	t.Setenv("OPENAI_API_KEY", "from-env")
	r := ResolveAPIKey("openai", "", "")
	if r.APIKey != "from-env" || !strings.HasPrefix(r.Source, "env:") {
		t.Fatalf("%+v", r)
	}
	t.Setenv("OPENAI_API_KEY", "")
	r = ResolveAPIKey("openai", "", "")
	if r.APIKey != "from-store" || r.Source != "auth_store" {
		t.Fatalf("%+v", r)
	}
	// Config/existing key wins
	r = ResolveAPIKey("openai", "", "from-config")
	if r.APIKey != "from-config" || r.Source != "config" {
		t.Fatalf("%+v", r)
	}
}

func TestOAuthPKCELocalhostCallback(t *testing.T) {
	dir := t.TempDir()
	SetPathOverride(filepath.Join(dir, "auth.json"))
	t.Cleanup(func() { SetPathOverride("") })

	tokenSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_ = r.ParseForm()
		if r.Form.Get("code") != "test-code" {
			http.Error(w, "bad code", 400)
			return
		}
		if r.Form.Get("code_verifier") == "" {
			http.Error(w, "missing verifier", 400)
			return
		}
		_ = json.NewEncoder(w).Encode(map[string]any{"key": "or-key-from-oauth", "access_token": "unused"})
	}))
	defer tokenSrv.Close()

	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()

	opened := make(chan string, 1)
	cred, err := Login(ctx, LoginOptions{
		Provider: "openrouter",
		Stdout:   io.Discard,
		Stdin:    strings.NewReader(""),
		OpenBrowserFn: func(u string) error {
			opened <- u
			return nil
		},
		ListenFn: func(ctx context.Context) (string, <-chan CallbackResult, func() error, error) {
			ch := make(chan CallbackResult, 1)
			redirect := "http://127.0.0.1:9/callback"
			go func() {
				select {
				case u := <-opened:
					state := ""
					if i := strings.Index(u, "state="); i >= 0 {
						rest := u[i+6:]
						if j := strings.IndexAny(rest, "&"); j >= 0 {
							rest = rest[:j]
						}
						state = rest
					}
					ch <- CallbackResult{Code: "test-code", State: state}
				case <-ctx.Done():
				}
			}()
			return redirect, ch, func() error { return nil }, nil
		},
		ExchangeFn: func(ctx context.Context, tokenURL, clientID, clientSecret, code, redirectURI, verifier string) (*TokenResponse, error) {
			req, _ := http.NewRequestWithContext(ctx, http.MethodPost, tokenSrv.URL, strings.NewReader(
				"code="+code+"&code_verifier="+verifier+"&grant_type=authorization_code&redirect_uri="+redirectURI+"&client_id="+clientID,
			))
			req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
			resp, err := http.DefaultClient.Do(req)
			if err != nil {
				return nil, err
			}
			defer func() { _ = resp.Body.Close() }()
			var tr TokenResponse
			if err := json.NewDecoder(resp.Body).Decode(&tr); err != nil {
				return nil, err
			}
			return &tr, nil
		},
	})
	if err != nil {
		t.Fatal(err)
	}
	if cred.APIKey != "or-key-from-oauth" || cred.Method != "oauth" {
		t.Fatalf("%+v", cred)
	}
	got, ok, _ := Get("openrouter")
	if !ok || got.APIKey != "or-key-from-oauth" {
		t.Fatalf("%+v", got)
	}
}

func TestPKCEChallengeShape(t *testing.T) {
	p, err := NewPKCE()
	if err != nil {
		t.Fatal(err)
	}
	if p.Method != "S256" || len(p.Verifier) < 32 || len(p.Challenge) < 32 {
		t.Fatalf("%+v", p)
	}
}

func TestListenCallbackReal(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	redirect, ch, shutdown, err := ListenCallback(ctx)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = shutdown() }()
	if !strings.Contains(redirect, "127.0.0.1") {
		t.Fatalf("%s", redirect)
	}
	go func() {
		resp, err := http.Get(redirect + "?code=abc&state=xyz")
		if err == nil {
			_, _ = io.Copy(io.Discard, resp.Body)
			_ = resp.Body.Close()
		}
	}()
	res := <-ch
	if res.Code != "abc" || res.State != "xyz" {
		t.Fatalf("%+v", res)
	}
}

func TestAPIKeyLoginNonInteractive(t *testing.T) {
	dir := t.TempDir()
	SetPathOverride(filepath.Join(dir, "auth.json"))
	t.Cleanup(func() { SetPathOverride("") })
	c, err := Login(context.Background(), LoginOptions{
		Provider: "openai", APIKey: "sk-live-xyz", NoBrowser: true, Stdout: io.Discard,
	})
	if err != nil {
		t.Fatal(err)
	}
	if c.Method != "api_key" {
		t.Fatalf("%+v", c)
	}
}
