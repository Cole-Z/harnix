package cli

import (
	"fmt"

	"github.com/spf13/cobra"

	"github.com/Cole-Z/harnix/internal/metrics"
)

func statsCmd() *cobra.Command {
	var export string
	var outPath string
	cmd := &cobra.Command{
		Use:   "stats",
		Short: "Aggregate breakdown by provider/model/tool",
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
			if _, err := ms.IndexAll(hs); err != nil {
				return err
			}
			rows, err := ms.Stats()
			if err != nil {
				return err
			}
			if len(rows) == 0 && export == "" && !jsonOut {
				fmt.Println(`no runs yet — try: harnix run --mock "Summarize this repository"`)
				return nil
			}
			toolRows, err := ms.ToolStats()
			if err != nil {
				return err
			}
			switch export {
			case "":
				if jsonOut {
					return metrics.ExportJSONWriter(cmd.OutOrStdout(), rows)
				}
				fmt.Print(metrics.FormatStats(rows, toolRows))
			case "json":
				path := outPath
				if path == "" {
					path = "harnix-stats.json"
				}
				if err := metrics.ExportJSON(path, rows); err != nil {
					return err
				}
				fmt.Println(path)
			case "csv":
				path := outPath
				if path == "" {
					path = "harnix-stats.csv"
				}
				if err := metrics.ExportCSV(path, rows); err != nil {
					return err
				}
				fmt.Println(path)
			case "otlp":
				if err := metrics.ExportOTLP(cmd.Context(), "", hs, rows); err != nil {
					return err
				}
				fmt.Println("otlp export ok")
			default:
				return fmt.Errorf("unknown export format %q (json|csv|otlp)", export)
			}
			return nil
		},
	}
	cmd.Flags().StringVar(&export, "export", "", "export format: json|csv|otlp")
	cmd.Flags().StringVar(&outPath, "out", "", "output path for json/csv export")
	return cmd
}
