// Package config loads and validates declarative harnix.yaml configuration.
package config

import (
	"fmt"
	"os"
	"regexp"
	"strings"

	"gopkg.in/yaml.v3"

	"github.com/Cole-Z/harnix/internal/secrets"
)

const DefaultFilename = "harnix.yaml"

var envVarPattern = regexp.MustCompile(`\$\{([A-Za-z_][A-Za-z0-9_]*)\}`)

// Config is the top-level declarative configuration for a harnix workspace.
type Config struct {
	Version  string            `yaml:"version"`
	Provider ProviderConfig    `yaml:"provider"`
	Model    string            `yaml:"model"`
	Routing  []RouteRule       `yaml:"routing,omitempty"`
	Budgets  BudgetConfig      `yaml:"budgets"`
	Tools    ToolPolicy        `yaml:"tools"`
	MCP      []MCPServerConfig `yaml:"mcp,omitempty"`
	Peers    []PeerConfig      `yaml:"peers,omitempty"`
	Agents   []AgentConfig     `yaml:"agents,omitempty"`
	WorkDir  string            `yaml:"workdir,omitempty"`
}

// ProviderConfig selects and configures a model provider driver.
type ProviderConfig struct {
	Name    string `yaml:"name"` // openai | anthropic | google | mock
	BaseURL string `yaml:"base_url,omitempty"`
	APIKey  string `yaml:"api_key,omitempty"`
}

// RouteRule maps a prompt pattern to an alternate provider/model.
type RouteRule struct {
	Match    string `yaml:"match"`
	Provider string `yaml:"provider"`
	Model    string `yaml:"model"`
}

// BudgetConfig hard-caps a run.
type BudgetConfig struct {
	MaxSteps    int     `yaml:"max_steps"`
	MaxTokens   int     `yaml:"max_tokens"`
	MaxCostUSD  float64 `yaml:"max_cost_usd"`
	MaxWallSecs int     `yaml:"max_wall_s"`
}

// ToolPolicy controls which tools may run without prompting.
type ToolPolicy struct {
	Allow []string `yaml:"allow,omitempty"`
	Ask   []string `yaml:"ask,omitempty"`
	Deny  []string `yaml:"deny,omitempty"`
}

// MCPServerConfig describes an MCP peer (stdio or Streamable HTTP).
type MCPServerConfig struct {
	Name      string            `yaml:"name"`
	Transport string            `yaml:"transport"` // stdio | http
	Command   []string          `yaml:"command,omitempty"`
	URL       string            `yaml:"url,omitempty"`
	Env       map[string]string `yaml:"env,omitempty"`
}

// PeerConfig describes an A2A/ACP peer.
type PeerConfig struct {
	Name string `yaml:"name"`
	URL  string `yaml:"url"`
	Kind string `yaml:"kind"` // a2a | acp
}

// AgentConfig wraps an external CLI agent under the harness contract.
type AgentConfig struct {
	Name    string   `yaml:"name"`
	Command []string `yaml:"command"`
	Kind    string   `yaml:"kind"` // cli | subagent
}

// Default returns a sensible starter configuration.
func Default() *Config {
	return &Config{
		Version: "1",
		Provider: ProviderConfig{
			Name:   "openai",
			APIKey: "${OPENAI_API_KEY}",
		},
		Model: "gpt-4o-mini",
		Budgets: BudgetConfig{
			MaxSteps:    32,
			MaxTokens:   128000,
			MaxCostUSD:  1.0,
			MaxWallSecs: 600,
		},
		Tools: ToolPolicy{
			Allow: []string{"read", "search", "shell", "patch"},
			Ask:   []string{},
			Deny:  []string{},
		},
	}
}

// Load reads a YAML config file and expands ${ENV_VAR} placeholders.
func Load(path string) (*Config, error) {
	data, err := os.ReadFile(path)
	if err != nil {
		return nil, fmt.Errorf("read config: %w", err)
	}
	expanded := ExpandEnv(string(data))
	var cfg Config
	if err := yaml.Unmarshal([]byte(expanded), &cfg); err != nil {
		return nil, fmt.Errorf("parse config: %w", err)
	}
	if err := cfg.Validate(); err != nil {
		return nil, err
	}
	return &cfg, nil
}

// ExpandEnv replaces ${VAR} with os.Getenv("VAR"). Unset vars become empty.
func ExpandEnv(s string) string {
	return envVarPattern.ReplaceAllStringFunc(s, func(m string) string {
		sub := envVarPattern.FindStringSubmatch(m)
		if len(sub) != 2 {
			return m
		}
		return os.Getenv(sub[1])
	})
}

// Validate checks required fields and budget sanity.
func (c *Config) Validate() error {
	if c.Version == "" {
		c.Version = "1"
	}
	if c.Provider.Name == "" {
		return fmt.Errorf("provider.name is required")
	}
	switch strings.ToLower(c.Provider.Name) {
	case "openai", "anthropic", "google", "mock":
	default:
		return fmt.Errorf("unsupported provider: %s", c.Provider.Name)
	}
	if c.Model == "" && strings.ToLower(c.Provider.Name) != "mock" {
		return fmt.Errorf("model is required")
	}
	if c.Budgets.MaxSteps <= 0 {
		c.Budgets.MaxSteps = 32
	}
	if c.Budgets.MaxTokens <= 0 {
		c.Budgets.MaxTokens = 128000
	}
	if c.Budgets.MaxWallSecs <= 0 {
		c.Budgets.MaxWallSecs = 600
	}
	return nil
}

// Write writes the config as YAML to path, never persisting expanded secrets.
func (c *Config) Write(path string) error {
	cp := *c
	cp.Provider.APIKey = secrets.MaskEnvPlaceholder(c.Provider.APIKey)
	data, err := yaml.Marshal(&cp)
	if err != nil {
		return err
	}
	tmp, err := os.CreateTemp(".", ".harnix-cfg-*.tmp")
	if err != nil {
		return err
	}
	name := tmp.Name()
	if _, err := tmp.Write(data); err != nil {
		_ = tmp.Close()
		_ = os.Remove(name)
		return err
	}
	_ = tmp.Chmod(0o600)
	_ = tmp.Close()
	return os.Rename(name, path)
}

// DetectedProvider is the result of env sniffing.
type DetectedProvider struct {
	Name      string
	APIKeyEnv string
	BaseURL   string
	Model     string
}

// DetectProviderEnv inspects common provider env vars and suggests a config.
// OpenRouter/xAI are paired with the correct base URL (never api.openai.com).
func DetectProviderEnv() DetectedProvider {
	checks := []DetectedProvider{
		{Name: "openai", APIKeyEnv: "OPENROUTER_API_KEY", BaseURL: "https://openrouter.ai/api/v1", Model: "openrouter/auto"},
		{Name: "openai", APIKeyEnv: "XAI_API_KEY", BaseURL: "https://api.x.ai/v1", Model: "grok-2-latest"},
		{Name: "openai", APIKeyEnv: "OPENAI_API_KEY", BaseURL: "", Model: "gpt-4o-mini"},
		{Name: "anthropic", APIKeyEnv: "ANTHROPIC_API_KEY", BaseURL: "", Model: "claude-sonnet-4-20250514"},
		{Name: "google", APIKeyEnv: "GOOGLE_API_KEY", BaseURL: "", Model: "gemini-2.0-flash"},
	}
	for _, c := range checks {
		if os.Getenv(c.APIKeyEnv) != "" {
			return c
		}
	}
	return DetectedProvider{Name: "mock", Model: "mock-demo"}
}
