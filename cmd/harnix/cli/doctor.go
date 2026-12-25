package cli

import (
	"context"
	"encoding/json"
	"fmt"
	"os"
	"os/exec"
	"runtime"
	"strings"
	"time"

	"github.com/spf13/cobra"

	"github.com/Cole-Z/harnix/internal/auth"
	"github.com/Cole-Z/harnix/internal/config"
	"github.com/Cole-Z/harnix/internal/connect"
	"github.com/Cole-Z/harnix/internal/voice"
)

func doctorCmd() *cobra.Command {
	return &cobra.Command{
		Use:   "doctor",
		Short: "1-second health check for OS/shell, keys, providers, and peers",
		RunE: func(cmd *cobra.Command, args []string) error {
			start := time.Now()
			ok := true
			type row struct {
				Name   string `json:"name"`
				OK     bool   `json:"ok"`
				Detail string `json:"detail,omitempty"`
				Error  string `json:"error,omitempty"`
			}
			var rows []row
			check := func(name, detail string, err error) {
				r := row{Name: name, OK: err == nil, Detail: detail}
				if err != nil {
					r.Error = err.Error()
					ok = false
					if !jsonOut {
						fmt.Printf("FAIL  %s: %v\n", name, err)
					}
					rows = append(rows, r)
					return
				}
				if !jsonOut {
					fmt.Printf("ok    %s\n", name)
					if detail != "" {
						fmt.Printf("      %s\n", detail)
					}
				}
				rows = append(rows, r)
			}

			shell := "bash/sh"
			var shellErr error
			if runtime.GOOS == "windows" {
				shell = "powershell/cmd"
				if _, err := exec.LookPath("pwsh"); err != nil {
					if _, err2 := exec.LookPath("powershell"); err2 != nil {
						if _, err3 := exec.LookPath("cmd"); err3 != nil {
							shellErr = fmt.Errorf("no pwsh/powershell/cmd")
						}
					}
				}
			} else if _, err := exec.LookPath("bash"); err != nil {
				if _, err2 := exec.LookPath("sh"); err2 != nil {
					shellErr = fmt.Errorf("no bash or sh")
				} else {
					shell = "sh"
				}
			}
			check("os/shell", fmt.Sprintf("platform=%s/%s shell=%s go=%s cgo=0", runtime.GOOS, runtime.GOARCH, shell, runtime.Version()), shellErr)

			wd, wdErr := os.Getwd()
			check("workdir", wd, wdErr)

			var cfg *config.Config
			var cfgDetail string
			var cfgErr error
			if _, err := os.Stat(cfgPath); err != nil {
				d := config.DetectProviderEnv()
				cfgDetail = fmt.Sprintf("no %s (would use provider=%s model=%s)", cfgPath, d.Name, d.Model)
				cfg = config.Default()
				cfg.Provider.Name = d.Name
				cfg.Model = d.Model
				cfg.Provider.BaseURL = d.BaseURL
			} else {
				cfg, cfgErr = config.Load(cfgPath)
				if cfg != nil {
					cfgDetail = fmt.Sprintf("provider=%s model=%s", cfg.Provider.Name, cfg.Model)
				}
			}
			check("config", cfgDetail, cfgErr)

			found := []string{}
			for _, e := range []string{"OPENAI_API_KEY", "ANTHROPIC_API_KEY", "GOOGLE_API_KEY", "OPENROUTER_API_KEY", "XAI_API_KEY"} {
				if os.Getenv(e) != "" {
					found = append(found, e)
				}
			}
			keyDetail := "none set (mock provider available)"
			if len(found) > 0 {
				keyDetail = strings.Join(found, ", ")
			}
			check("api keys", keyDetail, nil)

			authPath, _ := auth.Path()
			authList, authErr := auth.List()
			authDetail := "store=" + authPath
			if authErr == nil && len(authList) > 0 {
				names := make([]string, 0, len(authList))
				for _, c := range authList {
					names = append(names, c.Provider+":"+c.Method)
				}
				authDetail += " saved=[" + strings.Join(names, ",") + "]"
			} else {
				authDetail += " (empty)"
			}
			if p, ok := auth.ADCPath(); ok {
				authDetail += " adc=" + p
			}
			check("auth store", authDetail, nil)

			recPref := "auto"
			if cfg != nil && cfg.Voice.Recorder != "" {
				recPref = cfg.Voice.Recorder
			}
			recDetail, recErr := voice.DoctorReport(recPref)
			check("voice recorder", recDetail, recErr)

			vcfg := config.VoiceConfig{STTProvider: "openai", STTModel: "whisper-1"}
			if cfg != nil {
				vcfg = cfg.Voice
			}
			sttDetail, sttErr := voice.STTDoctorReport(vcfg)
			// STT key missing is advisory when mock is available.
			if sttErr != nil && (vcfg.STTProvider == "mock" || useMockDoctor()) {
				sttErr = nil
				sttDetail += " (mock ok)"
			}
			check("voice stt", sttDetail, nil) // readiness info; don't fail doctor on missing STT key
			_ = sttErr

			if cfg != nil {
				for _, m := range cfg.MCP {
					ctx, cancel := context.WithTimeout(context.Background(), 800*time.Millisecond)
					c := connect.NewMCPClient(m.Name, m.Transport, m.Command, m.URL)
					for k, v := range m.Env {
						c.Env = append(c.Env, k+"="+v)
					}
					err := c.Connect(ctx)
					detail := ""
					if err == nil {
						detail = fmt.Sprintf("tools=%d lazy=%v", len(c.Tools()), c.IsLazy())
						_ = c.Close()
					}
					cancel()
					check("mcp:"+m.Name, detail, err)
				}
				for _, p := range cfg.Peers {
					ctx, cancel := context.WithTimeout(context.Background(), 800*time.Millisecond)
					err := connect.NewA2AClient(p.Name, p.URL, p.Kind).Health(ctx)
					cancel()
					check("peer:"+p.Name, "", err)
				}
			}

			if jsonOut {
				_ = json.NewEncoder(os.Stdout).Encode(map[string]any{"ok": ok, "checks": rows, "ms": time.Since(start).Milliseconds()})
			} else {
				fmt.Printf("\ndoctor finished in %dms\n", time.Since(start).Milliseconds())
			}
			if !ok {
				return exitErr(1, nil)
			}
			return nil
		},
	}
}

func useMockDoctor() bool {
	return os.Getenv("HARNIX_VOICE_MOCK") == "1"
}
