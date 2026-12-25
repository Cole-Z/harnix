package cli

import (
	"context"
	"fmt"
	"os"
	"os/signal"
	"syscall"
	"time"

	"github.com/spf13/cobra"

	"github.com/Cole-Z/harnix/internal/auth"
	"github.com/Cole-Z/harnix/internal/voice"
)

func voiceCmd() *cobra.Command {
	var (
		voiceFile string
		useMock   bool
	)
	cmd := &cobra.Command{
		Use:   "voice",
		Short: "Record (or load) audio and print a transcript",
		RunE: func(cmd *cobra.Command, args []string) error {
			cfg, err := loadConfigOrDefault()
			if err != nil {
				return exitErr(2, err)
			}
			resolveProviderCredentials(cfg)
			sttKey := cfg.Voice.STTAPIKey
			if sttKey == "" {
				sttKey = cfg.Provider.APIKey
			}
			if sttKey == "" {
				if r := auth.ResolveAPIKey("openai", "", ""); r.APIKey != "" {
					sttKey = r.APIKey
				}
			}
			ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
			defer stop()
			ctx, cancel := context.WithTimeout(ctx, 5*time.Minute)
			defer cancel()

			text, err := voice.Dictation(ctx, cfg.Voice, sttKey, voiceFile, useMock, cmd.OutOrStdout(), cmd.InOrStdin())
			if err != nil {
				return exitErr(1, err)
			}
			if jsonOut {
				fmt.Fprintf(cmd.OutOrStdout(), `{"text":%q}`+"\n", text)
			}
			return nil
		},
	}
	cmd.Flags().StringVar(&voiceFile, "voice-file", "", "transcribe an existing audio file instead of recording")
	cmd.Flags().BoolVar(&useMock, "mock", false, "use mock recorder + mock STT")
	return cmd
}
