// Package harness implements the deterministic Model → Tool(s) → Policy/Budget → Checkpoint
// state machine with resumable, replayable runs.
package harness

import (
	"context"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"time"

	"github.com/google/uuid"

	"github.com/Cole-Z/harnix/internal/config"
	"github.com/Cole-Z/harnix/internal/provider"
	"github.com/Cole-Z/harnix/internal/tools"
)

// Exit codes.
const (
	ExitOK           = 0
	ExitFail         = 1
	ExitConfig       = 2
	ExitBudgetOrLoop = 3
)

// EventType for append-only run events.
type EventType string

const (
	EventRunStart      EventType = "run_start"
	EventStepStart     EventType = "step_start"
	EventModelDelta    EventType = "model_delta"
	EventModelDone     EventType = "model_done"
	EventToolStart     EventType = "tool_start"
	EventToolEnd       EventType = "tool_end"
	EventBudgetTrip    EventType = "budget_trip"
	EventLoopDetected  EventType = "loop_detected"
	EventRunEnd        EventType = "run_end"
	EventError         EventType = "error"
	EventSubagentStart EventType = "subagent_start"
	EventSubagentEnd   EventType = "subagent_end"
)

// Event is one append-only JSONL record.
type Event struct {
	TS        time.Time      `json:"ts"`
	Type      EventType      `json:"type"`
	RunID     string         `json:"run_id"`
	TraceID   string         `json:"trace_id,omitempty"`
	Step      int            `json:"step,omitempty"`
	Payload   map[string]any `json:"payload,omitempty"`
}

// State is compaction-safe structured run state.
type State struct {
	RunID       string              `json:"run_id"`
	TraceID     string              `json:"trace_id"`
	Status      string              `json:"status"` // running|done|failed|budget|loop
	ExitCode    int                 `json:"exit_code"`
	Provider    string              `json:"provider"`
	Model       string              `json:"model"`
	Prompt      string              `json:"prompt"`
	StartedAt   time.Time           `json:"started_at"`
	EndedAt     time.Time           `json:"ended_at,omitempty"`
	Step        int                 `json:"step"`
	Messages    []provider.Message  `json:"messages"`
	TotalUsage  provider.Usage      `json:"total_usage"`
	TotalCost   float64             `json:"total_cost_usd"`
	ToolErrors  int                 `json:"tool_errors"`
	SpilledBytes int64              `json:"spilled_bytes_saved"`
	LastError   string              `json:"last_error,omitempty"`
	CallFingerprints []string       `json:"call_fingerprints,omitempty"`
}

// Listener receives live events (TUI / JSON stream).
type Listener func(Event)

// CostFunc estimates USD cost from usage.
type CostFunc func(provider, model string, u provider.Usage) float64

// Options configures a harness run.
type Options struct {
	WorkDir   string
	HarnixDir string // usually .harnix
	Config    *config.Config
	Provider  provider.Provider
	Model     string
	Tools     *tools.Registry
	Listener  Listener
	CostOf    CostFunc
	System    string
	ResumeID  string
	TraceID   string
}

// Harness is the run state machine.
type Harness struct {
	opts   Options
	state  *State
	store  *Store
}

// New creates a harness.
func New(opts Options) (*Harness, error) {
	if opts.WorkDir == "" {
		wd, _ := os.Getwd()
		opts.WorkDir = wd
	}
	if opts.HarnixDir == "" {
		opts.HarnixDir = filepath.Join(opts.WorkDir, ".harnix")
	}
	if opts.CostOf == nil {
		opts.CostOf = DefaultCost
	}
	if opts.System == "" {
		opts.System = "You are harnix, a concise coding agent. Use tools when needed. Prefer small, correct steps."
	}
	store, err := NewStore(opts.HarnixDir)
	if err != nil {
		return nil, err
	}
	return &Harness{opts: opts, store: store}, nil
}

