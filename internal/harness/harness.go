// Package harness implements the deterministic Model → Tool(s) → Policy/Budget → Checkpoint
// state machine with resumable, replayable, event-sourced runs.
package harness

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/google/uuid"

	"github.com/Cole-Z/harnix/internal/config"
	"github.com/Cole-Z/harnix/internal/provider"
	"github.com/Cole-Z/harnix/internal/secrets"
	"github.com/Cole-Z/harnix/internal/tools"
)

const (
	ExitOK           = 0
	ExitFail         = 1
	ExitConfig       = 2
	ExitBudgetOrLoop = 3
)

type EventType string

const (
	EventRunStart      EventType = "run_start"
	EventRunResume     EventType = "run_resume"
	EventStepStart     EventType = "step_start"
	EventModelDelta    EventType = "model_delta"
	EventModelDone     EventType = "model_done"
	EventToolStart     EventType = "tool_start"
	EventToolEnd       EventType = "tool_end"
	EventBudgetTrip    EventType = "budget_trip"
	EventLoopDetected  EventType = "loop_detected"
	EventCompaction    EventType = "compaction"
	EventRunEnd        EventType = "run_end"
	EventError         EventType = "error"
	EventSubagentStart EventType = "subagent_start"
	EventSubagentEnd   EventType = "subagent_end"
)

// Event is one append-only JSONL record.
type Event struct {
	TS      time.Time      `json:"ts"`
	Seq     int64          `json:"seq"`
	Type    EventType      `json:"type"`
	RunID   string         `json:"run_id"`
	TraceID string         `json:"trace_id,omitempty"`
	Step    int            `json:"step,omitempty"`
	Payload map[string]any `json:"payload,omitempty"`
}

// State is compaction-safe structured run state (folded from events).
type State struct {
	RunID            string             `json:"run_id"`
	TraceID          string             `json:"trace_id"`
	Status           string             `json:"status"`
	ExitCode         int                `json:"exit_code"`
	Provider         string             `json:"provider"`
	Model            string             `json:"model"`
	Prompt           string             `json:"prompt"`
	StartedAt        time.Time          `json:"started_at"`
	EndedAt          time.Time          `json:"ended_at,omitempty"`
	ElapsedWallMs    int64              `json:"elapsed_wall_ms"`
	Step             int                `json:"step"`
	Seq              int64              `json:"seq"`
	Messages         []provider.Message `json:"messages"`
	TotalUsage       provider.Usage     `json:"total_usage"`
	TotalCost        float64            `json:"total_cost_usd"`
	CostEstimated    bool               `json:"cost_estimated"`
	ToolErrors       int                `json:"tool_errors"`
	Retries          int                `json:"retries"`
	SpilledBytes     int64              `json:"spilled_bytes_saved"`
	LastError        string             `json:"last_error,omitempty"`
	CallFingerprints []string           `json:"call_fingerprints,omitempty"`
}

type Listener func(Event)

type CostFunc func(provider, model string, u provider.Usage) (float64, bool)

// ExternalTools optionally extends the kernel with MCP/agents/peers.
type ExternalTools interface {
	Specs() []provider.ToolSpec
	Execute(ctx context.Context, call provider.ToolCall) tools.Result
}

type Options struct {
	WorkDir   string
	HarnixDir string
	Config    *config.Config
	Provider  provider.Provider
	Model     string
	Tools     *tools.Registry
	External  ExternalTools
	Listener  Listener
	CostOf    CostFunc
	System    string
	ResumeID  string
	TraceID   string
	// RunID forces the run identifier when starting a new run (daemon mode).
	RunID string
	// SeedMessages continues a multi-turn chat: when set (and ResumeID empty),
	// the harness starts with these messages plus the new user prompt.
	SeedMessages []provider.Message
}

type Harness struct {
	opts  Options
	state *State
	store *Store
}

