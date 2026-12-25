// Package voice provides cross-platform dictation capture and speech-to-text
// without CGO — it shells out to OS-native recorder CLIs and STT endpoints.
package voice

import (
	"bufio"
	"context"
	"fmt"
	"io"
	"os"
	"os/exec"
	"runtime"
	"strings"
	"time"
)

// RecorderBackend describes a detected audio capture tool.
type RecorderBackend struct {
	Name    string // sox | ffmpeg | arecord | mock
	Command string
	Args    func(outWav string) []string
}

// DetectRecorder finds an available OS-native recorder CLI.
// preferred may be "auto", "sox", "ffmpeg", "arecord", "windows", or "mock".
func DetectRecorder(preferred string) (RecorderBackend, error) {
	preferred = strings.ToLower(strings.TrimSpace(preferred))
	if preferred == "" {
		preferred = "auto"
	}
	if preferred == "mock" {
		return mockBackend(), nil
	}
	candidates := recorderCandidates()
	if preferred != "auto" {
		filtered := candidates[:0]
		for _, c := range candidates {
			if c.Name == preferred {
				filtered = append(filtered, c)
			}
		}
		candidates = filtered
	}
	for _, c := range candidates {
		if _, err := exec.LookPath(c.Command); err == nil {
			return c, nil
		}
	}
	if preferred == "auto" {
		return RecorderBackend{}, fmt.Errorf("no audio recorder found (install sox, ffmpeg, or arecord); or use --voice-file / --mock")
	}
	return RecorderBackend{}, fmt.Errorf("recorder %q not found on PATH", preferred)
}

func mockBackend() RecorderBackend {
	return RecorderBackend{
		Name:    "mock",
		Command: "",
		Args:    func(string) []string { return nil },
	}
}

func recorderCandidates() []RecorderBackend {
	sox := RecorderBackend{
		Name: "sox", Command: "rec",
		Args: func(out string) []string {
			return []string{"-q", "-r", "16000", "-c", "1", "-b", "16", out}
		},
	}
	// Some installs expose `sox` but not `rec`.
	soxAlt := RecorderBackend{
		Name: "sox", Command: "sox",
		Args: func(out string) []string {
			return []string{"-q", "-d", "-r", "16000", "-c", "1", "-b", "16", out}
		},
	}
	ffmpeg := RecorderBackend{
		Name: "ffmpeg", Command: "ffmpeg",
		Args: func(out string) []string {
			args := []string{"-y", "-hide_banner", "-loglevel", "error"}
			switch runtime.GOOS {
			case "darwin":
				args = append(args, "-f", "avfoundation", "-i", ":0")
			case "windows":
				args = append(args, "-f", "dshow", "-i", "audio=default")
			default:
				args = append(args, "-f", "alsa", "-i", "default")
			}
			args = append(args, "-ac", "1", "-ar", "16000", out)
			return args
		},
	}
	arecord := RecorderBackend{
		Name: "arecord", Command: "arecord",
		Args: func(out string) []string {
			return []string{"-q", "-f", "S16_LE", "-r", "16000", "-c", "1", out}
		},
	}
	winNative := windowsNativeBackend()
	switch runtime.GOOS {
	case "windows":
		return []RecorderBackend{ffmpeg, sox, soxAlt, winNative}
	case "darwin":
		return []RecorderBackend{sox, soxAlt, ffmpeg}
	default:
		return []RecorderBackend{sox, soxAlt, arecord, ffmpeg}
	}
}

// windowsNativeBackend records via PowerShell + WinMM MCI (no extra install).
func windowsNativeBackend() RecorderBackend {
	cmd := "powershell"
	if runtime.GOOS == "windows" {
		if _, err := exec.LookPath("powershell"); err != nil {
			if _, err2 := exec.LookPath("pwsh"); err2 == nil {
				cmd = "pwsh"
			}
		}
	}
	return RecorderBackend{
		Name:    "windows",
		Command: cmd,
		Args: func(out string) []string {
			// Args are completed in Record() with the stop-file path.
			return []string{"-NoProfile", "-NonInteractive", "-Command", windowsRecordScript(out, out+".stop")}
		},
	}
}

func windowsRecordScript(outWav, stopFile string) string {
	// Escape single quotes for PowerShell single-quoted strings.
	esc := func(s string) string { return strings.ReplaceAll(s, "'", "''") }
	return fmt.Sprintf(`
$ErrorActionPreference = 'Stop'
Add-Type -TypeDefinition @"
using System.Runtime.InteropServices;
using System.Text;
public static class HarnixMci {
  [DllImport("winmm.dll", CharSet=CharSet.Auto)]
  public static extern int mciSendString(string lpstrCommand, StringBuilder lpstrReturnString, int uReturnLength, System.IntPtr hwndCallback);
}
"@
[void][HarnixMci]::mciSendString('open new type waveaudio alias harnixrec', $null, 0, [IntPtr]::Zero)
[void][HarnixMci]::mciSendString('set harnixrec bitspersample 16 channels 1 samplespersec 16000', $null, 0, [IntPtr]::Zero)
[void][HarnixMci]::mciSendString('record harnixrec', $null, 0, [IntPtr]::Zero)
while (-not (Test-Path -LiteralPath '%s')) { Start-Sleep -Milliseconds 80 }
[void][HarnixMci]::mciSendString('stop harnixrec', $null, 0, [IntPtr]::Zero)
[void][HarnixMci]::mciSendString(('save harnixrec "{0}"' -f '%s'), $null, 0, [IntPtr]::Zero)
[void][HarnixMci]::mciSendString('close harnixrec', $null, 0, [IntPtr]::Zero)
`, esc(stopFile), esc(outWav))
}