// Run executes a prompt (or resumes) until done / fail / budget / loop.
func (h *Harness) Run(ctx context.Context, prompt string) (*State, int) {
	if h.opts.ResumeID != "" {
		st, err := h.store.LoadState(h.opts.ResumeID)
		if err != nil {
			h.emit(Event{Type: EventError, Payload: map[string]any{"error": err.Error()}})
			return &State{Status: "failed", ExitCode: ExitFail, LastError: err.Error()}, ExitFail
		}
		h.state = st
		prompt = st.Prompt
	} else {
		id := uuid.NewString()
		trace := h.opts.TraceID
		if trace == "" {
			trace = id
		}
		h.state = &State{
			RunID:     id,
			TraceID:   trace,
			Status:    "running",
			Provider:  h.opts.Provider.Name(),
			Model:     h.opts.Model,
			Prompt:    prompt,
			StartedAt: time.Now().UTC(),
			Messages: []provider.Message{
				{Role: provider.RoleSystem, Content: h.opts.System},
				{Role: provider.RoleUser, Content: prompt},
			},
		}
		if err := h.store.InitRun(h.state); err != nil {
			return &State{Status: "failed", ExitCode: ExitFail, LastError: err.Error()}, ExitFail
		}
		h.emit(Event{Type: EventRunStart, Payload: map[string]any{
			"provider": h.state.Provider, "model": h.state.Model, "prompt": prompt,
		}})
	}

	budgets := h.opts.Config.Budgets
	deadline := h.state.StartedAt.Add(time.Duration(budgets.MaxWallSecs) * time.Second)
	if h.opts.ResumeID != "" {
		deadline = time.Now().UTC().Add(time.Duration(budgets.MaxWallSecs) * time.Second)
	}

	for {
		if err := ctx.Err(); err != nil {
			return h.finish("failed", ExitFail, err.Error())
		}
		if time.Now().UTC().After(deadline) {
			h.emit(Event{Type: EventBudgetTrip, Payload: map[string]any{"reason": "max_wall_s"}})
			return h.finish("budget", ExitBudgetOrLoop, "max_wall_s exceeded")
		}
		if h.state.Step >= budgets.MaxSteps {
			h.emit(Event{Type: EventBudgetTrip, Payload: map[string]any{"reason": "max_steps", "step": h.state.Step}})
			return h.finish("budget", ExitBudgetOrLoop, "max_steps exceeded")
		}
		if totalTokens(h.state.TotalUsage) >= budgets.MaxTokens {
			h.emit(Event{Type: EventBudgetTrip, Payload: map[string]any{"reason": "max_tokens"}})
			return h.finish("budget", ExitBudgetOrLoop, "max_tokens exceeded")
		}
		if budgets.MaxCostUSD > 0 && h.state.TotalCost >= budgets.MaxCostUSD {
			h.emit(Event{Type: EventBudgetTrip, Payload: map[string]any{"reason": "max_cost_usd", "cost": h.state.TotalCost}})
			return h.finish("budget", ExitBudgetOrLoop, "max_cost_usd exceeded")
		}

		h.state.Step++
		step := h.state.Step
		h.emit(Event{Type: EventStepStart, Step: step})
		_ = h.checkpoint()

		specs := h.opts.Tools.Specs()
		req := provider.ChatRequest{
			Model:    h.opts.Model,
			Messages: h.state.Messages,
			Tools:    specs,
		}
		ch, err := h.opts.Provider.ChatStream(ctx, req)
		if err != nil {
			return h.finish("failed", ExitFail, err.Error())
		}

		var text string
		var toolCalls []provider.ToolCall
		toolIdx := map[string]int{}
		var usage provider.Usage
		var ttft, latency int64

		for ev := range ch {
			switch ev.Type {
			case provider.EventTextDelta:
				text += ev.Text
				h.emit(Event{Type: EventModelDelta, Step: step, Payload: map[string]any{"text": ev.Text}})
			case provider.EventToolCallStart:
				if ev.ToolCall != nil {
					toolIdx[ev.ToolCall.ID] = len(toolCalls)
					toolCalls = append(toolCalls, *ev.ToolCall)
				}
			case provider.EventToolCallDelta:
				if ev.ToolCall != nil {
					if i, ok := toolIdx[ev.ToolCall.ID]; ok {
						toolCalls[i].Arguments += ev.ToolCall.Arguments
						if ev.ToolCall.Name != "" {
							toolCalls[i].Name = ev.ToolCall.Name
						}
					}
				}
			case provider.EventToolCallEnd:
				if ev.ToolCall != nil {
					if i, ok := toolIdx[ev.ToolCall.ID]; ok && ev.ToolCall.Arguments != "" && toolCalls[i].Arguments == "" {
						toolCalls[i].Arguments = ev.ToolCall.Arguments
					}
				}
			case provider.EventUsage:
				if ev.Usage != nil {
					usage = *ev.Usage
				}
				ttft = ev.TTFTMs
				latency = ev.LatencyMs
			case provider.EventError:
				return h.finish("failed", ExitFail, ev.Error)
			}
		}

		h.state.TotalUsage = addUsage(h.state.TotalUsage, usage)
		cost := h.opts.CostOf(h.state.Provider, h.state.Model, usage)
		h.state.TotalCost += cost
		h.emit(Event{Type: EventModelDone, Step: step, Payload: map[string]any{
			"text": text, "tool_calls": len(toolCalls),
			"usage": usage, "cost_usd": cost, "ttft_ms": ttft, "latency_ms": latency,
		}})

		asst := provider.Message{Role: provider.RoleAssistant, Content: text, ToolCalls: toolCalls}
		h.state.Messages = append(h.state.Messages, asst)

		if len(toolCalls) == 0 {
			return h.finish("done", ExitOK, "")
		}

		for _, tc := range toolCalls {
			fp := fingerprint(tc)
			h.state.CallFingerprints = append(h.state.CallFingerprints, fp)
			if loopDetected(h.state.CallFingerprints) {
				h.emit(Event{Type: EventLoopDetected, Step: step, Payload: map[string]any{"fingerprint": fp}})
				return h.finish("loop", ExitBudgetOrLoop, "repeated tool-call loop detected")
			}
			h.emit(Event{Type: EventToolStart, Step: step, Payload: map[string]any{
				"name": tc.Name, "id": tc.ID, "arguments": tc.Arguments,
			}})
			res := h.opts.Tools.Execute(ctx, tc)
			if res.Error != "" {
				h.state.ToolErrors++
			}
			if res.Spilled {
				saved := res.RawBytes - res.ContextBytes
				if saved > 0 {
					h.state.SpilledBytes += int64(saved)
				}
			}
			h.emit(Event{Type: EventToolEnd, Step: step, Payload: map[string]any{
				"name": tc.Name, "id": tc.ID, "error": res.Error,
				"raw_bytes": res.RawBytes, "context_bytes": res.ContextBytes,
				"spilled": res.Spilled, "blob_path": res.BlobPath,
				"output_preview": truncate(res.Output, 500),
			}})
			out := res.Output
			if res.Error != "" {
				out = fmt.Sprintf("ERROR: %s\n%s", res.Error, out)
			}
			h.state.Messages = append(h.state.Messages, provider.Message{
				Role:       provider.RoleTool,
				ToolCallID: tc.ID,
				Name:       tc.Name,
				Content:    out,
			})
		}
		_ = h.checkpoint()
	}
}

