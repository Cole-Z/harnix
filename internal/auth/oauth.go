package auth

import (
	"context"
	"crypto/rand"
	"crypto/sha256"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/url"
	"strings"
	"time"
)

// PKCE holds a generated code verifier/challenge pair.
type PKCE struct {
	Verifier  string
	Challenge string
	Method    string // S256
}

// NewPKCE generates an RFC 7636 S256 PKCE pair.
func NewPKCE() (PKCE, error) {
	b := make([]byte, 32)
	if _, err := rand.Read(b); err != nil {
		return PKCE{}, err
	}
	verifier := base64.RawURLEncoding.EncodeToString(b)
	sum := sha256.Sum256([]byte(verifier))
	challenge := base64.RawURLEncoding.EncodeToString(sum[:])
	return PKCE{Verifier: verifier, Challenge: challenge, Method: "S256"}, nil
}

// randomState returns an opaque CSRF state value.
func randomState() (string, error) {
	b := make([]byte, 16)
	if _, err := rand.Read(b); err != nil {
		return "", err
	}
	return base64.RawURLEncoding.EncodeToString(b), nil
}

// CallbackResult is delivered by the localhost OAuth callback server.
type CallbackResult struct {
	Code  string
	State string
	Error string
	Raw   url.Values
}

// ListenCallback starts a one-shot localhost HTTP server for OAuth redirects.
// Returns the redirect URI (http://127.0.0.1:<port>/callback), a channel for the
// result, and a shutdown function.
func ListenCallback(ctx context.Context) (redirectURI string, results <-chan CallbackResult, shutdown func() error, err error) {
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		return "", nil, nil, err
	}
	port := ln.Addr().(*net.TCPAddr).Port
	redirectURI = fmt.Sprintf("http://127.0.0.1:%d/callback", port)
	ch := make(chan CallbackResult, 1)
	mux := http.NewServeMux()
	srv := &http.Server{Handler: mux}
	mux.HandleFunc("/callback", func(w http.ResponseWriter, r *http.Request) {
		q := r.URL.Query()
		res := CallbackResult{
			Code:  q.Get("code"),
			State: q.Get("state"),
			Error: q.Get("error"),
			Raw:   q,
		}
		if res.Error != "" {
			_, _ = io.WriteString(w, "<html><body><h3>Authorization failed</h3><p>You can close this window.</p></body></html>")
		} else {
			_, _ = io.WriteString(w, "<html><body><h3>harnix authorized</h3><p>You can close this window and return to the terminal.</p></body></html>")
		}
		select {
		case ch <- res:
		default:
		}
	})
	go func() { _ = srv.Serve(ln) }()
	go func() {
		<-ctx.Done()
		_ = srv.Shutdown(context.Background())
	}()
	shutdown = func() error {
		ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
		defer cancel()
		return srv.Shutdown(ctx)
	}
	return redirectURI, ch, shutdown, nil
}

// TokenResponse is a generic OAuth token endpoint payload.
type TokenResponse struct {
	AccessToken  string `json:"access_token"`
	RefreshToken string `json:"refresh_token"`
	TokenType    string `json:"token_type"`
	ExpiresIn    int    `json:"expires_in"`
	APIKey       string `json:"key"` // OpenRouter returns key
	Error        string `json:"error"`
	ErrorDesc    string `json:"error_description"`
}

// ExchangeCode posts an authorization-code + PKCE exchange.
func ExchangeCode(ctx context.Context, tokenURL, clientID, clientSecret, code, redirectURI, verifier string) (*TokenResponse, error) {
	form := url.Values{}
	form.Set("grant_type", "authorization_code")
	form.Set("code", code)
	form.Set("redirect_uri", redirectURI)
	form.Set("client_id", clientID)
	form.Set("code_verifier", verifier)
	if clientSecret != "" {
		form.Set("client_secret", clientSecret)
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, tokenURL, strings.NewReader(form.Encode()))
	if err != nil {
		return nil, err
	}
	req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	req.Header.Set("Accept", "application/json")
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		return nil, err
	}
	defer func() { _ = resp.Body.Close() }()
	body, err := io.ReadAll(io.LimitReader(resp.Body, 1<<20))
	if err != nil {
		return nil, err
	}
	var tr TokenResponse
	if err := json.Unmarshal(body, &tr); err != nil {
		return nil, fmt.Errorf("token decode: %w (%s)", err, truncate(string(body), 200))
	}
	if tr.Error != "" {
		return nil, fmt.Errorf("token error: %s (%s)", tr.Error, tr.ErrorDesc)
	}
	if resp.StatusCode >= 300 {
		return nil, fmt.Errorf("token HTTP %d: %s", resp.StatusCode, truncate(string(body), 200))
	}
	return &tr, nil
}

// BuildAuthURL constructs an authorization URL with PKCE.
func BuildAuthURL(authURL, clientID, redirectURI, state, challenge string, scopes []string, extra map[string]string) string {
	u, err := url.Parse(authURL)
	if err != nil {
		return authURL
	}
	q := u.Query()
	q.Set("response_type", "code")
	q.Set("client_id", clientID)
	q.Set("redirect_uri", redirectURI)
	q.Set("state", state)
	q.Set("code_challenge", challenge)
	q.Set("code_challenge_method", "S256")
	if len(scopes) > 0 {
		q.Set("scope", strings.Join(scopes, " "))
	}
	for k, v := range extra {
		q.Set(k, v)
	}
	u.RawQuery = q.Encode()
	return u.String()
}

func truncate(s string, n int) string {
	if len(s) <= n {
		return s
	}
	return s[:n] + "…"
}
