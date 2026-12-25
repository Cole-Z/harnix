package sdk

import (
	"context"
	"fmt"
	"path/filepath"

	"github.com/Cole-Z/harnix/internal/config"
	"github.com/Cole-Z/harnix/internal/harness"
	"github.com/Cole-Z/harnix/internal/provider"
	"github.com/Cole-Z/harnix/internal/tools"
)

func runInternal(ctx context.Context, prompt string, cfg Config, o options) (*Result, error) {
	icfg := config.Default()
	if cfg.Provider != "" {
		icfg.Provider.Name = cfg.Provider
	}
	icfg.Provider.BaseURL = cfg.BaseURL
	icfg.Provider.APIKey = cfg.APIKey
	if cfg.Model != "" {
		icfg.Model = cfg.Model
	}
	if cfg.MaxSteps > 0 {
		icfg.Budgets.MaxSteps = cfg.MaxSteps
	}
	if cfg.MaxTokens > 0 {
		icfg.Budgets.MaxTokens = cfg.MaxTokens
	}
	if cfg.MaxCostUSD > 0 {
		icfg.Budgets.MaxCostUSD = cfg.MaxCostUSD
	}
	if cfg.MaxWallSecs > 0 {
		icfg.Budgets.MaxWallSecs = cfg.MaxWallSecs
	}
	icfg.WorkDir = cfg.resolveWorkDir()

	var prov provider.Provider
	var err error
	if o.provider != nil {
		prov = &bridgeProvider{p: o.provider}
	} else {
		prov, err = provider.New(provider.Config{
			Name:    icfg.Provider.Name,
			BaseURL: icfg.Provider.BaseURL,
			APIKey:  icfg.Provider.APIKey,
			Model:   icfg.Model,
		})
		if err != nil {
			return nil, err
		}
	}

	wd := icfg.WorkDir
	harnixDir := filepath.Join(wd, ".harnix")
	reg := tools.NewRegistry(wd, filepath.Join(harnixDir, "blobs"), icfg.Tools)
	reg.AutoYes = cfg.AutoYes

	var listener harness.Listener
	if o.listener != nil {
		listener = func(ev harness.Event) {
			o.listener(Event{
				TS: ev.TS, Type: string(ev.Type), RunID: ev.RunID, TraceID: ev.TraceID,
				Step: ev.Step, Seq: ev.Seq, Payload: ev.Payload,
			})
		}
	}

	h, err := harness.New(harness.Options{
		WorkDir:   wd,
		HarnixDir: harnixDir,
		Config:    icfg,
		Provider:  prov,
		Model:     icfg.Model,
		Tools:     reg,
		Listener:  listener,
		System:    cfg.System,
		ResumeID:  cfg.ResumeID,
		TraceID:   cfg.TraceID,
	})
	if err != nil {
		return nil, err
	}
	st, code := h.Run(ctx, prompt)
	if st == nil {
		return nil, fmt.Errorf("harness returned nil state")
	}
	return &Result{
		RunID:         st.RunID,
		TraceID:       st.TraceID,
		Status:        st.Status,
		ExitCode:      code,
		Steps:         st.Step,
		CostUSD:       st.TotalCost,
		CostEstimated: st.CostEstimated,
		Usage: Usage{
			InputTokens:         st.TotalUsage.InputTokens,
			CachedTokens:        st.TotalUsage.CachedTokens,
			CacheCreationTokens: st.TotalUsage.CacheCreationTokens,
			OutputTokens:        st.TotalUsage.OutputTokens,
			ReasoningTokens:     st.TotalUsage.ReasoningTokens,
		},
		LastError:  st.LastError,
		ToolErrors: st.ToolErrors,
		Retries:    st.Retries,
	}, nil
}

type bridgeProvider struct{ p Provider }

func (b *bridgeProvider) Name() string { return b.p.Name() }