func (h *Harness) finish(status string, code int, errMsg string) (*State, int) {
	h.state.Status = status
	h.state.ExitCode = code
	h.state.LastError = errMsg
	h.state.EndedAt = time.Now().UTC()
	h.emit(Event{Type: EventRunEnd, Payload: map[string]any{
		"status": status, "exit_code": code, "error": errMsg,
		"steps": h.state.Step, "cost_usd": h.state.TotalCost,
		"usage": h.state.TotalUsage, "tool_errors": h.state.ToolErrors,
		"spilled_bytes_saved": h.state.SpilledBytes,
	}})
	_ = h.checkpoint()
	return h.state, code
}

func (h *Harness) checkpoint() error {
	return h.store.SaveState(h.state)
}

func (h *Harness) emit(ev Event) {
	ev.TS = time.Now().UTC()
	ev.RunID = h.state.RunID
	ev.TraceID = h.state.TraceID
	_ = h.store.AppendEvent(h.state.RunID, ev)
	if h.opts.Listener != nil {
		h.opts.Listener(ev)
	}
}

// State returns current state (may be nil before Run).
func (h *Harness) State() *State { return h.state }

// Store exposes the underlying store.
func (h *Harness) Store() *Store { return h.store }

func totalTokens(u provider.Usage) int {
	return u.InputTokens + u.OutputTokens + u.ReasoningTokens
}

func addUsage(a, b provider.Usage) provider.Usage {
	return provider.Usage{
		InputTokens:     a.InputTokens + b.InputTokens,
		CachedTokens:    a.CachedTokens + b.CachedTokens,
		OutputTokens:    a.OutputTokens + b.OutputTokens,
		ReasoningTokens: a.ReasoningTokens + b.ReasoningTokens,
	}
}

func fingerprint(tc provider.ToolCall) string {
	return tc.Name + "|" + tc.Arguments
}

// loopDetected trips when the same fingerprint appears 3 times in a row
// or 4 times in the last 8 calls.
func loopDetected(fps []string) bool {
	n := len(fps)
	if n >= 3 {
		if fps[n-1] == fps[n-2] && fps[n-2] == fps[n-3] {
			return true
		}
	}
	if n >= 4 {
		window := fps
		if n > 8 {
			window = fps[n-8:]
		}
		counts := map[string]int{}
		for _, f := range window {
			counts[f]++
			if counts[f] >= 4 {
				return true
			}
		}
	}
	return false
}

func truncate(s string, n int) string {
	if len(s) <= n {
		return s
	}
	return s[:n] + "…"
}

// MarshalEvent is a helper for JSON listeners.
func MarshalEvent(ev Event) []byte {
	b, _ := json.Marshal(ev)
	return b
}
