package cli

import (
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"testing"
)

func buildHarnix(t *testing.T) string {
	t.Helper()
	dir := t.TempDir()
	bin := filepath.Join(dir, "harnix")
	if runtime.GOOS == "windows" {
		bin += ".exe"
	}
	cmd := exec.Command("go", "build", "-o", bin, "github.com/Cole-Z/harnix/cmd/harnix")
	cmd.Env = append(os.Environ(), "CGO_ENABLED=0")
	if out, err := cmd.CombinedOutput(); err != nil {
		t.Fatalf("build: %v\n%s", err, out)
	}
	return bin
}

func runBin(t *testing.T, bin, dir string, args ...string) (int, string) {
	t.Helper()
	cmd := exec.Command(bin, args...)
	cmd.Dir = dir
	cmd.Env = append(os.Environ(), "HARNIX_VOICE_MOCK=1")
	out, err := cmd.CombinedOutput()
	code := 0
	if err != nil {
		if ee, ok := err.(*exec.ExitError); ok {
			code = ee.ExitCode()
		} else {
			t.Fatalf("run %v: %v\n%s", args, err, out)
		}
	}
	return code, string(out)
}

func TestBinaryExitCodes(t *testing.T) {
	bin := buildHarnix(t)
	dir := t.TempDir()
	for _, k := range []string{"OPENAI_API_KEY", "ANTHROPIC_API_KEY", "GOOGLE_API_KEY", "OPENROUTER_API_KEY", "XAI_API_KEY"} {
		t.Setenv(k, "")
	}

	if code, out := runBin(t, bin, dir, "run", "--mock", "--no-tui", "Summarize this repository"); code != 0 {
		t.Fatalf("mock run exit=%d\n%s", code, out)
	}
	if code, _ := runBin(t, bin, dir, "run", "--no-tui"); code == 0 {
		t.Fatal("missing prompt should fail")
	}
	if code, out := runBin(t, bin, dir, "run", "--provider", "openai", "--no-tui", "hi"); code != 2 {
		t.Fatalf("missing key exit=%d want 2\n%s", code, out)
	}

	cfg := "version: \"1\"\nprovider:\n  name: mock\nmodel: mock-demo\nbudgets:\n  max_steps: 1\n  max_tokens: 128000\n  max_cost_usd: 1\n  max_wall_s: 60\ntools:\n  allow: [read, search, shell, patch]\n"
	if err := os.WriteFile(filepath.Join(dir, "harnix.yaml"), []byte(cfg), 0o600); err != nil {
		t.Fatal(err)
	}
	if code, out := runBin(t, bin, dir, "run", "--mock", "--no-tui", "budget"); code != 3 {
		t.Fatalf("budget exit=%d want 3\n%s", code, out)
	}
}
