package cli

import (
	"fmt"
	"os"
	"path/filepath"

	"github.com/spf13/cobra"

	"github.com/Cole-Z/harnix/internal/harness"
	"github.com/Cole-Z/harnix/internal/metrics"
)

func traceCmd() *cobra.Command {
	return &cobra.Command{
		Use:   "trace <run-id>",
		Short: "ASCII waterfall across steps, tools, and subagents",
		Args:  cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			wd, _ := os.Getwd()
			store, err := harness.NewStore(filepath.Join(wd, ".harnix"))
			if err != nil {
				return err
			}
			id := resolveRunID(store, args[0])
			st, err := store.LoadState(id)
			if err != nil {
				return err
			}
			evs, err := store.LoadEvents(id)
			if err != nil {
				return err
			}
			fmt.Print(metrics.FormatTrace(st, evs))
			return nil
		},
	}
}

func resolveRunID(store *harness.Store, id string) string {
	if _, err := store.LoadState(id); err == nil {
		return id
	}
	ids, err := store.ListRuns()
	if err != nil {
		return id
	}
	for _, r := range ids {
		if len(id) > 0 && len(r) >= len(id) && r[:len(id)] == id {
			return r
		}
	}
	return id
}
