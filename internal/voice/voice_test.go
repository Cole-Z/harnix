package voice

import (
	"context"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/Cole-Z/harnix/internal/config"
)

func TestMockDictationVoiceFile(t *testing.T) {
	dir := t.TempDir()
	audio := filepath.Join(dir, "sample.wav")
	if err := os.WriteFile(audio, []byte("RIFF....WAVEdata"), 0o600); err != nil {
		t.Fatal(err)
	}
	text, err := Dictation(context.Background(), config.VoiceConfig{STTProvider: "mock"}, "", audio, true, io.Discard, strings.NewReader("\n"))
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(text, "mock transcript") {
		t.Fatalf("%q", text)
	}
}

func TestMockRecorder(t *testing.T) {
	backend, err := DetectRecorder("mock")
	if err != nil {
		t.Fatal(err)
	}
	path, err := Record(context.Background(), RecordOptions{
		Backend: backend,
		OutDir:  t.TempDir(),
		Stdout:  io.Discard,
		Stdin:   strings.NewReader("\n"),
		MaxSecs: 1,
	})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(path); err != nil {
		t.Fatal(err)
	}
}

func TestOpenAICompatibleSTT(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/v1/audio/transcriptions" {
			http.NotFound(w, r)
			return
		}
		if ah := r.Header.Get("Authorization"); !strings.HasPrefix(ah, "Bearer ") {
			http.Error(w, "auth", http.StatusUnauthorized)
			return
		}
		_ = r.ParseMultipartForm(1 << 20)
		_ = json.NewEncoder(w).Encode(map[string]string{"text": "hello from whisper"})
	}))
	defer srv.Close()

	audio := filepath.Join(t.TempDir(), "a.wav")
	_ = os.WriteFile(audio, []byte("audio-bytes"), 0o600)

	tr, err := Transcribe(context.Background(), TranscribeOptions{
		Config: config.VoiceConfig{
			STTProvider: "openai",
			STTModel:    "whisper-1",
			STTBaseURL:  srv.URL + "/v1",
		},
		APIKey:     "sk-test",
		AudioPath:  audio,
		HTTPClient: srv.Client(),
	})
	if err != nil {
		t.Fatal(err)
	}
	if tr.Text != "hello from whisper" {
		t.Fatalf("%+v", tr)
	}
	if tr.Latency < 0 || tr.Latency > time.Minute {
		t.Fatalf("latency %s", tr.Latency)
	}
}

func TestWindowsNativeScript(t *testing.T) {
	script := windowsRecordScript(`C:\tmp\a.wav`, `C:\tmp\a.wav.stop`)
	if !strings.Contains(script, "winmm.dll") || !strings.Contains(script, "harnixrec") {
		t.Fatalf("script missing WinMM capture: %s", script)
	}
	if !strings.Contains(script, `C:\tmp\a.wav.stop`) {
		t.Fatalf("script missing stop file: %s", script)
	}
}

func TestSTTDoctorMock(t *testing.T) {
	d, err := STTDoctorReport(config.VoiceConfig{STTProvider: "mock"})
	if err != nil || !strings.Contains(d, "mock") {
		t.Fatalf("%s %v", d, err)
	}
}
