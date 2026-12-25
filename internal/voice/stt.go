package voice

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"mime/multipart"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"time"

	"github.com/Cole-Z/harnix/internal/config"
	"github.com/Cole-Z/harnix/internal/secrets"
)

// TranscribeOptions configures speech-to-text.
type TranscribeOptions struct {
	Config     config.VoiceConfig
	APIKey     string
	AudioPath  string
	HTTPClient *http.Client
	MockText   string // used when provider=mock
}

// Transcript is the STT result.
type Transcript struct {
	Text     string `json:"text"`
	Provider string `json:"provider"`
	Model    string `json:"model"`
	Latency  time.Duration
}

// Transcribe runs STT against the configured backend.
func Transcribe(ctx context.Context, opts TranscribeOptions) (*Transcript, error) {
	prov := strings.ToLower(opts.Config.STTProvider)
	if prov == "" {
		prov = "openai"
	}
	model := opts.Config.STTModel
	if model == "" {
		model = "whisper-1"
	}
	start := time.Now()

	switch prov {
	case "mock":
		text := opts.MockText
		if text == "" {
			text = "mock transcript: summarize this repository"
		}
		return &Transcript{Text: text, Provider: "mock", Model: "mock", Latency: time.Since(start)}, nil
	case "local":
		text, err := transcribeLocal(ctx, opts)
		if err != nil {
			return nil, err
		}
		return &Transcript{Text: text, Provider: "local", Model: filepath.Base(opts.Config.LocalWhisperBin), Latency: time.Since(start)}, nil
	case "openai", "":
		text, err := transcribeOpenAI(ctx, opts, model)
		if err != nil {
			return nil, err
		}
		return &Transcript{Text: text, Provider: "openai", Model: model, Latency: time.Since(start)}, nil
	default:
		return nil, fmt.Errorf("unknown stt_provider %q (openai|local|mock)", prov)
	}
}

func transcribeOpenAI(ctx context.Context, opts TranscribeOptions, model string) (string, error) {
	key := opts.APIKey
	if key == "" {
		key = opts.Config.STTAPIKey
	}
	if key == "" {
		key = os.Getenv("OPENAI_API_KEY")
	}
	if key == "" {
		return "", fmt.Errorf("STT API key missing — set voice.stt_api_key, OPENAI_API_KEY, or use voice.stt_provider=mock")
	}
	base := strings.TrimRight(opts.Config.STTBaseURL, "/")
	if base == "" {
		base = "https://api.openai.com/v1"
	}
	endpoint := base + "/audio/transcriptions"

	f, err := os.Open(opts.AudioPath)
	if err != nil {
		return "", err
	}
	defer func() { _ = f.Close() }()

	var body bytes.Buffer
	w := multipart.NewWriter(&body)
	part, err := w.CreateFormFile("file", filepath.Base(opts.AudioPath))
	if err != nil {
		return "", err
	}
	if _, err := io.Copy(part, f); err != nil {
		return "", err
	}
	_ = w.WriteField("model", model)
	if opts.Config.Language != "" {
		_ = w.WriteField("language", opts.Config.Language)
	}
	_ = w.WriteField("response_format", "json")
	if err := w.Close(); err != nil {
		return "", err
	}

	req, err := http.NewRequestWithContext(ctx, http.MethodPost, endpoint, &body)
	if err != nil {
		return "", err
	}
	req.Header.Set("Authorization", "Bearer "+key)
	req.Header.Set("Content-Type", w.FormDataContentType())

	client := opts.HTTPClient
	if client == nil {
		client = &http.Client{Timeout: 120 * time.Second}
	}
	resp, err := client.Do(req)
	if err != nil {
		return "", err
	}
	defer func() { _ = resp.Body.Close() }()
	data, err := io.ReadAll(io.LimitReader(resp.Body, 4<<20))
	if err != nil {
		return "", err
	}
	if resp.StatusCode >= 300 {
		return "", fmt.Errorf("stt HTTP %d: %s", resp.StatusCode, secrets.Redact(truncate(string(data), 300)))
	}
	var parsed struct {
		Text string `json:"text"`
	}
	if err := json.Unmarshal(data, &parsed); err != nil {
		return "", fmt.Errorf("stt decode: %w", err)
	}
	return strings.TrimSpace(parsed.Text), nil
}