func New(opts Options) (*Harness, error) {
	if opts.WorkDir == "" {
		wd, _ := os.Getwd()
		opts.WorkDir = wd
	}
	if opts.HarnixDir == "" {
		opts.HarnixDir = filepath.Join(opts.WorkDir, ".harnix")
	}
	if opts.CostOf == nil {
		opts.CostOf = CostOf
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

func (h *Harness) Run(ctx context.Context, prompt string) (*State, int) {
	budgets := h.opts.Config.Budgets

	if h.opts.ResumeID != "" {
		if err := SafeRunID(h.opts.ResumeID); err != nil {
			return &State{Status: "failed", ExitCode: ExitFail, LastError: err.Error()}, ExitFail
		}
		st, err := h.store.LoadState(h.opts.ResumeID)
		if err != nil {
			msg := secrets.Redact(err.Error())
			return &State{Status: "failed", ExitCode: ExitFail, LastError: msg}, ExitFail
		}
		h.state = st
		switch st.Status {
		case "done", "failed", "canceled", "truncated":
			return st, st.ExitCode
		case "budget", "loop":
			// Explicit --resume after raising budgets / fixing policy may continue.
			h.state.Status = "running"
			h.state.LastError = ""
			h.state.ExitCode = 0
		}
		synthesizeDanglingToolResults(h.state)
		h.emit(Event{Type: EventRunResume, Payload: map[string]any{"step": h.state.Step, "elapsed_wall_ms": h.state.ElapsedWallMs}})
		_ = prompt // resume continues from checkpoint messages; CLI prompt ignored
	} else {
		id := h.opts.RunID
		if id == "" {
			id = uuid.NewString()
		} else if err := SafeRunID(id); err != nil {
			return &State{Status: "failed", ExitCode: ExitFail, LastError: err.Error()}, ExitFail
		}
		trace := h.opts.TraceID
		if trace == "" {
			trace = strings.ReplaceAll(id, "-", "")
		}
		msgs := h.opts.SeedMessages
		if len(msgs) == 0 {
			msgs = []provider.Message{
				{Role: provider.RoleSystem, Content: h.opts.System},
				{Role: provider.RoleUser, Content: prompt},
			}
		} else {
			msgs = append(append([]provider.Message{}, msgs...), provider.Message{
				Role: provider.RoleUser, Content: prompt,
			})
		}
		h.state = &State{
			RunID: id, TraceID: trace, Status: "running",
			Provider: h.opts.Provider.Name(), Model: h.opts.Model, Prompt: prompt,
			StartedAt: time.Now().UTC(),
			Messages:  msgs,
			CostEstimated: true,
		}
		if err := h.store.InitRun(h.state); err != nil {
			return &State{Status: "failed", ExitCode: ExitFail, LastError: err.Error()}, ExitFail
		}
		h.emit(Event{Type: EventRunStart, Payload: map[string]any{
			"provider": h.state.Provider, "model": h.state.Model, "prompt": prompt,
		}})
	}

	remaining := time.Duration(budgets.MaxWallSecs)*time.Second - time.Duration(h.state.ElapsedWallMs)*time.Millisecond
	if remaining <= 0 {
		h.emit(Event{Type: EventBudgetTrip, Payload: map[string]any{"reason": "max_wall_s"}})
		return h.finish("budget", ExitBudgetOrLoop, "max_wall_s exceeded")
	}
	deadline := time.Now().Add(remaining)
	ctx, cancel := context.WithDeadline(ctx, deadline)
	defer cancel()
	wallStart := time.Now()

	for {
		h.state.ElapsedWallMs += time.Since(wallStart).Milliseconds()
		wallStart = time.Now()

		if err := ctx.Err(); err != nil {
			if errors.Is(err, context.DeadlineExceeded) {
				h.emit(Event{Type: EventBudgetTrip, Payload: map[string]any{"reason": "max_wall_s"}})
				return h.finish("budget", ExitBudgetOrLoop, "max_wall_s exceeded")
			}
			return h.finish("failed", ExitFail, err.Error())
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

		// Context compaction heuristic near token budget.
		if budgets.MaxTokens > 0 && totalTokens(h.state.TotalUsage) > budgets.MaxTokens*8/10 {
			h.compactContext()
		}

		h.state.Step++
		step := h.state.Step
		h.emit(Event{Type: EventStepStart, Step: step})
		_ = h.checkpoint()

		specs := h.toolSpecs()
		req := provider.ChatRequest{Model: h.opts.Model, Messages: h.state.Messages, Tools: specs}
		ch, err := h.opts.Provider.ChatStream(ctx, req)
		if err != nil {
			var ae *provider.AuthError
			if errors.As(err, &ae) || isAuthMsg(err.Error()) {
				return h.finish("failed", ExitConfig, secrets.Redact(err.Error()))
			}
			return h.finish("failed", ExitFail, secrets.Redact(err.Error()))
		}

		var text string
		var toolCalls []provider.ToolCall
		toolIdx := map[string]int{}
		var usage provider.Usage
		var ttft, latency int64
		var finish string
		var thoughtSig string

		for ev := range ch {
			switch ev.Type {
			case provider.EventTextDelta:
				text += ev.Text
				h.emit(Event{Type: EventModelDelta, Step: step, Payload: map[string]any{"text": ev.Text}})
			case provider.EventToolCallStart:
				if ev.ToolCall != nil {
					toolIdx[ev.ToolCall.ID] = len(toolCalls)
					toolCalls = append(toolCalls, *ev.ToolCall)
					if ev.ToolCall.ThoughtSignature != "" {
						thoughtSig = ev.ToolCall.ThoughtSignature
					}
				}
			case provider.EventToolCallDelta:
				if ev.ToolCall != nil {
					if i, ok := toolIdx[ev.ToolCall.ID]; ok {
						toolCalls[i].Arguments += ev.ToolCall.Arguments
						if ev.ToolCall.Name != "" {
							toolCalls[i].Name = ev.ToolCall.Name
						}
						if ev.ToolCall.ThoughtSignature != "" {
							toolCalls[i].ThoughtSignature = ev.ToolCall.ThoughtSignature
							thoughtSig = ev.ToolCall.ThoughtSignature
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
				if ev.Retries > h.state.Retries {
					h.state.Retries = ev.Retries
				}
			case provider.EventRetry:
				h.state.Retries++
			case provider.EventError:
				msg := secrets.Redact(ev.Error)
				if isAuthMsg(msg) {
					return h.finish("failed", ExitConfig, msg)
				}
				return h.finish("failed", ExitFail, msg)
			case provider.EventDone:
				finish = ev.FinishReason
			}
		}

		h.state.TotalUsage = addUsage(h.state.TotalUsage, usage)
		cost, ok := h.opts.CostOf(h.state.Provider, h.state.Model, usage)
		if ok {
			h.state.TotalCost += cost
		} else {
			h.state.CostEstimated = false
		}
		h.emit(Event{Type: EventModelDone, Step: step, Payload: map[string]any{
			"text": text, "tool_calls": len(toolCalls), "usage": usage, "cost_usd": cost,
			"cost_estimated": ok, "ttft_ms": ttft, "latency_ms": latency, "finish_reason": finish,
		}})

		asst := provider.Message{Role: provider.RoleAssistant, Content: text, ToolCalls: toolCalls, ThoughtSignature: thoughtSig}
		h.state.Messages = append(h.state.Messages, asst)

		if isTruncated(finish) {
			return h.finish("truncated", ExitFail, fmt.Sprintf("model truncated (finish_reason=%s)", finish))
		}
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
			res := h.executeTool(ctx, tc)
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
				"spilled": res.Spilled, "blob_path": res.BlobPath, "blob_hash": res.BlobHash,
				"output_preview": truncate(res.Output, 500),
			}})
			out := res.Output
			if res.Error != "" {
				out = fmt.Sprintf("ERROR: %s\n%s", res.Error, out)
			}
			h.state.Messages = append(h.state.Messages, provider.Message{
				Role: provider.RoleTool, ToolCallID: tc.ID, Name: tc.Name, Content: out,
			})
			_ = h.checkpoint()
		}
	}
}

func (h *Harness) toolSpecs() []provider.ToolSpec {
	specs := h.opts.Tools.Specs()
	if h.opts.External != nil {
		specs = append(specs, h.opts.External.Specs()...)
	}
	return specs
}

func (h *Harness) executeTool(ctx context.Context, tc provider.ToolCall) tools.Result {
	switch tc.Name {
	case "shell", "read", "patch", "search":
		return h.opts.Tools.Execute(ctx, tc)
	default:
		if h.opts.Tools != nil {
			if res, ok := h.opts.Tools.Authorize(ctx, tc); !ok {
				return res
			}
		}
		if h.opts.External != nil {
			return h.sanitizeExternal(h.opts.External.Execute(ctx, tc))
		}
		return tools.Result{Error: fmt.Sprintf("unknown tool %q", tc.Name)}
	}
}

func (h *Harness) sanitizeExternal(res tools.Result) tools.Result {
	res.Output = secrets.Redact(res.Output)
	res.Error = secrets.Redact(res.Error)
	blobDir := ""
	spill := 4096
	if h.opts.Tools != nil {
		blobDir = h.opts.Tools.BlobDir
		if h.opts.Tools.SpillMax > 0 {
			spill = h.opts.Tools.SpillMax
		}
	}
	bp := tools.ApplyBackpressure(blobDir, []byte(res.Output), spill)
	res.Output = bp.Output
	res.RawBytes = bp.RawBytes
	res.ContextBytes = bp.ContextBytes
	res.BlobPath = bp.BlobPath
	res.BlobHash = bp.BlobHash
	res.Spilled = bp.Spilled
	return res
}

func (h *Harness) compactContext() {
	// Keep system + last user + trailing tool/assistant turns (last ~12 messages).
	msgs := h.state.Messages
	if len(msgs) <= 14 {
		return
	}
	keep := make([]provider.Message, 0, 14)
	if len(msgs) > 0 && msgs[0].Role == provider.RoleSystem {
		keep = append(keep, msgs[0])
		msgs = msgs[1:]
	}
	dropped := len(msgs) - 12
	if dropped > 0 {
		msgs = msgs[dropped:]
	}
	keep = append(keep, msgs...)
	h.state.Messages = keep
	h.emit(Event{Type: EventCompaction, Payload: map[string]any{"dropped": dropped, "kept": len(keep)}})
}

func (h *Harness) finish(status string, code int, errMsg string) (*State, int) {
	if h.state == nil {
		return &State{Status: status, ExitCode: code, LastError: errMsg}, code
	}
	h.state.Status = status
	h.state.ExitCode = code
	h.state.LastError = secrets.Redact(errMsg)
	h.state.EndedAt = time.Now().UTC()
	h.emit(Event{Type: EventRunEnd, Payload: map[string]any{
		"status": status, "exit_code": code, "error": h.state.LastError,
		"steps": h.state.Step, "cost_usd": h.state.TotalCost, "cost_estimated": h.state.CostEstimated,
		"usage": h.state.TotalUsage, "tool_errors": h.state.ToolErrors,
		"spilled_bytes_saved": h.state.SpilledBytes, "retries": h.state.Retries,
		"elapsed_wall_ms": h.state.ElapsedWallMs,
	}})
	_ = h.checkpoint()
	return h.state, code
}

func (h *Harness) checkpoint() error {
	if h.state == nil {
		return nil
	}
	return h.store.SaveState(h.state)
}

func (h *Harness) emit(ev Event) {
	if h.state == nil {
		return
	}
	h.state.Seq++
	ev.Seq = h.state.Seq
	ev.TS = time.Now().UTC()
	ev.RunID = h.state.RunID
	ev.TraceID = h.state.TraceID
	if ev.Payload != nil {
		b, _ := json.Marshal(ev.Payload)
		_ = json.Unmarshal([]byte(secrets.Redact(string(b))), &ev.Payload)
	}
	_ = h.store.AppendEvent(h.state.RunID, ev)
	if h.opts.Listener != nil {
		h.opts.Listener(ev)
	}
}

func (h *Harness) State() *State { return h.state }
func (h *Harness) Store() *Store { return h.store }

// ValidateRunID exposes SafeRunID on the store.
func (s *Store) ValidateRunID(id string) error { return SafeRunID(id) }

func synthesizeDanglingToolResults(st *State) {
	pending := map[string]string{}
	for _, m := range st.Messages {
		if m.Role == provider.RoleAssistant {
			for _, tc := range m.ToolCalls {
				pending[tc.ID] = tc.Name
			}
		}
		if m.Role == provider.RoleTool {
			delete(pending, m.ToolCallID)
		}
	}
	for id, name := range pending {
		st.Messages = append(st.Messages, provider.Message{
			Role: provider.RoleTool, ToolCallID: id, Name: name,
			Content: "ERROR: tool call interrupted; resumed without result",
		})
	}
}

func totalTokens(u provider.Usage) int {
	return u.InputTokens + u.OutputTokens + u.ReasoningTokens
}

func addUsage(a, b provider.Usage) provider.Usage {
	return provider.Usage{
		InputTokens: a.InputTokens + b.InputTokens, CachedTokens: a.CachedTokens + b.CachedTokens,
		CacheCreationTokens: a.CacheCreationTokens + b.CacheCreationTokens,
		OutputTokens:        a.OutputTokens + b.OutputTokens, ReasoningTokens: a.ReasoningTokens + b.ReasoningTokens,
	}
}

func fingerprint(tc provider.ToolCall) string { return tc.Name + "|" + tc.Arguments }

func loopDetected(fps []string) bool {
	n := len(fps)
	if n >= 3 && fps[n-1] == fps[n-2] && fps[n-2] == fps[n-3] {
		return true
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

func isTruncated(finish string) bool {
	f := strings.ToLower(finish)
	return f == "length" || f == "max_tokens" || f == "max_output_tokens"
}

func isAuthMsg(s string) bool {
	l := strings.ToLower(s)
	return strings.Contains(l, "api key") || strings.Contains(l, "unauthorized") || strings.Contains(l, "401") || strings.Contains(l, "missing or invalid")
}

// FoldState rebuilds state from events (for replay verification).
func FoldState(evs []Event) *State {
	st := &State{Status: "running"}
	for _, ev := range evs {
		st.Seq = ev.Seq
		st.RunID = ev.RunID
		st.TraceID = ev.TraceID
		switch ev.Type {
		case EventRunStart:
			st.StartedAt = ev.TS
			if p, ok := ev.Payload["provider"].(string); ok {
				st.Provider = p
			}
			if m, ok := ev.Payload["model"].(string); ok {
				st.Model = m
			}
			if p, ok := ev.Payload["prompt"].(string); ok {
				st.Prompt = p
			}
		case EventStepStart:
			st.Step = ev.Step
		case EventRunEnd:
			if s, ok := ev.Payload["status"].(string); ok {
				st.Status = s
			}
			if c, ok := asInt(ev.Payload["exit_code"]); ok {
				st.ExitCode = c
			}
			st.EndedAt = ev.TS
		}
	}
	return st
}

func asInt(v any) (int, bool) {
	switch n := v.(type) {
	case float64:
		return int(n), true
	case int:
		return n, true
	case int64:
		return int(n), true
	default:
		return 0, false
	}
}
