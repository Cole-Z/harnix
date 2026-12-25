package auth

import (
	"bufio"
	"context"
	"fmt"
	"io"
	"net/http"
	"os"
	"strings"
	"time"

	"golang.org/x/term"

	"github.com/Cole-Z/harnix/internal/config"
)

// LoginOptions configures an interactive login.
type LoginOptions struct {
	Provider      string
	Stdout        io.Writer
	Stdin         io.Reader
	NoBrowser     bool
	ConfigOAuth   *config.OAuthProvider
	HTTPClient    *http.Client
	APIKey        string // non-interactive / tests
	OpenBrowserFn func(string) error
	ListenFn      func(context.Context, string) (string, <-chan CallbackResult, func() error, error)
	ExchangeFn    func(context.Context, string, string, string, string, string, string) (*TokenResponse, error)
}

func (o *LoginOptions) out() io.Writer {
	if o.Stdout != nil {
		return o.Stdout
	}
	return os.Stdout
}

func (o *LoginOptions) in() io.Reader {
	if o.Stdin != nil {
		return o.Stdin
	}
	return os.Stdin
}

func (o *LoginOptions) open(url string) error {
	if o.OpenBrowserFn != nil {
		return o.OpenBrowserFn(url)
	}
	return OpenBrowser(url)
}

func (o *LoginOptions) listen(ctx context.Context, state string) (string, <-chan CallbackResult, func() error, error) {
	if o.ListenFn != nil {
		return o.ListenFn(ctx, state)
	}
	return ListenCallback(ctx, state)
}

func (o *LoginOptions) exchange(ctx context.Context, tokenURL, clientID, clientSecret, code, redirectURI, verifier string) (*TokenResponse, error) {
	if o.ExchangeFn != nil {
		return o.ExchangeFn(ctx, tokenURL, clientID, clientSecret, code, redirectURI, verifier)
	}
	return ExchangeCode(ctx, tokenURL, clientID, clientSecret, code, redirectURI, verifier)
}

// Login performs provider-appropriate authentication and persists credentials.
func Login(ctx context.Context, opts LoginOptions) (Credential, error) {
	prov := NormalizeProvider(opts.Provider)
	switch prov {
	case "openrouter":
		return loginOpenRouter(ctx, opts)
	case "google":
		return loginGoogle(ctx, opts)
	case "openai", "anthropic", "xai":
		return loginAPIKeyBrowser(ctx, opts, prov)
	default:
		if opts.ConfigOAuth != nil {
			return loginGenericOAuth(ctx, opts, *opts.ConfigOAuth)
		}
		return Credential{}, fmt.Errorf("unknown provider %q (supported: openai, anthropic, xai, openrouter, google, or configured oauth.*)", opts.Provider)
	}
}

func (o *LoginOptions) httpClient() *http.Client {
	if o.HTTPClient != nil {
		return o.HTTPClient
	}
	return http.DefaultClient
}

func loginAPIKeyBrowser(ctx context.Context, opts LoginOptions, prov string) (Credential, error) {
	_ = ctx
	console := APIKeyConsoleURL(prov)
	fmt.Fprintf(opts.out(), "Browser-assisted API key login for %s\n", prov)
	if console != "" && !opts.NoBrowser {
		fmt.Fprintf(opts.out(), "Opening %s …\n", console)
		if err := opts.open(console); err != nil {
			fmt.Fprintf(opts.out(), "Could not open browser (%v). Open manually: %s\n", err, console)
		}
	} else if console != "" {
		fmt.Fprintf(opts.out(), "Open: %s\n", console)
	}
	key := strings.TrimSpace(opts.APIKey)
	if key == "" {
		var err error
		key, err = readSecret(opts.out(), opts.in(), fmt.Sprintf("Paste %s API key: ", prov))
		if err != nil {
			return Credential{}, err
		}
	}
	if key == "" {
		return Credential{}, fmt.Errorf("empty API key")
	}
	c := Credential{
		Provider:  prov,
		APIKey:    key,
		Method:    "api_key",
		UpdatedAt: time.Now().UTC(),
	}
	if prov == "xai" {
		c.BaseURL = "https://api.x.ai/v1"
	}
	if err := Put(c); err != nil {
		return Credential{}, err
	}
	fmt.Fprintf(opts.out(), "Saved %s credentials to auth store.\n", prov)
	return c, nil
}