func transcribeLocal(ctx context.Context, opts TranscribeOptions) (string, error) {
	bin := opts.Config.LocalWhisperBin
	if bin == "" {
		for _, c := range []string{"whisper-cli", "whisper.cpp", "whisper"} {
			if p, err := exec.LookPath(c); err == nil {
				bin = p
				break
			}
		}
	}
	if bin == "" {
		return "", fmt.Errorf("local whisper binary not found — set voice.local_whisper_bin")
	}
	// whisper.cpp style: whisper-cli -f file -otxt -np
	outTxt := opts.AudioPath + ".txt"
	alt := strings.TrimSuffix(opts.AudioPath, filepath.Ext(opts.AudioPath)) + ".txt"
	defer func() {
		_ = os.Remove(outTxt)
		if alt != outTxt {
			_ = os.Remove(alt)
		}
	}()
	cmd := exec.CommandContext(ctx, bin, "-f", opts.AudioPath, "-otxt", "-np", "-of", strings.TrimSuffix(outTxt, ".txt"))
	if opts.Config.Language != "" {
		cmd.Args = append(cmd.Args, "-l", opts.Config.Language)
	}
	cmd.Stdout = io.Discard
	cmd.Stderr = io.Discard
	if err := cmd.Run(); err != nil {
		// fallback: whisper python CLI style `whisper file --output_format txt`
		cmd2 := exec.CommandContext(ctx, bin, "--output_format", "txt", "--output_dir", filepath.Dir(opts.AudioPath), "--", opts.AudioPath)
		if out, err2 := cmd2.CombinedOutput(); err2 != nil {
			return "", fmt.Errorf("local whisper failed: %v / %v (%s)", err, err2, truncate(string(out), 200))
		}
	}
	data, err := os.ReadFile(outTxt)
	if err != nil {
		// whisper.cpp may write alongside without .wav in name
		data, err = os.ReadFile(alt)
		if err != nil {
			return "", fmt.Errorf("read transcript: %w", err)
		}
	}
	return strings.TrimSpace(string(data)), nil
}

// Dictation runs record → transcribe for CLI --voice.
func Dictation(ctx context.Context, vcfg config.VoiceConfig, apiKey string, voiceFile string, mock bool, stdout io.Writer, stdin io.Reader) (string, error) {
	if mock {
		vcfg.STTProvider = "mock"
		vcfg.Recorder = "mock"
	}
	var audioPath string
	var err error
	if voiceFile != "" {
		audioPath = voiceFile
		if stdout != nil {
			fmt.Fprintf(stdout, "Using audio file %s\n", audioPath)
		}
	} else {
		backend, err := DetectRecorder(vcfg.Recorder)
		if err != nil {
			return "", err
		}
		if mock {
			backend = mockBackend()
		}
		audioPath, err = Record(ctx, RecordOptions{
			Backend: backend,
			Stdout:  stdout,
			Stdin:   stdin,
			MaxSecs: 120,
		})
		if err != nil {
			return "", err
		}
		defer func() { _ = os.Remove(audioPath) }()
	}
	tr, err := Transcribe(ctx, TranscribeOptions{
		Config:    vcfg,
		APIKey:    apiKey,
		AudioPath: audioPath,
		MockText:  "",
	})
	if err != nil {
		return "", err
	}
	if stdout != nil {
		fmt.Fprintf(stdout, "Transcript (%s/%s, %s):\n%s\n", tr.Provider, tr.Model, tr.Latency.Round(time.Millisecond), tr.Text)
	}
	return tr.Text, nil
}

// STTDoctorReport summarizes STT readiness.
func STTDoctorReport(vcfg config.VoiceConfig) (detail string, err error) {
	prov := vcfg.STTProvider
	if prov == "" {
		prov = "openai"
	}
	switch strings.ToLower(prov) {
	case "mock":
		return "stt=mock", nil
	case "local":
		bin := vcfg.LocalWhisperBin
		if bin == "" {
			for _, c := range []string{"whisper-cli", "whisper.cpp", "whisper"} {
				if p, e := exec.LookPath(c); e == nil {
					bin = p
					break
				}
			}
		}
		if bin == "" {
			return "stt=local", fmt.Errorf("whisper binary not found")
		}
		return "stt=local bin=" + bin, nil
	default:
		base := vcfg.STTBaseURL
		if base == "" {
			base = "https://api.openai.com/v1"
		}
		key := vcfg.STTAPIKey
		if key == "" {
			key = os.Getenv("OPENAI_API_KEY")
		}
		if key == "" {
			return "stt=openai base=" + base, fmt.Errorf("no STT API key")
		}
		return fmt.Sprintf("stt=openai model=%s base=%s key=set", vcfg.STTModel, base), nil
	}
}

func truncate(s string, n int) string {
	if len(s) <= n {
		return s
	}
	return s[:n] + "…"
}
