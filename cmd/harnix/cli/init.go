package cli

import (
	"fmt"
	"os"

	"github.com/spf13/cobra"

	"github.com/Cole-Z/harnix/internal/config"
)

func initCmd() *cobra.Command {
	return &cobra.Command{
		Use:   "init",
		Short: "Scaffold harnix.yaml and detect provider env vars",
		RunE: func(cmd *cobra.Command, args []string) error {
			path := cfgPath
			if _, err := os.Stat(path); err == nil {
				return fmt.Errorf("%s already exists", path)
			}
			cfg := config.Default()
			d := config.DetectProviderEnv()
			cfg.Provider.Name = d.Name
			cfg.Model = d.Model
			cfg.Provider.BaseURL = d.BaseURL
			if d.APIKeyEnv != "" {
				cfg.Provider.APIKey = "${" + d.APIKeyEnv + "}"
			} else {
				cfg.Provider.APIKey = ""
			}
			if err := cfg.Write(path); err != nil {
				return err
			}
			fmt.Printf("wrote %s\n", path)
			fmt.Printf("provider=%s model=%s", cfg.Provider.Name, cfg.Model)
			if cfg.Provider.BaseURL != "" {
				fmt.Printf(" base_url=%s", cfg.Provider.BaseURL)
			}
			fmt.Println()
			if d.Name == "mock" {
				fmt.Println("no API keys detected — using mock provider (try: harnix run --mock \"hello\")")
			} else {
				fmt.Printf("detected %s\n", d.APIKeyEnv)
			}
			_ = os.MkdirAll(".harnix/runs", 0o700)
			_ = os.MkdirAll(".harnix/blobs", 0o700)
			return nil
		},
	}
}
