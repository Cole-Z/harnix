// Package tools implements the 4-tool minimal kernel: shell, read, patch, search.
package tools

import (
	"context"
	"encoding/json"
	"fmt"
	"path/filepath"
	"strings"

	"github.com/Cole-Z/harnix/internal/config"
	"github.com/Cole-Z/harnix/internal/provider"
)

// Decision is a policy verdict for a tool invocation.
type Decision string

const (
	DecisionAllow Decision = "allow"
	DecisionAsk   Decision = "ask"
	DecisionDeny  Decision = "deny"
)

// Result is the outcome of a tool execution.
type Result struct {
	Output       string `json:"output"`
	Error        string `json:"error,omitempty"`
	RawBytes     int    `json:"raw_bytes"`
	ContextBytes int    `json:"context_bytes"`
	BlobPath     string `json:"blob_path,omitempty"`
	Spilled      bool   `json:"spilled"`
}

// AskFunc is invoked when policy requires confirmation. Return true to allow.
type AskFunc func(name string, args map[string]any) bool

// Registry holds the built-in tools and policy.
type Registry struct {
	WorkDir  string
	BlobDir  string
	Policy   config.ToolPolicy
	Ask      AskFunc
	SpillMax int // bytes before spill; default 4KiB
}

// NewRegistry constructs a tool registry with defaults.
func NewRegistry(workDir, blobDir string, policy config.ToolPolicy) *Registry {
	return &Registry{
		WorkDir:  workDir,
		BlobDir:  blobDir,
		Policy:   policy,
		SpillMax: 4096,
	}
}

// Specs returns provider tool specs for the kernel tools.
func (r *Registry) Specs() []provider.ToolSpec {
	return []provider.ToolSpec{
		{
			Name:        "shell",
			Description: "Execute a shell command in the workspace. On Windows uses PowerShell; on Unix uses bash/sh.",
			Parameters: map[string]any{
				"type": "object",
				"properties": map[string]any{
					"command": map[string]any{"type": "string", "description": "Command to run"},
				},
				"required": []string{"command"},
			},
		},
		{
			Name:        "read",
			Description: "Read a text file from the workspace.",
			Parameters: map[string]any{
				"type": "object",
				"properties": map[string]any{
					"path": map[string]any{"type": "string"},
				},
				"required": []string{"path"},
			},
		},
		{
			Name:        "patch",
			Description: "Apply a unified diff patch to a file, or write full content when create=true.",
			Parameters: map[string]any{
				"type": "object",
				"properties": map[string]any{
					"path":    map[string]any{"type": "string"},
					"patch":   map[string]any{"type": "string", "description": "Unified diff or full content"},
					"create":  map[string]any{"type": "boolean"},
					"content": map[string]any{"type": "string"},
				},
				"required": []string{"path"},
			},
		},
		{
			Name:        "search",
			Description: "Search workspace files for a query string (literal substring match).",
			Parameters: map[string]any{
				"type": "object",
				"properties": map[string]any{
					"query": map[string]any{"type": "string"},
					"path":  map[string]any{"type": "string", "description": "Root path, default ."},
				},
				"required": []string{"query"},
			},
		},
	}
}

// Decide evaluates allow/ask/deny globs for a tool name.
func (r *Registry) Decide(name string) Decision {
	for _, g := range r.Policy.Deny {
		if matchGlob(g, name) {
			return DecisionDeny
		}
	}
	for _, g := range r.Policy.Ask {
		if matchGlob(g, name) {
			return DecisionAsk
		}
	}
	for _, g := range r.Policy.Allow {
		if matchGlob(g, name) {
			return DecisionAllow
		}
	}
	// Default deny unknown tools; allow listed kernel if policy empty.
	if len(r.Policy.Allow) == 0 && len(r.Policy.Deny) == 0 && len(r.Policy.Ask) == 0 {
		switch name {
		case "shell", "read", "patch", "search":
			return DecisionAllow
		}
	}
	return DecisionDeny
}

func matchGlob(pattern, name string) bool {
	ok, err := filepath.Match(pattern, name)
	return err == nil && ok
}

// Execute runs a tool call under policy and backpressure.
func (r *Registry) Execute(ctx context.Context, call provider.ToolCall) Result {
	dec := r.Decide(call.Name)
	if dec == DecisionDeny {
		return Result{Error: fmt.Sprintf("tool %q denied by policy", call.Name), ContextBytes: 0}
	}
	var args map[string]any
	if call.Arguments != "" {
		if err := json.Unmarshal([]byte(call.Arguments), &args); err != nil {
			return Result{Error: fmt.Sprintf("invalid arguments: %v", err)}
		}
	}
	if args == nil {
		args = map[string]any{}
	}
	if dec == DecisionAsk {
		if r.Ask == nil || !r.Ask(call.Name, args) {
			return Result{Error: fmt.Sprintf("tool %q declined by user", call.Name)}
		}
	}

	var res Result
	var err error
	switch call.Name {
	case "shell":
		cmd, _ := args["command"].(string)
		res, err = r.Shell(ctx, cmd)
	case "read":
		path, _ := args["path"].(string)
		res, err = r.Read(ctx, path)
	case "patch":
		res, err = r.Patch(ctx, args)
	case "search":
		query, _ := args["query"].(string)
		path, _ := args["path"].(string)
		res, err = r.Search(ctx, query, path)
	default:
		return Result{Error: fmt.Sprintf("unknown tool %q", call.Name)}
	}
	if err != nil && res.Error == "" {
		res.Error = err.Error()
	}
	return res
}

// ExternalSpecs converts connect-layer tool descriptors into provider specs.
func ExternalSpecs(name, desc string, params map[string]any) provider.ToolSpec {
	if params == nil {
		params = map[string]any{"type": "object", "properties": map[string]any{}}
	}
	return provider.ToolSpec{Name: name, Description: desc, Parameters: params}
}

// StringArg extracts a string from args.
func StringArg(args map[string]any, key string) string {
	v, _ := args[key].(string)
	return strings.TrimSpace(v)
}
