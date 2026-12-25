package cli

import (
	"fmt"
	"os"
	"os/signal"
	"strings"
	"syscall"
	"time"

	"github.com/spf13/cobra"

	"github.com/Cole-Z/harnix/internal/connect"
	"github.com/Cole-Z/harnix/internal/daemon"
)

func daemonCmd() *cobra.Command {
	var (
		addr  string
		token string
	)
	cmd := &cobra.Command{
		Use:   "daemon",
		Short: "Run the persistent local Mission Control daemon (REST + SSE)",
		Long: `Start a loopback-hardened background daemon for Harnix Desktop.

Writes ~/.harnix/daemon.json (0o600) with {pid, addr, token, version} so the
desktop app and CLI can auto-discover and authenticate.

Sessions and agent runs live inside the daemon process — closing the desktop
window does not kill active agents.`,
		RunE: func(cmd *cobra.Command, args []string) error {
			explicit := strings.TrimSpace(token)
			if explicit == "" {
				explicit = strings.TrimSpace(os.Getenv("HARNIX_DAEMON_TOKEN"))
			}
			if explicit == "" {
				explicit = strings.TrimSpace(os.Getenv("HARNIX_SERVE_TOKEN"))
			}
			listen := addr
			if listen == "" {
				listen = "127.0.0.1:0"
			}
			if !connect.AddrIsLoopback(listen) && explicit == "" {
				return fmt.Errorf("non-loopback --addr requires --token or HARNIX_DAEMON_TOKEN")
			}
			d, err := daemon.New(daemon.Options{
				Addr:    listen,
				Token:   explicit,
				Version: Version,
			})
			if err != nil {
				return err
			}
			ctx, stop := signal.NotifyContext(cmd.Context(), os.Interrupt, syscall.SIGTERM)
			defer stop()

			fmt.Fprintf(os.Stderr, "harnix daemon starting…\n")
			errCh := make(chan error, 1)
			go func() {
				errCh <- d.Start(ctx)
			}()

			deadline := time.Now().Add(2 * time.Second)
			for d.Addr() == "" && time.Now().Before(deadline) {
				select {
				case err := <-errCh:
					return err
				case <-time.After(10 * time.Millisecond):
				}
			}
			if d.Addr() != "" {
				fmt.Fprintf(os.Stderr, "harnix daemon addr=%s version=%s discovery=~/.harnix/daemon.json\n", d.Addr(), Version)
				if explicit == "" {
					fmt.Fprintf(os.Stderr, "harnix daemon token=%s\n", d.Token())
				}
			}
			return <-errCh
		},
	}
	cmd.Flags().StringVar(&addr, "addr", "127.0.0.1:0", "listen address (loopback by default; random free port when :0)")
	cmd.Flags().StringVar(&token, "token", "", "bearer token (or HARNIX_DAEMON_TOKEN); auto-generated on loopback")
	return cmd
}
