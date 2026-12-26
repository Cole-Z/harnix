package subcli

import (
	"context"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
)

func TestLookupSpec(t *testing.T) {
	for _, id := range []string{"claude", "claude-code", "codex", "gemini", "gemini-cli", "opencode", "chatgpt"} {
		if _, ok := LookupSpec(id); !ok {
			t.Fatalf("expected lookup %q", id)
		}
	}
	if _, ok := LookupSpec("nope"); ok {
		t.Fatal("unexpected")
	}
	if !IsSubscription("claude") || IsSubscription("openai") {
		t.Fatal("IsSubscription mismatch")
	}
}

func TestBuildRunArgvNoShellInterpolation(t *testing.T) {
	dir := t.TempDir()
	bin := filepath.Join(dir, "claude")
	if runtime.GOOS == "windows" {
		bin += ".exe"
	}
	if err := os.WriteFile(bin, []byte("#!/bin/sh\n"), 0o755); err != nil {
		t.Fatal(err)
	}
	t.Setenv("PATH", dir+string(os.PathListSeparator)+os.Getenv("PATH"))

	evil := `hello"; rm -rf /; echo "`
	argv, err := BuildRunArgv(RunOpts{
		ID: IDClaude, Prompt: evil, Trust: TrustTrusted,
	})
	if err != nil {
		t.Fatal(err)
	}
	if len(argv) < 3 {
		t.Fatalf("short argv: %#v", argv)
	}
	// Prompt must be a single argv element — never joined into a shell string.
	found := false
	for _, a := range argv {
		if a == evil {
			found = true
			break
		}
	}
	if !found {
		t.Fatalf("prompt not passed as discrete argv: %#v", argv)
	}
	joined := strings.Join(argv, " ")
	if strings.Contains(joined, "rm -rf") && argv[2] != evil {
		t.Fatal("shell metacharacters leaked outside prompt argv")
	}
}

func TestBuildRunArgvUntrustedRefused(t *testing.T) {
	_, err := BuildRunArgv(RunOpts{ID: IDCodex, Prompt: "hi", Trust: TrustUntrusted})
	if err == nil {
		t.Fatal("expected untrusted error")
	}
}

func TestBuildRunArgvReadOnlySandbox(t *testing.T) {
	dir := t.TempDir()
	bin := filepath.Join(dir, "codex")
	if runtime.GOOS == "windows" {
		bin += ".exe"
	}
	if err := os.WriteFile(bin, []byte("#!/bin/sh\n"), 0o755); err != nil {
		t.Fatal(err)
	}
	t.Setenv("PATH", dir+string(os.PathListSeparator)+os.Getenv("PATH"))

	argv, err := BuildRunArgv(RunOpts{
		ID: IDCodex, Prompt: "list files", Trust: TrustReadOnly, WorkDir: dir,
	})
	if err != nil {
		t.Fatal(err)
	}
	joined := strings.Join(argv, " ")
	if !strings.Contains(joined, "read-only") {
		t.Fatalf("expected read-only sandbox: %#v", argv)
	}
	if strings.Contains(joined, "workspace-write") {
		t.Fatal("read-only must not request workspace-write")
	}
}

func TestBuildRunArgvClaudeContinue(t *testing.T) {
	dir := t.TempDir()
	bin := filepath.Join(dir, "claude")
	if runtime.GOOS == "windows" {
		bin += ".exe"
	}
	if err := os.WriteFile(bin, []byte("#!/bin/sh\n"), 0o755); err != nil {
		t.Fatal(err)
	}
	t.Setenv("PATH", dir+string(os.PathListSeparator)+os.Getenv("PATH"))

	argv, err := BuildRunArgv(RunOpts{
		ID: IDClaude, Prompt: "follow up", Trust: TrustTrusted, Continue: true,
	})
	if err != nil {
		t.Fatal(err)
	}
	hasContinue := false
	for _, a := range argv {
		if a == "--continue" {
			hasContinue = true
		}
	}
	if !hasContinue {
		t.Fatalf("expected --continue: %#v", argv)
	}
}

func TestProbeMissing(t *testing.T) {
	t.Setenv("PATH", t.TempDir())
	st := Probe(context.Background(), IDGemini)
	if st.Installed {
		t.Fatal("should not be installed")
	}
	if st.InstallCmd == "" {
		t.Fatal("expected install cmd")
	}
}

func TestLoginArgv(t *testing.T) {
	dir := t.TempDir()
	bin := filepath.Join(dir, "codex")
	if runtime.GOOS == "windows" {
		bin += ".exe"
	}
	if err := os.WriteFile(bin, []byte("#!/bin/sh\n"), 0o755); err != nil {
		t.Fatal(err)
	}
	t.Setenv("PATH", dir+string(os.PathListSeparator)+os.Getenv("PATH"))
	argv, err := LoginArgv(IDCodex)
	if err != nil {
		t.Fatal(err)
	}
	if len(argv) < 2 || argv[1] != "login" {
		t.Fatalf("unexpected login argv: %#v", argv)
	}
}

func TestLookPathRejectsTraversal(t *testing.T) {
	if _, err := LookPath("../claude"); err == nil {
		t.Fatal("expected reject")
	}
	if _, err := LookPath("/usr/bin/claude"); err == nil {
		t.Fatal("expected reject absolute")
	}
}
