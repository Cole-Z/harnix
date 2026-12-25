package cli

import (
	"encoding/json"
	"fmt"

	"github.com/spf13/cobra"

	"github.com/Cole-Z/harnix/internal/metrics"
)

func diffCmd() *cobra.Command {
	return &cobra.Command{
		Use:   "diff <runA|prev> <runB|latest>",
		Short: "Side-by-side comparison of two runs/models",
		Args:  cobra.ExactArgs(2),
		RunE: func(cmd *cobra.Command, args []string) error {
			cfg, _ := loadConfigOrDefault()
			hs, err := openStore(cfg)
			if err != nil {
				return err
			}
			ms, err := metrics.Open(harnixDirFrom(cfg))
			if err != nil {
				return err
			}
			defer func() { _ = ms.Close() }()
			aID, err := resolveRunID(hs, args[0])
			if err != nil {
				return err
			}
			bID, err := resolveRunID(hs, args[1])
			if err != nil {
				return err
			}
			a, err := ms.IndexRun(hs, aID)
			if err != nil {
				return err
			}
			b, err := ms.IndexRun(hs, bID)
			if err != nil {
				return err
			}
			if jsonOut {
				return json.NewEncoder(cmd.OutOrStdout()).Encode(map[string]any{"a": a, "b": b})
			}
			fmt.Print(metrics.Diff(a, b))
			return nil
		},
	}
}
