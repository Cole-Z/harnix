// Package cli implements the harnix Cobra command surface.
package cli

import (
	"fmt"
	"os"

	"github.com/spf13/cobra"
)

var (
	cfgPath  string
	jsonOut  bool
	noTUI    bool
	// Version is set by goreleaser ldflags.
	Version = "0.1.0"
)

// rootCmd is the top-level command.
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
	rootCmd.AddCommand(initCmd(), runCmd(), traceCmd(), diffCmd(), statsCmd(), connectCmd(), serveCmd(), doctorCmd(), versionCmd())
	if err := rootCmd.Execute(); err != nil {
		fmt.Fprintln(os.Stderr, err)
		return err
	}
	return nil
}

func versionCmd() *cobra.Command {
	return &cobra.Command{
		Use:   "version",
		Short: "Print version",
		Run: func(cmd *cobra.Command, args []string) {
			fmt.Printf("harnix %s\n", Version)
		},
	}
}
