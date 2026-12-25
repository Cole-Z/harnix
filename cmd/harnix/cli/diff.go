package cli

import (
	"fmt"
	"os"
	"path/filepath"

	"github.com/spf13/cobra"

	"github.com/Cole-Z/harnix/internal/harness"
	"github.com/Cole-Z/harnix/internal/metrics"
)

func diffCmd() *cobra.Command {
	return &cobra.Command{
		Use:   "diff <runA> <runB>",
		Short: "Side-by-side comparison of two runs/models",
		Args:  cobra.ExactArgs(2),
		RunE: func(cmd *cobra.Command, args []string) error {
			wd, _ := os.Getwd()
			harnixDir := filepath.Join(wd, ".harnix")
			hs, err := harness.NewStore(harnixDir)
			if err != nil {
				return err
			}
			ms, err := metrics.Open(harnixDir)
			if err != nil {
				return err
			}
			defer ms.Close()
			aID := resolveRunID(hs, args[0])
			bID := resolveRunID(hs, args[1])
			a, err := ms.IndexRun(hs, aID)
			if err != nil {
				return err
			}
			b, err := ms.IndexRun(hs, bID)
			if err != nil {
				return err
			}
			fmt.Print(metrics.Diff(a, b))
			return nil
		},
	}
}
