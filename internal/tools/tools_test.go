package tools

import (
	"context"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"

	"github.com/Cole-Z/harnix/internal/config"
	"github.com/Cole-Z/harnix/internal/provider"
)

func TestBackpressureSpill(t *testing.T) {
	dir := t.TempDir()
	blob := filepath.Join(dir, "blobs")
	big := bytesRepeat('x', 10000)
	res := ApplyBackpressure(blob, big, 4096)
	if !res.Spilled {
		t.Fatal("expected spill")
	}
	if res.RawBytes != 10000 {
		t.Fatalf("raw=%d", res.RawBytes)
	}
	if res.ContextBytes >= res.RawBytes {
		t.Fatalf("context should be smaller: %d >= %d", res.ContextBytes, res.RawBytes)
	}
	if res.BlobPath == "" {
		t.Fatal("missing blob path")
	}
	data, err := os.ReadFile(res.BlobPath)
	if err != nil {
		t.Fatal(err)
	}
	if len(data) != 10000 {
		t.Fatalf("blob len=%d", len(data))
	}
	if !strings.Contains(res.Output, "backpressure") {
		t.Fatalf("preview=%q", res.Output)
	}
}

func TestBackpressureNoSpill(t *testing.T) {
	dir := t.TempDir()
	res := ApplyBackpressure(filepath.Join(dir, "blobs"), []byte("hi"), 4096)
	if res.Spilled || res.Output != "hi" {
		t.Fatalf("%+v", res)
	}
}

func TestPowerShellGuard(t *testing.T) {
	if runtime.GOOS != "windows" {
		// Force-test the detection logic by calling with known patterns via internal check.
		// On non-Windows GuardPowerShell is a no-op; test the pattern list directly.
		for _, cmd := range []string{`echo hi && echo bye`, `cat <<EOF\nhi\nEOF`, `$(whoami)`} {
			if !containsBashism(cmd) {
				t.Fatalf("expected bashism in %q", cmd)
			}
		}
		return
	}
	if err := GuardPowerShell(`echo hi && echo bye`); err == nil {
		t.Fatal("expected guard error")
	}
	if err := GuardPowerShell(`Write-Host "ok"`); err != nil {
		t.Fatal(err)
	}
}

func containsBashism(command string) bool {
	for _, b := range powershellBashisms {
		if strings.Contains(command, b) {
			return true
		}
	}
	if strings.Contains(command, "<<") {
		return true
	}
	return false
}

func TestReadPatchSearch(t *testing.T) {
	dir := t.TempDir()
	blob := filepath.Join(dir, "blobs")
	_ = os.WriteFile(filepath.Join(dir, "hello.txt"), []byte("hello world\n"), 0o644)
	r := NewRegistry(dir, blob, config.ToolPolicy{Allow: []string{"*"}})

	res, err := r.Read(context.Background(), "hello.txt")
	if err != nil || !strings.Contains(res.Output, "hello") {
		t.Fatalf("%+v %v", res, err)
	}

	res, err = r.Patch(context.Background(), map[string]any{
		"path": "hello.txt",
		"patch": "<<<OLD\nhello world\n===\n>>>NEW\nhello harnix\n",
	})
	if err != nil {
		t.Fatal(err)
	}
	data, _ := os.ReadFile(filepath.Join(dir, "hello.txt"))
	if !strings.Contains(string(data), "harnix") {
		t.Fatalf("patch failed: %s", data)
	}

	res, err = r.Search(context.Background(), "harnix", ".")
	if err != nil || !strings.Contains(res.Output, "hello.txt") {
		t.Fatalf("%+v %v", res, err)
	}
}

func TestPolicyDeny(t *testing.T) {
	r := NewRegistry(".", ".", config.ToolPolicy{Deny: []string{"shell"}, Allow: []string{"*"}})
	res := r.Execute(context.Background(), provider.ToolCall{Name: "shell", Arguments: `{"command":"echo hi"}`})
	if res.Error == "" || !strings.Contains(res.Error, "denied") {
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
