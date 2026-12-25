package tools

import (
	"context"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
	"time"

	"github.com/Cole-Z/harnix/internal/config"
	"github.com/Cole-Z/harnix/internal/provider"
)

func TestReadFileSizeCap(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "big.bin")
	f, err := os.Create(path)
	if err != nil {
		t.Fatal(err)
	}
	if err := f.Truncate((10 << 20) + 1); err != nil {
		t.Fatal(err)
	}
	_ = f.Close()
	reg := NewRegistry(dir, filepath.Join(dir, "blobs"), config.ToolPolicy{Allow: []string{"read"}})
	res := reg.Execute(context.Background(), provider.ToolCall{Name: "read", Arguments: `{"path":"big.bin"}`})
	if res.Error == "" || !strings.Contains(res.Error, "10 MiB") {
		t.Fatalf("%+v", res)
	}
}

func TestBackpressureSpill(t *testing.T) {
	dir := t.TempDir()
	blob := filepath.Join(dir, "blobs")
	big := bytesRepeat('x', 10000)
	res := ApplyBackpressure(blob, big, 4096)
	if !res.Spilled {
		t.Fatal("expected spill")
	}
	if res.RawBytes != 10000 || res.ContextBytes >= res.RawBytes {
		t.Fatalf("%+v", res)
	}
	if _, err := os.ReadFile(res.BlobPath); err != nil {
		t.Fatal(err)
	}
}

func TestPowerShellGuardUnit(t *testing.T) {
	// Runs on all OSes — unit test the detector itself.
	cases := []struct {
		cmd string
		bad bool
	}{
		{`echo hi && echo bye`, true},
		{`echo hi || echo bye`, true},
		{"cat <<EOF\nhi\nEOF", true},
		{`Write-Host "ok"`, false},
		{`$(Get-Date)`, false},     // valid PowerShell subexpression
		{"Write-Output `n", false}, // backtick escape OK
		{`Get-ChildItem; Get-Date`, false},
	}
	for _, c := range cases {
		err := GuardPowerShell(c.cmd)
		if c.bad && err == nil {
			t.Fatalf("expected error for %q", c.cmd)
		}
		if !c.bad && err != nil {
			t.Fatalf("unexpected error for %q: %v", c.cmd, err)
		}
	}
	// On non-Windows Shell() skips guard; on Windows it enforces.
	if runtime.GOOS == "windows" {
		r := NewRegistry(t.TempDir(), t.TempDir(), config.ToolPolicy{})
		if _, err := r.Shell(context.Background(), `echo a && echo b`); err == nil {
			t.Fatal("expected windows guard")
		}
	}
}

func TestDotDotFilenameAllowed(t *testing.T) {
	dir := t.TempDir()
	blob := filepath.Join(dir, "blobs")
	name := "..foo.txt"
	if err := os.WriteFile(filepath.Join(dir, name), []byte("inside"), 0o600); err != nil {
		t.Fatal(err)
	}
	r := NewRegistry(dir, blob, config.ToolPolicy{})
	res, err := r.Read(context.Background(), name)
	if err != nil || !strings.Contains(res.Output, "inside") {
		t.Fatalf("%+v %v", res, err)
	}
}

func TestSymlinkEscapeBlocked(t *testing.T) {
	dir := t.TempDir()
	outside := t.TempDir()
	secret := filepath.Join(outside, "secret.txt")
	_ = os.WriteFile(secret, []byte("TOPSECRET"), 0o600)
	link := filepath.Join(dir, "leak")
	if err := os.Symlink(secret, link); err != nil {
		t.Skip("symlink not supported:", err)
	}
	r := NewRegistry(dir, filepath.Join(dir, "blobs"), config.ToolPolicy{})
	res, err := r.Read(context.Background(), "leak")
	if err == nil && strings.Contains(res.Output, "TOPSECRET") {
		t.Fatal("symlink escape allowed")
	}
}

func TestUnifiedDiffMultiHunk(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "f.txt")
	_ = os.WriteFile(path, []byte("a\nb\nc\nd\ne\n"), 0o600)
	r := NewRegistry(dir, filepath.Join(dir, "blobs"), config.ToolPolicy{})
	patch := "@@ -1,2 +1,2 @@\n-a\n+A\n b\n@@ -4,2 +4,2 @@\n d\n-e\n+E\n"
	res, err := r.Patch(context.Background(), map[string]any{"path": "f.txt", "patch": patch})
	if err != nil {
		t.Fatal(err, res)
	}
	data, _ := os.ReadFile(path)
	if string(data) != "A\nb\nc\nd\nE\n" {
		t.Fatalf("got %q", data)
	}
}

func TestCreateFailsWithoutOverwrite(t *testing.T) {
	dir := t.TempDir()
	_ = os.WriteFile(filepath.Join(dir, "x.txt"), []byte("old"), 0o600)
	r := NewRegistry(dir, filepath.Join(dir, "blobs"), config.ToolPolicy{})
	_, err := r.Patch(context.Background(), map[string]any{"path": "x.txt", "create": true, "content": "new"})
	if err == nil {
		t.Fatal("expected exists error")
	}
}

func TestShellTimeoutKills(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("timeout tree test focused on unix sleep")
	}
	dir := t.TempDir()
	r := NewRegistry(dir, filepath.Join(dir, "blobs"), config.ToolPolicy{})
	ctx, cancel := context.WithTimeout(context.Background(), 200*time.Millisecond)
	defer cancel()
	start := time.Now()
	_, err := r.Shell(ctx, "sleep 30")
	if err == nil {
		t.Fatal("expected timeout")
	}
	if time.Since(start) > 5*time.Second {
		t.Fatalf("took too long: %s", time.Since(start))
	}
}

func TestBoundedWriter(t *testing.T) {
	w := NewBoundedWriter(100)
	_, _ = w.Write(bytesRepeat('a', 200))
	if !w.Truncated() || len(w.Bytes()) > 100 {
		t.Fatalf("%d truncated=%v", len(w.Bytes()), w.Truncated())
	}
}

func TestPolicyAskRequiresYes(t *testing.T) {
	r := NewRegistry(".", ".", config.ToolPolicy{Ask: []string{"shell"}, Allow: []string{"*"}})
	res := r.Execute(context.Background(), provider.ToolCall{Name: "shell", Arguments: `{"command":"echo hi"}`})
	if res.Error == "" || !strings.Contains(res.Error, "--yes") {
		t.Fatalf("%+v", res)
	}
	r.AutoYes = true
	res = r.Execute(context.Background(), provider.ToolCall{Name: "shell", Arguments: `{"command":"echo hi"}`})
	if res.Error != "" && strings.Contains(res.Error, "--yes") {
		t.Fatalf("%+v", res)
	}
}

func TestShellEcho(t *testing.T) {
	dir := t.TempDir()
	r := NewRegistry(dir, filepath.Join(dir, "blobs"), config.ToolPolicy{})
	cmd := "echo harnix-ok"
	if runtime.GOOS == "windows" {
		cmd = `Write-Output harnix-ok`
	}
	res, err := r.Shell(context.Background(), cmd)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(res.Output, "harnix-ok") {
		t.Fatalf("output=%q", res.Output)
	}
}

func bytesRepeat(b byte, n int) []byte {
	out := make([]byte, n)
	for i := range out {
		out[i] = b
	}
	return out
}
