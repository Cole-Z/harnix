package auth

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"strings"
)

// Resolved is the outcome of credential resolution.
type Resolved struct {
	APIKey   string
	BaseURL  string
	Source   string // env | auth_store | adc | none
	Provider string
}

// envKeys maps logical provider -> env var names (first non-empty wins).
var envKeys = map[string][]string{
	"openai":     {"OPENAI_API_KEY"},
	"anthropic":  {"ANTHROPIC_API_KEY"},
	"google":     {"GOOGLE_API_KEY"},
	"openrouter": {"OPENROUTER_API_KEY"},
	"xai":        {"XAI_API_KEY"},
}

// ResolveAPIKey implements precedence: process env → harnix auth store → Google ADC.
// providerName is the harness provider (openai/anthropic/google/mock) or a vendor alias
// (openrouter/xai). baseURL hint selects openrouter/xai when provider is openai.
func ResolveAPIKey(providerName, baseURL, existing string) Resolved {
	prov := NormalizeProvider(providerName)
	if strings.Contains(strings.ToLower(baseURL), "openrouter.ai") {
		prov = "openrouter"
	} else if strings.Contains(strings.ToLower(baseURL), "api.x.ai") {
		prov = "xai"
	}

	// Explicit non-placeholder key already on config wins (after ExpandEnv).
	if existing != "" && !strings.HasPrefix(existing, "${") {
		return Resolved{APIKey: existing, BaseURL: baseURL, Source: "config", Provider: prov}
	}

	if keys, ok := envKeys[prov]; ok {
		for _, k := range keys {
			if v := os.Getenv(k); v != "" {
				return Resolved{APIKey: v, BaseURL: baseURL, Source: "env:" + k, Provider: prov}
			}
		}
	}
	// openai also accepts openrouter/xai env when base URL matches those vendors —
	// already handled via prov rewrite above.

	if c, ok, err := Get(prov); err == nil && ok {
		if key := EffectiveAPIKey(c); key != "" {
			b := baseURL
			if b == "" && c.BaseURL != "" {
				b = c.BaseURL
			}
			return Resolved{APIKey: key, BaseURL: b, Source: "auth_store", Provider: prov}
		}
	}

	if prov == "google" {
		if key, src, err := readGoogleADC(); err == nil && key != "" {
			return Resolved{APIKey: key, BaseURL: baseURL, Source: src, Provider: "google"}
		}
	}

	return Resolved{BaseURL: baseURL, Source: "none", Provider: prov}
}

// ApplyResolved fills cfg fields when missing.
func ApplyResolved(providerName, baseURL, apiKey string) (key, url, source string) {
	r := ResolveAPIKey(providerName, baseURL, apiKey)
	return r.APIKey, r.BaseURL, r.Source
}

type adcFile struct {
	Type         string `json:"type"`
	ClientID     string `json:"client_id"`
	ClientSecret string `json:"client_secret"`
	RefreshToken string `json:"refresh_token"`
	QuotaProject string `json:"quota_project_id"`
}

func readGoogleADC() (string, string, error) {
	paths := adcCandidatePaths()
	for _, p := range paths {
		data, err := os.ReadFile(p)
		if err != nil {
			continue
		}
		var adc adcFile
		if err := json.Unmarshal(data, &adc); err != nil {
			continue
		}
		// ADC itself is not an API key — detect presence and surface a marker so
		// callers know ADC is available. For Gemini API we still prefer API keys;
		// store refresh token as AccessToken for OAuth reuse when logged via Google.
		if adc.RefreshToken != "" {
			// Prefer an already-stored google credential that was exchanged.
			if c, ok, _ := Get("google"); ok && EffectiveAPIKey(c) != "" {
				return EffectiveAPIKey(c), "adc+auth_store", nil
			}
			return "", "adc:" + p, fmt.Errorf("google ADC present at %s but no API key; run: harnix auth login google", p)
		}
	}
	return "", "", fmt.Errorf("no google ADC")
}

// ADCPath returns the first existing Application Default Credentials path.
func ADCPath() (string, bool) {
	for _, p := range adcCandidatePaths() {
		if _, err := os.Stat(p); err == nil {
			return p, true
		}
	}
	return "", false
}

func adcCandidatePaths() []string {
	var out []string
	if v := os.Getenv("GOOGLE_APPLICATION_CREDENTIALS"); v != "" {
		out = append(out, v)
	}
	if home, err := os.UserHomeDir(); err == nil {
		out = append(out, filepath.Join(home, ".config", "gcloud", "application_default_credentials.json"))
		// Windows Cloud SDK default
		out = append(out, filepath.Join(home, "AppData", "Roaming", "gcloud", "application_default_credentials.json"))
	}
	return out
}
