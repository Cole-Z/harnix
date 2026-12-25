package cli

import (
	"context"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"

	"github.com/mattn/go-isatty"
	"github.com/spf13/cobra"

	"github.com/Cole-Z/harnix/internal/config"
	"github.com/Cole-Z/harnix/internal/harness"
	"github.com/Cole-Z/harnix/internal/metrics"
	"github.com/Cole-Z/harnix/internal/provider"
	"github.com/Cole-Z/harnix/internal/tools"
	"github.com/Cole-Z/harnix/internal/tui"
)

func runCmd() *cobra.Command {
	var (
		providerName string
		modelName    string
		resumeID     string
		useMock      bool
	)
	cmd := &cobra.Command{
		Use:   "run [prompt]",
		Short: "Run an agent turn (TUI on TTY; --no-tui / --json for headless)",
		Args:  cobra.MaximumNArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			prompt := ""
			if len(args) > 0 {
				prompt = args[0]
			}
			if prompt == "" && resumeID == "" {
				return fmt.Errorf("prompt required (or use --resume)")
			}

			cfg, err := loadConfigOrDefault()
			if err != nil {
				fmt.Fprintln(os.Stderr, err)
				os.Exit(harness.ExitConfig)
			}
			if useMock {
				cfg.Provider.Name = "mock"
				if modelName == "" {
					modelName = "mock-demo"
				}
			}
			if providerName != "" {
				cfg.Provider.Name = providerName
			}
			if modelName != "" {
				cfg.Model = modelName
			}

			prov, err := provider.New(provider.Config{
				Name:    cfg.Provider.Name,
				BaseURL: cfg.Provider.BaseURL,
				APIKey:  cfg.Provider.APIKey,
				Model:   cfg.Model,
			})
			if err != nil {
				fmt.Fprintln(os.Stderr, err)
				os.Exit(harness.ExitConfig)
			}

			wd, _ := os.Getwd()
			if cfg.WorkDir != "" {
				wd = cfg.WorkDir
			}
			harnixDir := filepath.Join(wd, ".harnix")
			reg := tools.NewRegistry(wd, filepath.Join(harnixDir, "blobs"), cfg.Tools)

			useJSON := jsonOut
			useTUI := !noTUI && !useJSON && isatty.IsTerminal(os.Stdout.Fd())

			var listener harness.Listener
			var ui *tui.Model
			if useJSON {
				listener = func(ev harness.Event) {
					b, _ := json.Marshal(ev)
					fmt.Println(string(b))
				}
			} else if useTUI {
				ui = tui.New(cfg.Provider.Name, cfg.Model)
				listener = ui.Listener()
			} else {
				listener = func(ev harness.Event) {
					switch ev.Type {
					case harness.EventModelDelta:
						if t, ok := ev.Payload["text"].(string); ok {
							fmt.Print(t)
						}
					case harness.EventToolStart:
						fmt.Fprintf(os.Stderr, "\n→ %v\n", ev.Payload["name"])
					case harness.EventToolEnd:
						fmt.Fprintf(os.Stderr, "✓ %v\n", ev.Payload["name"])
					case harness.EventRunEnd:
						fmt.Fprintln(os.Stderr)
					}
				}
			}

			h, err := harness.New(harness.Options{
				WorkDir:   wd,
				HarnixDir: harnixDir,
				Config:    cfg,
				Provider:  prov,
				Model:     cfg.Model,
				Tools:     reg,
				Listener:  listener,
				ResumeID:  resumeID,
			})
			if err != nil {
				return err
			}

			ctx := context.Background()
			type result struct {
				st   *harness.State
				code int
			}
			done := make(chan result, 1)

			go func() {
				st, code := h.Run(ctx, prompt)
				if ui != nil {
					ui.CloseEvents()
				}
				done <- result{st, code}
			}()

			if useTUI && ui != nil {
				if _, err := tui.RunProgram(ui); err != nil {
					fmt.Fprintln(os.Stderr, err)
				}
			}

			r := <-done
			if !useJSON && !useTUI {
				fmt.Fprintf(os.Stderr, "run=%s status=%s exit=%d cost=$%.6f\n",
					r.st.RunID, r.st.Status, r.code, r.st.TotalCost)
			}
			indexMetrics(harnixDir, h.Store(), r.st.RunID)
			os.Exit(r.code)
			return nil
		},
	}
	cmd.Flags().StringVar(&providerName, "provider", "", "override provider (openai|anthropic|google|mock)")
	cmd.Flags().StringVar(&modelName, "model", "", "override model")
	cmd.Flags().StringVar(&resumeID, "resume", "", "resume run id")
	cmd.Flags().BoolVar(&useMock, "mock", false, "force mock provider (zero API keys)")
	cmd.Flags().BoolVar(&noTUI, "no-tui", false, "disable TUI")
	cmd.Flags().BoolVar(&jsonOut, "json", false, "emit NDJSON events")
	return cmd
}

func loadConfigOrDefault() (*config.Config, error) {
	if _, err := os.Stat(cfgPath); err == nil {
		return config.Load(cfgPath)
	}
	cfg := config.Default()
	name, env, model := config.DetectProviderEnv()
	cfg.Provider.Name = name
	cfg.Model = model
	if env != "" {
		cfg.Provider.APIKey = os.Getenv(env)
	}
	return cfg, cfg.Validate()
}

func indexMetrics(harnixDir string, hs *harness.Store, runID string) {
	ms, err := metrics.Open(harnixDir)
	if err != nil {
		return
	}
	defer ms.Close()
	_, _ = ms.IndexRun(hs, runID)
}
