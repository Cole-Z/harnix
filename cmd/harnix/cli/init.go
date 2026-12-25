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
			name, env, model := config.DetectProviderEnv()
			cfg.Provider.Name = name
			cfg.Model = model
			if env != "" {
				cfg.Provider.APIKey = "${" + env + "}"
			} else {
				cfg.Provider.APIKey = ""
			}
			if name == "openai" && os.Getenv("OPENROUTER_API_KEY") != "" {
				cfg.Provider.BaseURL = "https://openrouter.ai/api/v1"
			}
			if name == "openai" && os.Getenv("XAI_API_KEY") != "" {
				cfg.Provider.BaseURL = "https://api.x.ai/v1"
				cfg.Provider.APIKey = "${XAI_API_KEY}"
			}
			if err := cfg.Write(path); err != nil {
				return err
			}
			fmt.Printf("wrote %s\n", path)
			fmt.Printf("provider=%s model=%s\n", cfg.Provider.Name, cfg.Model)
			if name == "mock" {
				fmt.Println("no API keys detected — using mock provider (try: harnix run --mock \"hello\")")
			} else {
				fmt.Printf("detected %s\n", env)
			}
			_ = os.MkdirAll(".harnix/runs", 0o755)
			_ = os.MkdirAll(".harnix/blobs", 0o755)
			return nil
		},
	}
}
