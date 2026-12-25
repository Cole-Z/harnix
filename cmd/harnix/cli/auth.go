package cli

import (
	"context"
	"encoding/json"
	"fmt"
	"strings"
	"time"

	"github.com/spf13/cobra"

	"github.com/Cole-Z/harnix/internal/auth"
	"github.com/Cole-Z/harnix/internal/config"
)

func authCmd() *cobra.Command {
	cmd := &cobra.Command{
		Use:   "auth",
		Short: "Manage vendor credentials (OAuth PKCE + browser-assisted API keys)",
	}
	cmd.AddCommand(authLoginCmd(), authStatusCmd(), authLogoutCmd())
	return cmd
}

func authLoginCmd() *cobra.Command {
	var noBrowser bool
	var apiKey string
	cmd := &cobra.Command{
		Use:   "login <provider>",
		Short: "Log in to a provider (openrouter/google OAuth PKCE; openai/anthropic/xai API key)",
		Args:  cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			prov := auth.NormalizeProvider(args[0])
			opts := auth.LoginOptions{
				Provider:  prov,
				Stdout:    cmd.OutOrStdout(),
				Stdin:     cmd.InOrStdin(),
				NoBrowser: noBrowser,
				APIKey:    apiKey,
			}
			if cfg, err := loadConfigOrDefault(); err == nil {
				for i := range cfg.OAuth {
					if auth.NormalizeProvider(cfg.OAuth[i].Name) == prov {
						cp := cfg.OAuth[i]
						opts.ConfigOAuth = &cp
						break
					}
				}
				if prov == "google" && opts.ConfigOAuth == nil {
					for i := range cfg.OAuth {
						if auth.NormalizeProvider(cfg.OAuth[i].Name) == "google" {
							cp := cfg.OAuth[i]
							opts.ConfigOAuth = &cp
						}
					}
				}
			}
			ctx, cancel := context.WithTimeout(context.Background(), 6*time.Minute)
			defer cancel()
			cred, err := auth.Login(ctx, opts)
			if err != nil {
				return exitErr(1, err)
			}
			if jsonOut {
				_ = json.NewEncoder(cmd.OutOrStdout()).Encode(auth.RedactCredential(cred))
			}
			return nil
		},
	}
	cmd.Flags().BoolVar(&noBrowser, "no-browser", false, "print URL instead of opening a browser")
	cmd.Flags().StringVar(&apiKey, "api-key", "", "non-interactive API key (browser-assisted providers / tests)")
	return cmd
}

func authStatusCmd() *cobra.Command {
	return &cobra.Command{
		Use:   "status",
		Short: "Show saved credentials (secrets redacted)",
		RunE: func(cmd *cobra.Command, args []string) error {
			list, err := auth.List()
			if err != nil {
				return err
			}
			path, _ := auth.Path()
			if jsonOut {
				rows := make([]auth.Credential, 0, len(list))
				for _, c := range list {
					rows = append(rows, auth.RedactCredential(c))
				}
				return json.NewEncoder(cmd.OutOrStdout()).Encode(map[string]any{
					"path": path, "credentials": rows,
				})
			}
			fmt.Fprintf(cmd.OutOrStdout(), "auth store: %s\n", path)
			if len(list) == 0 {
				fmt.Fprintln(cmd.OutOrStdout(), "(empty — try: harnix auth login openai)")
				return nil
			}
			for _, c := range list {
				r := auth.RedactCredential(c)
				fmt.Fprintf(cmd.OutOrStdout(), "  %-12s method=%-8s updated=%s",
					r.Provider, r.Method, r.UpdatedAt.Format(time.RFC3339))
				if r.BaseURL != "" {
					fmt.Fprintf(cmd.OutOrStdout(), " base=%s", r.BaseURL)
				}
				fmt.Fprintln(cmd.OutOrStdout())
			}
			if p, ok := auth.ADCPath(); ok {
				fmt.Fprintf(cmd.OutOrStdout(), "google ADC: %s\n", p)
			}
			return nil
		},
	}
}

func authLogoutCmd() *cobra.Command {
	return &cobra.Command{
		Use:   "logout <provider>",
		Short: "Remove saved credentials for a provider",
		Args:  cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			prov := auth.NormalizeProvider(args[0])
			if err := auth.Delete(prov); err != nil {
				return exitErr(1, err)
			}
			fmt.Fprintf(cmd.OutOrStdout(), "removed %s credentials\n", prov)
			return nil
		},
	}
}

// resolveProviderCredentials fills API key / base URL from env → auth store → ADC.
func resolveProviderCredentials(cfg *config.Config) {
	if cfg == nil {
		return
	}
	r := auth.ResolveAPIKey(cfg.Provider.Name, cfg.Provider.BaseURL, cfg.Provider.APIKey)
	if r.APIKey != "" && (r.Source == "auth_store" || strings.HasPrefix(r.Source, "adc")) {
		if !trustConfig && !auth.OfficialProviderHost(r.Provider, cfg.Provider.BaseURL) {
			r.APIKey = ""
		}
	}
	if r.APIKey != "" {
		cfg.Provider.APIKey = r.APIKey
	}
	if r.BaseURL != "" {
		cfg.Provider.BaseURL = r.BaseURL
	}
	// Map openrouter/xai auth-store providers onto openai driver.
	switch auth.NormalizeProvider(cfg.Provider.Name) {
	case "openrouter":
		cfg.Provider.Name = "openai"
		if cfg.Provider.BaseURL == "" {
			cfg.Provider.BaseURL = "https://openrouter.ai/api/v1"
		}
	case "xai":
		cfg.Provider.Name = "openai"
		if cfg.Provider.BaseURL == "" {
			cfg.Provider.BaseURL = "https://api.x.ai/v1"
		}
	}
}
