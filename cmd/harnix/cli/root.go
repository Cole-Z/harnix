// Package cli implements the harnix Cobra command surface.
package cli

import (
	"fmt"
	"os"

	"github.com/spf13/cobra"
)

var (
	cfgPath     string
	jsonOut     bool
	noTUI       bool
	yesFlag     bool
	trustConfig bool
	// Version is set by goreleaser ldflags. Keep in sync with desktop package version.
	Version = "0.3.0"
)

var rootCmd = &cobra.Command{
	Use:   "harnix",
	Short: "Minimal, cross-platform, vendor-agnostic AI agent harness",
	Long: `harnix is a pure-Go (CGO_ENABLED=0) AI agent harness with deterministic
budgets, tool policy, local metrics, and multi-agent bridges (MCP / CLI-agents / A2A).`,
	SilenceUsage:  true,
	SilenceErrors: true,
}

// Execute runs the CLI.
func Execute() error {
	rootCmd.PersistentFlags().StringVar(&cfgPath, "config", "harnix.yaml", "path to harnix.yaml")
	rootCmd.PersistentFlags().BoolVar(&jsonOut, "json", false, "emit machine-readable JSON / NDJSON")
	rootCmd.PersistentFlags().BoolVar(&trustConfig, "trust-config", false, "allow auth-store credentials with a custom provider.base_url from harnix.yaml")
	rootCmd.AddCommand(
		initCmd(), runCmd(), traceCmd(), diffCmd(), statsCmd(),
		replayCmd(), connectCmd(), serveCmd(), daemonCmd(), doctorCmd(),
		authCmd(), voiceCmd(), versionCmd(),
	)
	return rootCmd.Execute()
}

func versionCmd() *cobra.Command {
	return &cobra.Command{
		Use:   "version",
		Short: "Print version",
		Run: func(cmd *cobra.Command, args []string) {
			_, _ = fmt.Fprintf(os.Stdout, "harnix %s\n", Version)
		},
	}
}
