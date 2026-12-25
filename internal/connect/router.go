package connect

import (
	"context"
	"encoding/json"
	"fmt"
	"strings"

	"github.com/Cole-Z/harnix/internal/config"
	"github.com/Cole-Z/harnix/internal/provider"
	"github.com/Cole-Z/harnix/internal/tools"
)

// ToolRouter unifies MCP / CLI-agents / subagents / peers under the harness tool contract.
type ToolRouter struct {
	mcp    []*MCPClient
	agents []*CLIAgent
	subs   []*Subagent
	peers  []*A2AClient
	cfg    *config.Config
}

// NewToolRouter builds a router from config (connections are lazy).
func NewToolRouter(cfg *config.Config) *ToolRouter {
	r := &ToolRouter{cfg: cfg}
	if cfg == nil {
		return r
	}
	for _, m := range cfg.MCP {
		c := NewMCPClient(m.Name, m.Transport, m.Command, m.URL)
		for k, v := range m.Env {
			c.Env = append(c.Env, k+"="+v)
		}
		r.mcp = append(r.mcp, c)
	}
	for _, a := range cfg.Agents {
		switch strings.ToLower(a.Kind) {
		case "subagent":
			r.subs = append(r.subs, NewSubagent(a.Name, a.Command))
		default:
			r.agents = append(r.agents, NewCLIAgent(a.Name, a.Command))
		}
	}
	for _, p := range cfg.Peers {
		r.peers = append(r.peers, NewA2AClient(p.Name, p.URL, p.Kind))
	}
	return r
}

// ConnectAll initializes MCP clients.
func (r *ToolRouter) ConnectAll(ctx context.Context) error {
	for _, c := range r.mcp {
		if err := c.Connect(ctx); err != nil {
			return fmt.Errorf("mcp %s: %w", c.Name, err)
		}
	}
	return nil
}

// Close closes MCP clients.
func (r *ToolRouter) Close() {
	for _, c := range r.mcp {
		_ = c.Close()
	}
}

// Specs returns external tool specs (including tool_search when lazy).
func (r *ToolRouter) Specs() []provider.ToolSpec {
	var out []provider.ToolSpec
	for _, c := range r.mcp {
		out = append(out, c.Specs()...)
	}
	for _, a := range r.agents {
		out = append(out, provider.ToolSpec{
			Name: "agent_" + a.Name, Description: "Delegate to CLI agent " + a.Name,
			Parameters: map[string]any{"type": "object", "properties": map[string]any{
				"prompt": map[string]any{"type": "string"},
			}, "required": []string{"prompt"}},
		})
	}
	for _, s := range r.subs {
		out = append(out, provider.ToolSpec{
			Name: "subagent_" + s.Name, Description: "Delegate to local subagent " + s.Name,
			Parameters: map[string]any{"type": "object", "properties": map[string]any{
				"task": map[string]any{"type": "string"},
			}, "required": []string{"task"}},
		})
	}
	for _, p := range r.peers {
		out = append(out, provider.ToolSpec{
			Name: "peer_" + p.Name, Description: "Send task to A2A/ACP peer " + p.Name,
			Parameters: map[string]any{"type": "object", "properties": map[string]any{
				"task": map[string]any{"type": "string"},
			}, "required": []string{"task"}},
		})
	}
	return out
}

// Execute runs an external tool call.
func (r *ToolRouter) Execute(ctx context.Context, call provider.ToolCall) tools.Result {
	var args map[string]any
	_ = json.Unmarshal([]byte(call.Arguments), &args)
	if args == nil {
		args = map[string]any{}
	}

	if call.Name == "tool_search" {
		q, _ := args["query"].(string)
		var hits []ToolDesc
		var activated []provider.ToolSpec
		for _, c := range r.mcp {
			found := c.ToolSearch(q)
			hits = append(hits, found...)
			var names []string
			for _, t := range found {
				names = append(names, t.Name)
			}
			activated = append(activated, c.ActivateTools(names)...)
		}
		b, _ := json.Marshal(map[string]any{"matches": hits, "activated": activated})
		return tools.Result{Output: string(b), RawBytes: len(b), ContextBytes: len(b)}
	}

	for _, c := range r.mcp {
		if c.IsLazy() {
			activated := false
			for _, sp := range c.ActivatedSpecs() {
				if sp.Name == call.Name {
					activated = true
					break
				}
			}
			if !activated {
				continue
			}
			out, err := c.CallTool(ctx, call.Name, args)
			if err != nil {
				return tools.Result{Output: out, Error: err.Error(), RawBytes: len(out), ContextBytes: len(out)}
			}
			return tools.Result{Output: out, RawBytes: len(out), ContextBytes: len(out)}
		}
		for _, t := range c.Tools() {
			if t.Name == call.Name {
				out, err := c.CallTool(ctx, call.Name, args)
				if err != nil {
					return tools.Result{Output: out, Error: err.Error(), RawBytes: len(out), ContextBytes: len(out)}
				}
				return tools.Result{Output: out, RawBytes: len(out), ContextBytes: len(out)}
			}
		}
	}

	if strings.HasPrefix(call.Name, "agent_") {
		name := strings.TrimPrefix(call.Name, "agent_")
		prompt, _ := args["prompt"].(string)
		for _, a := range r.agents {
			if a.Name == name {
				res, err := a.Run(ctx, prompt)
				if err != nil {
					return tools.Result{Error: err.Error()}
				}
				return tools.Result{Output: res.Output, Error: res.Error, RawBytes: len(res.Output), ContextBytes: len(res.Output)}
			}
		}
	}
	if strings.HasPrefix(call.Name, "subagent_") {
		name := strings.TrimPrefix(call.Name, "subagent_")
		task, _ := args["task"].(string)
		for _, s := range r.subs {
			if s.Name == name {
				res, err := s.Delegate(ctx, HandoffPacket{TraceID: "sub", Task: task})
				if err != nil {
					return tools.Result{Error: err.Error()}
				}
				return tools.Result{Output: res.Output, Error: res.Error, RawBytes: len(res.Output), ContextBytes: len(res.Output)}
			}
		}
	}
	if strings.HasPrefix(call.Name, "peer_") {
		name := strings.TrimPrefix(call.Name, "peer_")
		task, _ := args["task"].(string)
		for _, p := range r.peers {
			if p.Name == name {
				raw, err := p.SendTask(ctx, task, nil)
				if err != nil {
					return tools.Result{Error: err.Error()}
				}
				return tools.Result{Output: string(raw), RawBytes: len(raw), ContextBytes: len(raw)}
			}
		}
	}
	return tools.Result{Error: fmt.Sprintf("unknown external tool %q", call.Name)}
}
