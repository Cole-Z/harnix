package cli

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"os/signal"
	"path/filepath"
	"syscall"

	"github.com/mattn/go-isatty"
	"github.com/spf13/cobra"

	"github.com/Cole-Z/harnix/internal/connect"
	"github.com/Cole-Z/harnix/internal/harness"
	"github.com/Cole-Z/harnix/internal/metrics"
	"github.com/Cole-Z/harnix/internal/provider"
	"github.com/Cole-Z/harnix/internal/secrets"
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
				return exitErr(harness.ExitConfig, err)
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

			if cfg.Provider.Name != "mock" && cfg.Provider.APIKey == "" {
				return exitErr(harness.ExitConfig, fmt.Errorf("provider %s: missing API key — set env or harnix.yaml (or use --mock)", cfg.Provider.Name))
			}

			prov, err := provider.New(provider.Config{
				Name: cfg.Provider.Name, BaseURL: cfg.Provider.BaseURL,
				APIKey: cfg.Provider.APIKey, Model: cfg.Model,
			})
			if err != nil {
				return exitErr(harness.ExitConfig, err)
			}

			wd := workDirFrom(cfg)
			harnixDir := harnixDirFrom(cfg)
			reg := tools.NewRegistry(wd, filepath.Join(harnixDir, "blobs"), cfg.Tools)
			reg.AutoYes = yesFlag
			if !yesFlag && isatty.IsTerminal(os.Stdin.Fd()) {
				reg.Ask = tools.DefaultTTYAsk
			}

			router := connect.NewToolRouter(cfg)
			_ = router.ConnectAll(context.Background())
			defer router.Close()

			useJSON := jsonOut
			useTUI := !noTUI && !useJSON && isatty.IsTerminal(os.Stdout.Fd())

			var listener harness.Listener
			var ui *tui.Model
			if useJSON {
				listener = func(ev harness.Event) {
					b, _ := json.Marshal(ev)
					fmt.Println(secrets.Redact(string(b)))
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
						if errStr, _ := ev.Payload["error"].(string); errStr != "" {
							fmt.Fprintf(os.Stderr, "✗ %v: %s\n", ev.Payload["name"], errStr)
						} else {
							fmt.Fprintf(os.Stderr, "✓ %v\n", ev.Payload["name"])
						}
					case harness.EventBudgetTrip:
						fmt.Fprintf(os.Stderr, "\n! budget tripped: %v\n", ev.Payload["reason"])
					case harness.EventRunEnd:
						if errStr, _ := ev.Payload["error"].(string); errStr != "" {
							fmt.Fprintf(os.Stderr, "\nerror: %s\n", errStr)
						}
						fmt.Fprintln(os.Stderr)
					}
				}
			}

			h, err := harness.New(harness.Options{
				WorkDir: wd, HarnixDir: harnixDir, Config: cfg, Provider: prov,
				Model: cfg.Model, Tools: reg, External: router, Listener: listener, ResumeID: resumeID,
			})
			if err != nil {
				return err
			}

			ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
			defer stop()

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
				ui.OnQuit = func() { stop() }
				if _, err := tui.RunProgram(ui); err != nil {
					fmt.Fprintln(os.Stderr, err)
				}
			}

			r := <-done
			if !useJSON && !useTUI && r.st != nil {
				fmt.Fprintf(os.Stderr, "run=%s status=%s exit=%d cost=$%.6f\n",
					r.st.RunID, r.st.Status, r.code, r.st.TotalCost)
			}
			if r.st != nil {
				indexMetrics(harnixDir, h.Store(), r.st.RunID)
			}
			if r.code != 0 {
				var msg error
				if r.st != nil && r.st.LastError != "" {
					msg = errors.New(r.st.LastError)
				}
				return exitErr(r.code, msg)
			}
			return nil
		},
	}
	cmd.Flags().StringVar(&providerName, "provider", "", "override provider")
	cmd.Flags().StringVar(&modelName, "model", "", "override model")
	cmd.Flags().StringVar(&resumeID, "resume", "", "resume run id")
	cmd.Flags().BoolVar(&useMock, "mock", false, "force mock provider")
	cmd.Flags().BoolVar(&noTUI, "no-tui", false, "disable TUI")
	cmd.Flags().BoolVar(&yesFlag, "yes", false, "auto-approve tools with ask policy")
	return cmd
}

func indexMetrics(harnixDir string, hs *harness.Store, runID string) {
	ms, err := metrics.Open(harnixDir)
	if err != nil {
		return
	}
	defer ms.Close()
	_, _ = ms.IndexRun(hs, runID)
}
