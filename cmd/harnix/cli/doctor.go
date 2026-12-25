package cli

import (
	"context"
	"fmt"
	"os"
	"os/exec"
	"runtime"
	"strings"
	"time"

	"github.com/spf13/cobra"

	"github.com/Cole-Z/harnix/internal/config"
	"github.com/Cole-Z/harnix/internal/connect"
)

func doctorCmd() *cobra.Command {
	return &cobra.Command{
		Use:   "doctor",
		Short: "1-second health check for OS/shell, keys, providers, and peers",
		RunE: func(cmd *cobra.Command, args []string) error {
			start := time.Now()
			ok := true
			check := func(name, detail string, err error) {
				if err != nil {
					fmt.Printf("FAIL  %s: %v\n", name, err)
					ok = false
					return
				}
				fmt.Printf("ok    %s\n", name)
				if detail != "" {
					fmt.Printf("      %s\n", detail)
				}
			}

			shell := "bash/sh"
			var shellErr error
			if runtime.GOOS == "windows" {
				shell = "powershell/cmd"
				if _, err := exec.LookPath("powershell"); err != nil {
					if _, err2 := exec.LookPath("cmd"); err2 != nil {
						shellErr = fmt.Errorf("no powershell or cmd")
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
				name, _, model := config.DetectProviderEnv()
				cfgDetail = fmt.Sprintf("no %s (would use provider=%s model=%s)", cfgPath, name, model)
				cfg = config.Default()
				cfg.Provider.Name = name
				cfg.Model = model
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

			if cfg != nil {
				for _, m := range cfg.MCP {
					ctx, cancel := context.WithTimeout(context.Background(), 800*time.Millisecond)
					c := connect.NewMCPClient(m.Name, m.Transport, m.Command, m.URL)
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

			elapsed := time.Since(start)
			fmt.Printf("\ndoctor finished in %dms\n", elapsed.Milliseconds())
			if !ok {
				os.Exit(1)
			}
			return nil
		},
	}
}
