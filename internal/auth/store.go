// Package auth manages vendor credentials (OAuth tokens and API keys)
// stored under ~/.config/harnix/auth.json with restrictive permissions.
package auth

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"sync"
	"time"

	"github.com/Cole-Z/harnix/internal/secrets"
)

const (
	dirPerm  = 0o700
	filePerm = 0o600
)

// Credential is one provider entry in the auth store.
type Credential struct {
	Provider     string    `json:"provider"`
	APIKey       string    `json:"api_key,omitempty"`
	AccessToken  string    `json:"access_token,omitempty"`
	RefreshToken string    `json:"refresh_token,omitempty"`
	TokenType    string    `json:"token_type,omitempty"`
	Expiry       time.Time `json:"expiry,omitempty"`
	BaseURL      string    `json:"base_url,omitempty"`
	ClientID     string    `json:"client_id,omitempty"`
	Method       string    `json:"method,omitempty"` // api_key | oauth | device | adc
	UpdatedAt    time.Time `json:"updated_at"`
}

// Store is the on-disk credential file.
type Store struct {
	Version     int                   `json:"version"`
	Credentials map[string]Credential `json:"credentials"`
}

var (
	storeMu      sync.Mutex
	pathOverride string
)

// SetPathOverride forces the auth.json path (tests).
func SetPathOverride(p string) {
	storeMu.Lock()
	defer storeMu.Unlock()
	pathOverride = p
}

// Dir returns ~/.config/harnix (or $XDG_CONFIG_HOME/harnix, or override parent).
// The path is ~/.config/harnix on every OS so the documented location stays stable.
func Dir() (string, error) {
	storeMu.Lock()
	defer storeMu.Unlock()
	if pathOverride != "" {
		return filepath.Dir(pathOverride), nil
	}
	if xdg := os.Getenv("XDG_CONFIG_HOME"); xdg != "" {
		return filepath.Join(xdg, "harnix"), nil
	}
	home, err := os.UserHomeDir()
	if err != nil {
		return "", err
	}
	return filepath.Join(home, ".config", "harnix"), nil
}

// Path returns the auth.json absolute path.
func Path() (string, error) {
	storeMu.Lock()
	ov := pathOverride
	storeMu.Unlock()
	if ov != "" {
		return ov, nil
	}
	dir, err := Dir()
	if err != nil {
		return "", err
	}
	return filepath.Join(dir, "auth.json"), nil
}

// Load reads auth.json (empty store if missing).
func Load() (*Store, error) {
	p, err := Path()
	if err != nil {
		return nil, err
	}
	data, err := os.ReadFile(p)
	if err != nil {
		if os.IsNotExist(err) {
			return &Store{Version: 1, Credentials: map[string]Credential{}}, nil
		}
		return nil, err
	}
	var s Store
	if err := json.Unmarshal(data, &s); err != nil {
		return nil, fmt.Errorf("parse auth store: %w", err)
	}
	if s.Credentials == nil {
		s.Credentials = map[string]Credential{}
	}
	if s.Version == 0 {
		s.Version = 1
	}
	return &s, nil
}

// Save atomically writes auth.json with 0o600 perms into a 0o700 directory.
func Save(s *Store) error {
	if s == nil {
		return fmt.Errorf("nil store")
	}
	if s.Credentials == nil {
		s.Credentials = map[string]Credential{}
	}
	s.Version = 1
	dir, err := Dir()
	if err != nil {
		return err
	}
	if err := os.MkdirAll(dir, dirPerm); err != nil {
		return err
	}
	_ = os.Chmod(dir, dirPerm)
	p, err := Path()
	if err != nil {
		return err
	}
	data, err := json.MarshalIndent(s, "", "  ")
	if err != nil {
		return err
	}
	tmp, err := os.CreateTemp(dir, ".auth-*.tmp")
	if err != nil {
		return err
	}
	name := tmp.Name()
	if _, err := tmp.Write(data); err != nil {
		_ = tmp.Close()
		_ = os.Remove(name)
		return err
	}
	if err := tmp.Chmod(filePerm); err != nil {
		_ = tmp.Close()
		_ = os.Remove(name)
		return err
	}
	if err := tmp.Close(); err != nil {
		_ = os.Remove(name)
		return err
	}
	if err := os.Rename(name, p); err != nil {
		// Windows cannot rename over an existing file.
		if runtime.GOOS == "windows" {
			_ = os.Remove(p)
			err = os.Rename(name, p)
		}
		if err != nil {
			_ = os.Remove(name)
			return err
		}
	}
	return nil
}

// Put upserts a credential and persists.
func Put(c Credential) error {
	c.Provider = NormalizeProvider(c.Provider)
	c.UpdatedAt = time.Now().UTC()
	s, err := Load()
	if err != nil {
		return err
	}
	s.Credentials[c.Provider] = c
	return Save(s)
}

// Get returns a credential by provider name.
func Get(provider string) (Credential, bool, error) {
	s, err := Load()
	if err != nil {
		return Credential{}, false, err
	}
	c, ok := s.Credentials[NormalizeProvider(provider)]
	return c, ok, nil
}

// Delete removes a credential.
func Delete(provider string) error {
	s, err := Load()
	if err != nil {
		return err
	}
	key := NormalizeProvider(provider)
	if _, ok := s.Credentials[key]; !ok {
		return fmt.Errorf("no credentials for %s", key)
	}
	delete(s.Credentials, key)
	return Save(s)
}

// List returns all credentials (secrets intact; callers must redact for display).
func List() ([]Credential, error) {
	s, err := Load()
	if err != nil {
		return nil, err
	}
	out := make([]Credential, 0, len(s.Credentials))
	for _, c := range s.Credentials {
		out = append(out, c)
	}
	return out, nil
}

// RedactCredential returns a display-safe copy.
func RedactCredential(c Credential) Credential {
	cp := c
	if cp.APIKey != "" {
		cp.APIKey = secrets.MaskEnvPlaceholder(cp.APIKey)
		if !strings.HasPrefix(cp.APIKey, "${") {
			cp.APIKey = "[REDACTED]"
		}
	}
	if cp.AccessToken != "" {
		cp.AccessToken = "[REDACTED]"
	}
	if cp.RefreshToken != "" {
		cp.RefreshToken = "[REDACTED]"
	}
	return cp
}

// NormalizeProvider canonicalizes provider aliases.
func NormalizeProvider(name string) string {
	n := strings.ToLower(strings.TrimSpace(name))
	switch n {
	case "or", "openrouter":
		return "openrouter"
	case "xai", "grok":
		return "xai"
	case "gemini", "google":
		return "google"
	case "claude", "anthropic":
		return "anthropic"
	case "openai", "oai":
		return "openai"
	default:
		return n
	}
}

// EffectiveAPIKey picks the usable secret from a credential.
func EffectiveAPIKey(c Credential) string {
	if c.APIKey != "" {
		return c.APIKey
	}
	return c.AccessToken
}
