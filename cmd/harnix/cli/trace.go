package cli

import (
	"encoding/json"
	"fmt"

	"github.com/spf13/cobra"

	"github.com/Cole-Z/harnix/internal/metrics"
)

func traceCmd() *cobra.Command {
	return &cobra.Command{
		Use:   "trace <run-id|latest|prev>",
		Short: "ASCII waterfall across steps, tools, and subagents",
		Args:  cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			cfg, _ := loadConfigOrDefault()
			store, err := openStore(cfg)
			if err != nil {
				return err
			}
			id, err := resolveRunID(store, args[0])
			if err != nil {
				return err
			}
			st, err := store.LoadState(id)
			if err != nil {
				return err
			}
			evs, corrupt, err := store.LoadEvents(id)
			if err != nil {
				return err
			}
			if jsonOut {
				enc := json.NewEncoder(cmd.OutOrStdout())
				return enc.Encode(map[string]any{"state": st, "events": evs, "corrupt_lines": len(corrupt)})
			}
			if len(corrupt) > 0 {
				_, _ = fmt.Fprintf(cmd.ErrOrStderr(), "warning: %d corrupt event lines\n", len(corrupt))
			}
			fmt.Print(metrics.FormatTrace(st, evs))
			return nil
		},
	}
}
