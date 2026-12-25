package config

import (
	"os"
	"path/filepath"
	"testing"
)

func TestExpandEnv(t *testing.T) {
	t.Setenv("HARNIX_TEST_KEY", "secret123")
	got := ExpandEnv("key=${HARNIX_TEST_KEY} empty=${MISSING_VAR_XYZ}")
	if got != "key=secret123 empty=" {
		t.Fatalf("ExpandEnv = %q", got)
	}
}

func TestLoadAndValidate(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "harnix.yaml")
	cfg := Default()
	cfg.Provider.Name = "mock"
	cfg.Model = "mock-demo"
	if err := cfg.Write(path); err != nil {
		t.Fatal(err)
	}
	loaded, err := Load(path)
	if err != nil {
		t.Fatal(err)
	}
	if loaded.Provider.Name != "mock" {
		t.Fatalf("provider = %s", loaded.Provider.Name)
	}
}

func TestValidateRejectsUnknownProvider(t *testing.T) {
	cfg := Default()
	cfg.Provider.Name = "bogus"
	if err := cfg.Validate(); err == nil {
		t.Fatal("expected error")
	}
}

func TestDetectProviderEnv(t *testing.T) {
	t.Setenv("OPENAI_API_KEY", "")
	t.Setenv("ANTHROPIC_API_KEY", "")
	t.Setenv("GOOGLE_API_KEY", "")
	t.Setenv("OPENROUTER_API_KEY", "")
	t.Setenv("XAI_API_KEY", "")
	d := DetectProviderEnv()
	if d.Name != "mock" || d.Model != "mock-demo" {
		t.Fatalf("expected mock fallback, got %+v", d)
	}
	t.Setenv("OPENROUTER_API_KEY", "sk-or")
	d = DetectProviderEnv()
	if d.Name != "openai" || d.BaseURL != "https://openrouter.ai/api/v1" || d.Model == "gpt-4o-mini" {
		t.Fatalf("openrouter misdetected: %+v", d)
	}
	t.Setenv("OPENROUTER_API_KEY", "")
	t.Setenv("XAI_API_KEY", "xai")
	d = DetectProviderEnv()
	if d.BaseURL != "https://api.x.ai/v1" {
		t.Fatalf("xai base: %+v", d)
	}
}

func TestWriteMasksSecrets(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "harnix.yaml")
	cfg := Default()
	cfg.Provider.Name = "mock"
	cfg.Model = "mock-demo"
	cfg.Provider.APIKey = "sk-live-supersecret"
	if err := cfg.Write(path); err != nil {
		t.Fatal(err)
	}
	data, _ := os.ReadFile(path)
	if string(data) != "" && contains(string(data), "sk-live-supersecret") {
		t.Fatalf("secret persisted: %s", data)
	}
}

func contains(s, sub string) bool {
	return len(s) >= len(sub) && (s == sub || len(sub) == 0 || (len(s) > 0 && (func() bool {
		for i := 0; i+len(sub) <= len(s); i++ {
			if s[i:i+len(sub)] == sub {
				return true
			}
		}
		return false
	})()))
}