// OpenRouter PKCE: https://openrouter.ai/docs/guides/overview/auth/oauth
const (
	openRouterAuthURL  = "https://openrouter.ai/auth"
	openRouterTokenURL = "https://openrouter.ai/api/v1/auth/keys"
	openRouterClientID = "harnix"
)

func loginOpenRouter(ctx context.Context, opts LoginOptions) (Credential, error) {
	fmt.Fprintln(opts.out(), "OpenRouter OAuth 2.0 PKCE login")
	pkce, err := NewPKCE()
	if err != nil {
		return Credential{}, err
	}
	state, err := randomState()
	if err != nil {
		return Credential{}, err
	}
	redirect, ch, shutdown, err := opts.listen(ctx, state)
	if err != nil {
		return Credential{}, err
	}
	defer func() { _ = shutdown() }()

	authURL := BuildAuthURL(openRouterAuthURL, openRouterClientID, redirect, state, pkce.Challenge, nil, map[string]string{
		"callback_url": redirect,
	})
	fmt.Fprintf(opts.out(), "Opening browser for OpenRouter authorization…\n%s\n", authURL)
	if !opts.NoBrowser {
		if err := opts.open(authURL); err != nil {
			fmt.Fprintf(opts.out(), "Open manually: %s\n", authURL)
		}
	}
	var res CallbackResult
	select {
	case <-ctx.Done():
		return Credential{}, ctx.Err()
	case res = <-ch:
	case <-time.After(5 * time.Minute):
		return Credential{}, fmt.Errorf("oauth timeout waiting for callback")
	}
	if res.Error != "" {
		return Credential{}, fmt.Errorf("oauth error: %s", res.Error)
	}
	if res.State != state {
		return Credential{}, fmt.Errorf("oauth state mismatch")
	}
	tr, err := opts.exchange(ctx, openRouterTokenURL, openRouterClientID, "", res.Code, redirect, pkce.Verifier)
	if err != nil {
		return Credential{}, err
	}
	key := tr.APIKey
	if key == "" {
		key = tr.AccessToken
	}
	if key == "" {
		return Credential{}, fmt.Errorf("openrouter returned empty key")
	}
	c := Credential{
		Provider:  "openrouter",
		APIKey:    key,
		BaseURL:   "https://openrouter.ai/api/v1",
		Method:    "oauth",
		UpdatedAt: time.Now().UTC(),
	}
	if err := Put(c); err != nil {
		return Credential{}, err
	}
	fmt.Fprintln(opts.out(), "Saved OpenRouter API key from OAuth exchange.")
	return c, nil
}

const (
	googleAuthURL  = "https://accounts.google.com/o/oauth2/v2/auth"
	googleTokenURL = "https://oauth2.googleapis.com/token"
	// Public desktop client id placeholder — users should set oauth.google.client_id
	// or GOOGLE_OAUTH_CLIENT_ID. Without it we fall back to API-key console flow.
	googleDefaultScopes = "https://www.googleapis.com/auth/generative-language.retriever https://www.googleapis.com/auth/cloud-platform"
)