func (b *bridgeProvider) ChatStream(ctx context.Context, req provider.ChatRequest) (<-chan provider.StreamEvent, error) {
	msgs := make([]Message, 0, len(req.Messages))
	for _, m := range req.Messages {
		msg := Message{Role: string(m.Role), Content: m.Content, ToolCallID: m.ToolCallID, Name: m.Name}
		for _, tc := range m.ToolCalls {
			msg.ToolCalls = append(msg.ToolCalls, ToolCall{ID: tc.ID, Name: tc.Name, Arguments: tc.Arguments})
		}
		msgs = append(msgs, msg)
	}
	tools := make([]ToolSpec, 0, len(req.Tools))
	for _, t := range req.Tools {
		tools = append(tools, ToolSpec{Name: t.Name, Description: t.Description, Parameters: t.Parameters})
	}
	ch, err := b.p.Chat(ctx, req.Model, msgs, tools)
	if err != nil {
		return nil, err
	}
	out := make(chan provider.StreamEvent, 64)
	go func() {
		defer close(out)
		for ev := range ch {
			pe := provider.StreamEvent{
				Type: provider.EventType(ev.Type), Text: ev.Text,
				Error: ev.Error, FinishReason: ev.FinishReason,
			}
			if ev.ToolCall != nil {
				pe.ToolCall = &provider.ToolCall{ID: ev.ToolCall.ID, Name: ev.ToolCall.Name, Arguments: ev.ToolCall.Arguments}
			}
			if ev.Usage != nil {
				pe.Usage = &provider.Usage{
					InputTokens: ev.Usage.InputTokens, CachedTokens: ev.Usage.CachedTokens,
					CacheCreationTokens: ev.Usage.CacheCreationTokens,
					OutputTokens:        ev.Usage.OutputTokens, ReasoningTokens: ev.Usage.ReasoningTokens,
				}
			}
			select {
			case <-ctx.Done():
				return
			case out <- pe:
			}
		}
	}()
	return out, nil
}

// NewMockProvider returns the deterministic demo provider wrapped as sdk.Provider.
func NewMockProvider() Provider {
	return &mockAdapter{inner: provider.NewMock(provider.Config{Name: "mock", Model: "mock-demo"})}
}

type mockAdapter struct{ inner provider.Provider }

func (m *mockAdapter) Name() string { return m.inner.Name() }

func (m *mockAdapter) Chat(ctx context.Context, model string, messages []Message, tools []ToolSpec) (<-chan StreamEvent, error) {
	req := provider.ChatRequest{Model: model}
	for _, msg := range messages {
		pm := provider.Message{Role: provider.Role(msg.Role), Content: msg.Content, ToolCallID: msg.ToolCallID, Name: msg.Name}
		for _, tc := range msg.ToolCalls {
			pm.ToolCalls = append(pm.ToolCalls, provider.ToolCall{ID: tc.ID, Name: tc.Name, Arguments: tc.Arguments})
		}
		req.Messages = append(req.Messages, pm)
	}
	for _, t := range tools {
		req.Tools = append(req.Tools, provider.ToolSpec{Name: t.Name, Description: t.Description, Parameters: t.Parameters})
	}
	ch, err := m.inner.ChatStream(ctx, req)
	if err != nil {
		return nil, err
	}
	out := make(chan StreamEvent, 64)
	go func() {
		defer close(out)
		for ev := range ch {
			se := StreamEvent{Type: string(ev.Type), Text: ev.Text, Error: ev.Error, FinishReason: ev.FinishReason}
			if ev.ToolCall != nil {
				se.ToolCall = &ToolCall{ID: ev.ToolCall.ID, Name: ev.ToolCall.Name, Arguments: ev.ToolCall.Arguments}
			}
			if ev.Usage != nil {
				se.Usage = &Usage{
					InputTokens: ev.Usage.InputTokens, CachedTokens: ev.Usage.CachedTokens,
					CacheCreationTokens: ev.Usage.CacheCreationTokens,
					OutputTokens:        ev.Usage.OutputTokens, ReasoningTokens: ev.Usage.ReasoningTokens,
				}
			}
			select {
			case <-ctx.Done():
				return
			case out <- se:
			}
		}
	}()
	return out, nil
}
