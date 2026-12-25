package cli

import (
	"context"
	"fmt"
	"os"
	"strings"
	"time"

	"github.com/mattn/go-isatty"
	"github.com/spf13/cobra"

	"github.com/Cole-Z/harnix/internal/config"
	"github.com/Cole-Z/harnix/internal/connect"
	"github.com/Cole-Z/harnix/internal/harness"
	"github.com/Cole-Z/harnix/internal/provider"
	"github.com/Cole-Z/harnix/internal/tools"
)

func connectCmd() *cobra.Command {
	var (
		kind    string
		command []string
		url     string
		name    string
		probe   string
	)
	cmd := &cobra.Command{
		Use:   "connect",
		Short: "Inspect/test MCP, CLI-agent, or A2A peers",
		RunE: func(cmd *cobra.Command, args []string) error {
			ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
			defer cancel()
			switch kind {
			case "mcp":
				transport := "stdio"
				if url != "" {
					transport = "http"
				}
				if len(command) == 0 && url == "" {
					if cfg, err := config.Load(cfgPath); err == nil && len(cfg.MCP) > 0 {
						m := cfg.MCP[0]
						name = m.Name
						command = m.Command
						url = m.URL
						transport = m.Transport
						if transport == "" {
							if url != "" {
								transport = "http"
							} else {
								transport = "stdio"
							}
						}
					} else {
						return fmt.Errorf("provide --command or --url for mcp (or configure harnix.yaml)")
					}
				}
				if name == "" {
					name = "mcp"
				}
				c := connect.NewMCPClient(name, transport, command, url)
				if err := c.Connect(ctx); err != nil {
					return err
				}
				defer func() { _ = c.Close() }()
				printMCP(c)
				if probe != "" {
					hits := c.ToolSearch(probe)
					fmt.Printf("tool_search %q → %d hits\n", probe, len(hits))
					for _, h := range hits {
						fmt.Printf("  - %s: %s\n", h.Name, h.Description)
					}
					_ = c.ActivateTools(func() []string {
						var n []string
						for _, h := range hits {
							n = append(n, h.Name)
						}
						return n
					}())
				}
			case "cli", "cli-agent":
				if len(command) == 0 {
					return fmt.Errorf("--command required for cli-agent")
				}
				if name == "" {
					name = "cli"
				}
				agent := connect.NewCLIAgent(name, command)
				prompt := "ping"
				if len(args) > 0 {
					prompt = args[0]
				}
				res, err := agent.Run(ctx, prompt)
				if err != nil {
					return err
				}
				fmt.Printf("exit=%d latency=%s error=%q\n", res.ExitCode, res.Latency, res.Error)
				fmt.Println(res.Output)
			case "a2a", "acp":
				if url == "" {
					return fmt.Errorf("--url required")
				}
				if name == "" {
					name = kind
				}
				client := connect.NewA2AClient(name, url, kind)
				if err := client.Health(ctx); err != nil {
					return err
				}
				fmt.Println("health ok")
				raw, err := client.SendTask(ctx, "harnix connect probe", nil)
				if err != nil {
					return err
				}
				fmt.Println(string(raw))
			default:
				return fmt.Errorf("unknown kind %q (mcp|cli|a2a|acp)", kind)
			}
			return nil
		},
	}
	cmd.Flags().StringVar(&kind, "kind", "mcp", "peer kind: mcp|cli|a2a|acp")
	cmd.Flags().StringArrayVar(&command, "command", nil, "stdio command argv")
	cmd.Flags().StringVar(&url, "url", "", "HTTP URL for mcp/a2a")
	cmd.Flags().StringVar(&name, "name", "", "peer name")
	cmd.Flags().StringVar(&probe, "search", "", "MCP tool_search query")
	return cmd
}

func printMCP(c *connect.MCPClient) {
	fmt.Printf("mcp %s tools=%d lazy=%v\n", c.Name, len(c.Tools()), c.IsLazy())
	for _, t := range c.Tools() {
		fmt.Printf("  - %s\n", t.Name)
	}
	if c.IsLazy() {
		fmt.Println("(lazy: model sees tool_search until schemas are activated)")
	}
}

func serveCmd() *cobra.Command {
	var (
		addr    string
		profile string
		useMock bool
		token   string
	)
	cmd := &cobra.Command{
		Use:   "serve",
		Short: "Serve a harnix profile over MCP/ACP/A2A JSON-RPC",
		RunE: func(cmd *cobra.Command, args []string) error {
			cfg, err := loadConfigOrDefault()
			if err != nil {
				return err
			}
			if useMock {
				cfg.Provider.Name = "mock"
				cfg.Model = "mock-demo"
			}
			if profile == "" {
				profile = cfg.Provider.Name + "/" + cfg.Model
			}
			explicit := strings.TrimSpace(token)
			if explicit == "" {
				explicit = strings.TrimSpace(os.Getenv("HARNIX_SERVE_TOKEN"))
			}
			loopback := connect.AddrIsLoopback(addr)
			if !loopback && explicit == "" {
				return fmt.Errorf("non-loopback --addr requires --token or HARNIX_SERVE_TOKEN")
			}
			serveToken := explicit
			generated := false
			if serveToken == "" {
				serveToken, err = connect.NewServeToken()
				if err != nil {
					return err
				}
				generated = true
			}
			runFn := func(ctx context.Context, task string, meta map[string]any) (any, error) {
				_ = meta
				prov, err := provider.New(provider.Config{
					Name: cfg.Provider.Name, BaseURL: cfg.Provider.BaseURL,
					APIKey: cfg.Provider.APIKey, Model: cfg.Model,
				})
				if err != nil {
					return nil, err
				}
				wd := workDirFrom(cfg)
				reg := tools.NewRegistry(wd, harnixDirFrom(cfg)+"/blobs", cfg.Tools)
				reg.AutoYes = yesFlag
				if !yesFlag && isatty.IsTerminal(os.Stdin.Fd()) {
					reg.Ask = tools.DefaultTTYAsk
				}
				h, err := harness.New(harness.Options{
					WorkDir: wd, HarnixDir: harnixDirFrom(cfg), Config: cfg,
					Provider: prov, Model: cfg.Model, Tools: reg,
				})
				if err != nil {
					return nil, err
				}
				st, code := h.Run(ctx, task)
				return map[string]any{
					"ok": code == 0, "run_id": st.RunID, "status": st.Status,
					"exit_code": code, "cost_usd": st.TotalCost,
				}, nil
			}
			srv := connect.NewServer(addr, profile, runFn)
			srv.Token = serveToken
			if generated {
				fmt.Fprintf(os.Stderr, "harnix serve token=%s\n", serveToken)
			}
			fmt.Fprintf(os.Stderr, "harnix serve profile=%s addr=%s\n", profile, addr)
			return srv.Start(cmd.Context())
		},
	}
	cmd.Flags().StringVar(&addr, "addr", "127.0.0.1:7420", "listen address")
	cmd.Flags().StringVar(&profile, "profile", "", "profile name")
	cmd.Flags().BoolVar(&useMock, "mock", false, "serve with mock provider")
	cmd.Flags().StringVar(&token, "token", "", "bearer token (or HARNIX_SERVE_TOKEN); auto-generated on loopback")
	return cmd
}