func loginGoogle(ctx context.Context, opts LoginOptions) (Credential, error) {
	clientID := os.Getenv("GOOGLE_OAUTH_CLIENT_ID")
	clientSecret := os.Getenv("GOOGLE_OAUTH_CLIENT_SECRET")
	if opts.ConfigOAuth != nil && opts.ConfigOAuth.ClientID != "" {
		clientID = opts.ConfigOAuth.ClientID
		clientSecret = opts.ConfigOAuth.ClientSecret
	}
	if clientID == "" {
		fmt.Fprintln(opts.out(), "No Google OAuth client_id configured — using API key console flow.")
		fmt.Fprintln(opts.out(), "Tip: set GOOGLE_OAUTH_CLIENT_ID or oauth.google in harnix.yaml for PKCE.")
		if p, ok := ADCPath(); ok {
			fmt.Fprintf(opts.out(), "Detected Google ADC at %s\n", p)
		}
		c, err := loginAPIKeyBrowser(ctx, opts, "google")
		if err != nil {
			return Credential{}, err
		}
		c.Method = "api_key"
		return c, nil
	}

	fmt.Fprintln(opts.out(), "Google OAuth 2.0 PKCE login")
	pkce, err := NewPKCE()
	if err != nil {
		return Credential{}, err
	}
	state, err := randomState()
	if err != nil {
		return Credential{}, err
	}
	redirect, ch, shutdown, err := opts.listen(ctx, state)
	if err != nil {
		return Credential{}, err
	}
	defer func() { _ = shutdown() }()

	scopes := strings.Fields(googleDefaultScopes)
	if opts.ConfigOAuth != nil && len(opts.ConfigOAuth.Scopes) > 0 {
		scopes = opts.ConfigOAuth.Scopes
	}
	authURL := BuildAuthURL(googleAuthURL, clientID, redirect, state, pkce.Challenge, scopes, map[string]string{
		"access_type": "offline",
		"prompt":      "consent",
	})
	fmt.Fprintf(opts.out(), "Opening browser for Google authorization…\n")
	if !opts.NoBrowser {
		if err := opts.open(authURL); err != nil {
			fmt.Fprintf(opts.out(), "Open manually: %s\n", authURL)
		}
	}
	var res CallbackResult
	select {
	case <-ctx.Done():
		return Credential{}, ctx.Err()
	case res = <-ch:
	case <-time.After(5 * time.Minute):
		return Credential{}, fmt.Errorf("oauth timeout")
	}
	if res.Error != "" {
		return Credential{}, fmt.Errorf("oauth error: %s", res.Error)
	}
	if res.State != state {
		return Credential{}, fmt.Errorf("oauth state mismatch")
	}
	tr, err := opts.exchange(ctx, googleTokenURL, clientID, clientSecret, res.Code, redirect, pkce.Verifier)
	if err != nil {
		return Credential{}, err
	}
	c := Credential{
		Provider:     "google",
		AccessToken:  tr.AccessToken,
		RefreshToken: tr.RefreshToken,
		TokenType:    tr.TokenType,
		ClientID:     clientID,
		Method:       "oauth",
		UpdatedAt:    time.Now().UTC(),
	}
	if tr.ExpiresIn > 0 {
		c.Expiry = time.Now().UTC().Add(time.Duration(tr.ExpiresIn) * time.Second)
	}
	if err := Put(c); err != nil {
		return Credential{}, err
	}
	fmt.Fprintln(opts.out(), "Saved Google OAuth tokens.")
	return c, nil
}

func loginGenericOAuth(ctx context.Context, opts LoginOptions, cfg config.OAuthProvider) (Credential, error) {
	if cfg.DeviceURL != "" {
		return loginDeviceFlow(ctx, opts, cfg)
	}
	if cfg.ClientID == "" || cfg.AuthURL == "" || cfg.TokenURL == "" {
		return Credential{}, fmt.Errorf("oauth.%s requires auth_url, token_url, and client_id", cfg.Name)
	}
	fmt.Fprintf(opts.out(), "Generic OAuth 2.0 PKCE login (%s)\n", cfg.Name)
	pkce, err := NewPKCE()
	if err != nil {
		return Credential{}, err
	}
	state, err := randomState()
	if err != nil {
		return Credential{}, err
	}
	redirect, ch, shutdown, err := opts.listen(ctx, state)
	if err != nil {
		return Credential{}, err
	}
	defer func() { _ = shutdown() }()

	authURL := BuildAuthURL(cfg.AuthURL, cfg.ClientID, redirect, state, pkce.Challenge, cfg.Scopes, nil)
	if !opts.NoBrowser {
		_ = opts.open(authURL)
	} else {
		fmt.Fprintf(opts.out(), "Open: %s\n", authURL)
	}
	var res CallbackResult
	select {
	case <-ctx.Done():
		return Credential{}, ctx.Err()
	case res = <-ch:
	case <-time.After(5 * time.Minute):
		return Credential{}, fmt.Errorf("oauth timeout")
	}
	if res.Error != "" {
		return Credential{}, fmt.Errorf("oauth error: %s", res.Error)
	}
	if res.State != state {
		return Credential{}, fmt.Errorf("oauth state mismatch")
	}
	tr, err := opts.exchange(ctx, cfg.TokenURL, cfg.ClientID, cfg.ClientSecret, res.Code, redirect, pkce.Verifier)
	if err != nil {
		return Credential{}, err
	}
	c := Credential{
		Provider:     NormalizeProvider(cfg.Name),
		AccessToken:  tr.AccessToken,
		RefreshToken: tr.RefreshToken,
		APIKey:       tr.APIKey,
		TokenType:    tr.TokenType,
		Method:       "oauth",
		UpdatedAt:    time.Now().UTC(),
	}
	if tr.ExpiresIn > 0 {
		c.Expiry = time.Now().UTC().Add(time.Duration(tr.ExpiresIn) * time.Second)
	}
	if err := Put(c); err != nil {
		return Credential{}, err
	}
	fmt.Fprintf(opts.out(), "Saved OAuth credentials for %s.\n", c.Provider)
	return c, nil
}

