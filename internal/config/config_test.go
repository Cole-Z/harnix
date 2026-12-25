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
	os.Unsetenv("OPENAI_API_KEY")
	os.Unsetenv("ANTHROPIC_API_KEY")
	os.Unsetenv("GOOGLE_API_KEY")
	os.Unsetenv("OPENROUTER_API_KEY")
	os.Unsetenv("XAI_API_KEY")
	name, _, model := DetectProviderEnv()
	if name != "mock" || model != "mock-demo" {
		t.Fatalf("expected mock fallback, got %s/%s", name, model)
	}
	t.Setenv("ANTHROPIC_API_KEY", "sk-ant")
	name, env, model := DetectProviderEnv()
	if name != "anthropic" || env != "ANTHROPIC_API_KEY" {
		t.Fatalf("got %s/%s/%s", name, env, model)
	}
}