// RecordOptions configures a capture session.
type RecordOptions struct {
	Backend   RecorderBackend
	OutDir    string
	Stdout    io.Writer
	Stdin     io.Reader
	MaxSecs   int
	StopHint  string
	MockAudio []byte // written when backend is mock
}

// Record captures audio until the user presses Enter (or MaxSecs).
// Returns the path to a WAV (or mock) file.
func Record(ctx context.Context, opts RecordOptions) (string, error) {
	out := opts.Stdout
	if out == nil {
		out = os.Stdout
	}
	in := opts.Stdin
	if in == nil {
		in = os.Stdin
	}
	dir := opts.OutDir
	if dir == "" {
		dir = os.TempDir()
	}
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return "", err
	}
	tmp, err := os.CreateTemp(dir, "harnix-voice-*.wav")
	if err != nil {
		return "", err
	}
	path := tmp.Name()
	_ = tmp.Chmod(0o600)
	_ = tmp.Close()

	if opts.Backend.Name == "mock" || opts.Backend.Command == "" {
		data := opts.MockAudio
		if data == nil {
			data = []byte("RIFF....WAVEmock")
		}
		if err := os.WriteFile(path, data, 0o600); err != nil {
			return "", err
		}
		hint := opts.StopHint
		if hint == "" {
			hint = "Press Enter to stop mock recording…"
		}
		fmt.Fprintln(out, "🎙  mock recorder —", hint)
		_ = waitEnterOrTimeout(ctx, in, opts.MaxSecs)
		fmt.Fprintln(out, "⏹  stopped")
		return path, nil
	}

	stopFile := path + ".stop"
	args := opts.Backend.Args(path)
	if opts.Backend.Name == "windows" {
		args = []string{"-NoProfile", "-NonInteractive", "-Command", windowsRecordScript(path, stopFile)}
	}
	cmd := exec.CommandContext(ctx, opts.Backend.Command, args...)
	cmd.Stderr = io.Discard
	if err := cmd.Start(); err != nil {
		return "", fmt.Errorf("start recorder: %w", err)
	}
	hint := opts.StopHint
	if hint == "" {
		hint = "Recording… press Enter to stop"
	}
	fmt.Fprintf(out, "🎙  %s (%s)\n", hint, opts.Backend.Name)

	_ = waitEnterOrTimeout(ctx, in, opts.MaxSecs)

	done := make(chan error, 1)
	go func() { done <- cmd.Wait() }()
	var waitErr error
	if opts.Backend.Name == "windows" {
		_ = os.WriteFile(stopFile, []byte("stop"), 0o600)
		select {
		case waitErr = <-done:
		case <-time.After(4 * time.Second):
			_ = cmd.Process.Kill()
			waitErr = <-done
		}
		_ = os.Remove(stopFile)
	} else {
		// Signal stop — Interrupt then Kill (Windows ffmpeg has no graceful Interrupt).
		if runtime.GOOS == "windows" {
			_ = cmd.Process.Kill()
		} else {
			_ = cmd.Process.Signal(os.Interrupt)
		}
		select {
		case waitErr = <-done:
		case <-time.After(1500 * time.Millisecond):
			_ = cmd.Process.Kill()
			waitErr = <-done
		}
	}
	fmt.Fprintln(out, "⏹  stopped")
	st, statErr := os.Stat(path)
	if statErr != nil || st.Size() == 0 {
		if waitErr != nil {
			return "", fmt.Errorf("recording failed: %v", waitErr)
		}
		return "", fmt.Errorf("recording produced no audio (is a microphone available?)")
	}
	return path, nil
}

func waitEnterOrTimeout(ctx context.Context, in io.Reader, maxSecs int) error {
	enter := make(chan struct{}, 1)
	done := make(chan struct{})
	defer close(done)
	go func() {
		sc := bufio.NewScanner(in)
		_ = sc.Scan()
		select {
		case enter <- struct{}{}:
		case <-done:
		}
	}()
	var timer <-chan time.Time
	if maxSecs > 0 {
		timer = time.After(time.Duration(maxSecs) * time.Second)
	}
	select {
	case <-ctx.Done():
		return ctx.Err()
	case <-enter:
		return nil
	case <-timer:
		return nil
	}
}

// DoctorReport summarizes recorder readiness for harnix doctor.
func DoctorReport(preferred string) (detail string, err error) {
	b, err := DetectRecorder(preferred)
	if err != nil {
		return "no recorder", err
	}
	return fmt.Sprintf("recorder=%s bin=%s", b.Name, b.Command), nil
}