func loginDeviceFlow(ctx context.Context, opts LoginOptions, cfg config.OAuthProvider) (Credential, error) {
	if cfg.ClientID == "" || cfg.TokenURL == "" || cfg.DeviceURL == "" {
		return Credential{}, fmt.Errorf("oauth.%s device flow requires device_url, token_url, and client_id", cfg.Name)
	}
	fmt.Fprintf(opts.out(), "OAuth 2.0 device flow (%s)\n", cfg.Name)
	da, err := RequestDeviceCode(ctx, opts.httpClient(), cfg.DeviceURL, cfg.ClientID, cfg.ClientSecret, cfg.Scopes)
	if err != nil {
		return Credential{}, err
	}
	verify := da.VerificationURIComplete
	if verify == "" {
		verify = da.VerificationURI
	}
	fmt.Fprintf(opts.out(), "Enter code %s at %s\n", da.UserCode, da.VerificationURI)
	if verify != "" && !opts.NoBrowser {
		if err := opts.open(verify); err != nil {
			fmt.Fprintf(opts.out(), "Open manually: %s\n", verify)
		}
	} else if verify != "" {
		fmt.Fprintf(opts.out(), "Open: %s\n", verify)
	}
	tr, err := PollDeviceToken(ctx, opts.httpClient(), cfg.TokenURL, cfg.ClientID, cfg.ClientSecret, da)
	if err != nil {
		return Credential{}, err
	}
	c := Credential{
		Provider:     NormalizeProvider(cfg.Name),
		AccessToken:  tr.AccessToken,
		RefreshToken: tr.RefreshToken,
		APIKey:       tr.APIKey,
		TokenType:    tr.TokenType,
		Method:       "device",
		UpdatedAt:    time.Now().UTC(),
	}
	if tr.ExpiresIn > 0 {
		c.Expiry = time.Now().UTC().Add(time.Duration(tr.ExpiresIn) * time.Second)
	}
	if err := Put(c); err != nil {
		return Credential{}, err
	}
	fmt.Fprintf(opts.out(), "Saved device-flow credentials for %s.\n", c.Provider)
	return c, nil
}

func readSecret(out io.Writer, in io.Reader, prompt string) (string, error) {
	fmt.Fprint(out, prompt)
	// Prefer no-echo when stdin is a terminal.
	if f, ok := in.(*os.File); ok {
		fd := int(f.Fd())
		if term.IsTerminal(fd) {
			b, err := term.ReadPassword(fd)
			fmt.Fprintln(out)
			if err != nil {
				return "", err
			}
			return strings.TrimSpace(string(b)), nil
		}
	}
	sc := bufio.NewScanner(in)
	if !sc.Scan() {
		if err := sc.Err(); err != nil {
			return "", err
		}
		return "", fmt.Errorf("no input")
	}
	return strings.TrimSpace(sc.Text()), nil
}
