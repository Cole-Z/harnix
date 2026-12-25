package cli

import (
	"encoding/json"
	"fmt"

	"github.com/spf13/cobra"

	"github.com/Cole-Z/harnix/internal/harness"
)

func replayCmd() *cobra.Command {
	return &cobra.Command{
		Use:   "replay <run-id|latest>",
		Short: "Replay sequenced events for a run (event-sourced truth)",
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
			evs, corrupt, err := store.LoadEvents(id)
			if err != nil {
				return err
			}
			folded := harness.FoldState(evs)
			if jsonOut {
				return json.NewEncoder(cmd.OutOrStdout()).Encode(map[string]any{
					"run_id": id, "events": evs, "folded": folded, "corrupt_lines": len(corrupt),
				})
			}
			if len(corrupt) > 0 {
				_, _ = fmt.Fprintf(cmd.ErrOrStderr(), "warning: %d corrupt lines\n", len(corrupt))
			}
			fmt.Printf("replay %s  events=%d  folded_status=%s exit=%d\n\n", id, len(evs), folded.Status, folded.ExitCode)
			for _, ev := range evs {
				fmt.Printf("seq=%-4d %-16s step=%d\n", ev.Seq, ev.Type, ev.Step)
			}
			return nil
		},
	}
}
