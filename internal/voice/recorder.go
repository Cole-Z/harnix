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
	"path/filepath"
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
// preferred may be "auto", "sox", "ffmpeg", "arecord", or "mock".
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
	switch runtime.GOOS {
	case "windows":
		return []RecorderBackend{ffmpeg, sox, soxAlt}
	case "darwin":
		return []RecorderBackend{sox, soxAlt, ffmpeg}
	default:
		return []RecorderBackend{sox, soxAlt, arecord, ffmpeg}
	}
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
	path := filepath.Join(dir, fmt.Sprintf("harnix-voice-%d.wav", time.Now().UnixNano()))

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

	args := opts.Backend.Args(path)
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

	// Signal stop — Interrupt then Kill (Windows has no graceful Interrupt for console children).
	done := make(chan error, 1)
	go func() { done <- cmd.Wait() }()
	if runtime.GOOS == "windows" {
		_ = cmd.Process.Kill()
	} else {
		_ = cmd.Process.Signal(os.Interrupt)
	}
	select {
	case <-done:
	case <-time.After(1500 * time.Millisecond):
		_ = cmd.Process.Kill()
		<-done
	}
	fmt.Fprintln(out, "⏹  stopped")
	if st, err := os.Stat(path); err != nil || st.Size() == 0 {
		return "", fmt.Errorf("recording produced no audio (is a microphone available?)")
	}
	return path, nil
}

func waitEnterOrTimeout(ctx context.Context, in io.Reader, maxSecs int) error {
	enter := make(chan struct{}, 1)
	go func() {
		sc := bufio.NewScanner(in)
		_ = sc.Scan()
		enter <- struct{}{}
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
