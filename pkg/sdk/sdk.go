// Package sdk is a compact public Go embedding API for harnix.
// It does not expose internal/* types to external consumers.
package sdk

import (
	"context"
	"path/filepath"
	"time"
)

// Config is the public embedding configuration.
type Config struct {
	Provider  string
	BaseURL   string
	APIKey    string
	Model     string
	WorkDir   string
	MaxSteps  int
	MaxTokens int
	MaxCostUSD float64
	MaxWallSecs int
	System    string
	AutoYes   bool
	ResumeID  string
	TraceID   string
}

// Usage is normalized token accounting.
type Usage struct {
	InputTokens         int
	CachedTokens        int
	CacheCreationTokens int
	OutputTokens        int
	ReasoningTokens     int
}

// Event is a public run event.
type Event struct {
	TS       time.Time
	Type     string
	RunID    string
	TraceID  string
	Step     int
	Seq      int64
	Payload  map[string]any
}

// Result is the outcome of an embedded run.
type Result struct {
	RunID        string
	TraceID      string
	Status       string
	ExitCode     int
	Steps        int
	CostUSD      float64
	CostEstimated bool
	Usage        Usage
	LastError    string
	ToolErrors   int
	Retries      int
}

// Listener receives live events.
type Listener func(Event)

// Provider is an optional custom model backend. When nil, Config.Provider is used.
type Provider interface {
	Name() string
	Chat(ctx context.Context, model string, messages []Message, tools []ToolSpec) (<-chan StreamEvent, error)
}

// Message is a public chat message.
type Message struct {
	Role       string
	Content    string
	ToolCalls  []ToolCall
	ToolCallID string
	Name       string
}

// ToolCall is a public tool invocation.
type ToolCall struct {
	ID        string
	Name      string
	Arguments string
}

// ToolSpec describes a tool schema.
type ToolSpec struct {
	Name        string
	Description string
	Parameters  map[string]any
}

// StreamEvent is a public streaming unit.
type StreamEvent struct {
	Type         string
	Text         string
	ToolCall     *ToolCall
	Usage        *Usage
	Error        string
	FinishReason string
}

// DefaultConfig returns a mock-ready starter config.
func DefaultConfig() Config {
	return Config{
		Provider:    "mock",
		Model:       "mock-demo",
		MaxSteps:    32,
		MaxTokens:   128000,
		MaxCostUSD:  1.0,
		MaxWallSecs: 600,
	}
}

// Run executes a prompt with the public SDK (implementation in run_internal.go).
func Run(ctx context.Context, prompt string, cfg Config, opts ...Option) (*Result, error) {
	o := options{}
	for _, fn := range opts {
		fn(&o)
	}
	return runInternal(ctx, prompt, cfg, o)
}

// Option configures a Run.
type Option func(*options)

type options struct {
	listener Listener
	provider Provider
}

// WithListener attaches a live event listener.
func WithListener(l Listener) Option {
	return func(o *options) { o.listener = l }
}

// WithProvider injects a custom provider.
func WithProvider(p Provider) Option {
	return func(o *options) { o.provider = p }
}

// WorkDir resolves the effective work directory.
func (c Config) resolveWorkDir() string {
	if c.WorkDir != "" {
		return c.WorkDir
	}
	return "."
}

func (c Config) harnixDir() string {
	return filepath.Join(c.resolveWorkDir(), ".harnix")
}
