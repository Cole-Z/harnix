package provider

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"strings"
	"time"
)

// Google implements the Gemini generateContent streaming API.
type Google struct {
	cfg    Config
	client *http.Client
}

func NewGoogle(cfg Config) *Google {
	if cfg.BaseURL == "" {
		cfg.BaseURL = "https://generativelanguage.googleapis.com/v1beta"
	}
	cfg.BaseURL = strings.TrimRight(cfg.BaseURL, "/")
	return &Google{cfg: cfg, client: &http.Client{Timeout: 10 * time.Minute}}
}

func (g *Google) Name() string { return "google" }

type gemRequest struct {
	Contents          []gemContent         `json:"contents"`
	SystemInstruction *gemContent          `json:"systemInstruction,omitempty"`
	Tools             []gemTool            `json:"tools,omitempty"`
	GenerationConfig  *gemGenerationConfig `json:"generationConfig,omitempty"`
}

type gemGenerationConfig struct {
	MaxOutputTokens int     `json:"maxOutputTokens,omitempty"`
	Temperature     float64 `json:"temperature,omitempty"`
}

type gemContent struct {
	Role  string    `json:"role,omitempty"`
	Parts []gemPart `json:"parts"`
}

type gemPart struct {
	Text             string               `json:"text,omitempty"`
	FunctionCall     *gemFunctionCall     `json:"functionCall,omitempty"`
	FunctionResponse *gemFunctionResponse `json:"functionResponse,omitempty"`
	ThoughtSignature string               `json:"thoughtSignature,omitempty"`
}

type gemFunctionCall struct {
	Name             string         `json:"name"`
	Args             map[string]any `json:"args"`
	ThoughtSignature string         `json:"thoughtSignature,omitempty"`
}

type gemFunctionResponse struct {
	Name     string         `json:"name"`
	Response map[string]any `json:"response"`
}

type gemTool struct {
	FunctionDeclarations []gemFuncDecl `json:"functionDeclarations"`
}

type gemFuncDecl struct {
	Name        string         `json:"name"`
	Description string         `json:"description"`
	Parameters  map[string]any `json:"parameters"`
}

type gemChunk struct {
	Candidates []struct {
		Content      gemContent `json:"content"`
		FinishReason string     `json:"finishReason"`
	} `json:"candidates"`
	UsageMetadata *struct {
		PromptTokenCount        int `json:"promptTokenCount"`
		CandidatesTokenCount    int `json:"candidatesTokenCount"`
		CachedContentTokenCount int `json:"cachedContentTokenCount"`
		ThoughtsTokenCount      int `json:"thoughtsTokenCount"`
	} `json:"usageMetadata"`
}

func (g *Google) ChatStream(ctx context.Context, req ChatRequest) (<-chan StreamEvent, error) {
	if g.cfg.APIKey == "" {
		ch := make(chan StreamEvent, 1)
		go func() {
			defer close(ch)
			_ = sendEvent(ctx, ch, StreamEvent{Type: EventError, Error: (&AuthError{Provider: "google", Hint: "set GOOGLE_API_KEY or provider.api_key"}).Error()})
		}()
		return ch, nil
	}
	model := firstNonEmpty(req.Model, g.cfg.Model)
	body := toGemRequest(req)
	raw, err := json.Marshal(body)
	if err != nil {
		return nil, err
	}
	// Key in header only — never query string.
	url := fmt.Sprintf("%s/models/%s:streamGenerateContent?alt=sse", g.cfg.BaseURL, model)
	ch := make(chan StreamEvent, 64)
	go func() {
		defer close(ch)
		start := time.Now()
		retries := 0
		for attempt := 0; attempt <= 3; attempt++ {
			if ctx.Err() != nil {
				_ = sendEvent(ctx, ch, StreamEvent{Type: EventError, Error: redactErr(ctx.Err()), Retries: retries})
				return
			}
			if attempt > 0 {
				select {
				case <-ctx.Done():
					_ = sendEvent(ctx, ch, StreamEvent{Type: EventError, Error: redactErr(ctx.Err()), Retries: retries})
					return
				case <-time.After(backoff(attempt - 1)):
				}
				if !sendEvent(ctx, ch, StreamEvent{Type: EventRetry, Retries: retries}) {
					return
				}
				retries++
			}
			httpReq, err := http.NewRequestWithContext(ctx, http.MethodPost, url, bytes.NewReader(raw))
			if err != nil {
				_ = sendEvent(ctx, ch, StreamEvent{Type: EventError, Error: redactErr(err), Retries: retries})
				return
			}
			httpReq.Header.Set("Content-Type", "application/json")
			httpReq.Header.Set("x-goog-api-key", g.cfg.APIKey)
			resp, err := g.client.Do(httpReq)
			if err != nil {
				_ = sendEvent(ctx, ch, StreamEvent{Type: EventError, Error: redactErr(err), Retries: retries})
				return
			}
			if resp.StatusCode == http.StatusUnauthorized || resp.StatusCode == http.StatusForbidden {
				b, _ := io.ReadAll(io.LimitReader(resp.Body, 4096))
				_ = resp.Body.Close()
				_ = sendEvent(ctx, ch, StreamEvent{
					Type: EventError, Retries: retries,
					Error: redactErr(fmt.Errorf("%s: %s", (&AuthError{Provider: "google", Hint: "set GOOGLE_API_KEY"}).Error(), string(b))),
				})
				return
			}
			if isRetryableStatus(resp.StatusCode) {
				_, _ = io.ReadAll(io.LimitReader(resp.Body, 4096))
				_ = resp.Body.Close()
				if attempt < 3 {
					continue
				}
				_ = sendEvent(ctx, ch, StreamEvent{Type: EventError, Error: redactErr(fmt.Errorf("google http %d after retries", resp.StatusCode)), Retries: retries})
				return
			}
			if resp.StatusCode >= 300 {
				b, _ := io.ReadAll(io.LimitReader(resp.Body, 4096))
				_ = resp.Body.Close()
				_ = sendEvent(ctx, ch, StreamEvent{Type: EventError, Error: redactErr(fmt.Errorf("google http %d: %s", resp.StatusCode, string(b))), Retries: retries})
				return
			}
			g.stream(ctx, ch, resp.Body, start, retries)
			_ = resp.Body.Close()
			return
		}
	}()
	return ch, nil
}

func (g *Google) stream(ctx context.Context, ch chan<- StreamEvent, body io.Reader, start time.Time, retries int) {
	var ttft int64
	scanner := bufio.NewScanner(body)
	scanner.Buffer(make([]byte, 0, 64*1024), 1024*1024)
	callN := 0
	for scanner.Scan() {
		line := scanner.Text()
		if !strings.HasPrefix(line, "data: ") {
			continue
		}
		payload := strings.TrimPrefix(line, "data: ")
		var chunk gemChunk
		if err := json.Unmarshal([]byte(payload), &chunk); err != nil {
			continue
		}
		if ttft == 0 {
			ttft = time.Since(start).Milliseconds()
		}
		if chunk.UsageMetadata != nil {
			_ = sendEvent(ctx, ch, StreamEvent{Type: EventUsage, Usage: &Usage{
				InputTokens:     chunk.UsageMetadata.PromptTokenCount,
				OutputTokens:    chunk.UsageMetadata.CandidatesTokenCount,
				CachedTokens:    chunk.UsageMetadata.CachedContentTokenCount,
				ReasoningTokens: chunk.UsageMetadata.ThoughtsTokenCount,
			}, TTFTMs: ttft, LatencyMs: time.Since(start).Milliseconds(), Retries: retries})
		}
		if len(chunk.Candidates) == 0 {
			continue
		}
		c := chunk.Candidates[0]
		for _, p := range c.Content.Parts {
			if p.Text != "" {
				_ = sendEvent(ctx, ch, StreamEvent{Type: EventTextDelta, Text: p.Text, TTFTMs: ttft, Retries: retries})
			}
			if p.FunctionCall != nil {
				callN++
				id := fmt.Sprintf("gem_%d", callN)
				args, _ := json.Marshal(p.FunctionCall.Args)
				sig := p.FunctionCall.ThoughtSignature
				if sig == "" {
					sig = p.ThoughtSignature
				}
				tc := &ToolCall{ID: id, Name: p.FunctionCall.Name, Arguments: string(args), ThoughtSignature: sig}
				_ = sendEvent(ctx, ch, StreamEvent{Type: EventToolCallStart, ToolCall: &ToolCall{ID: id, Name: p.FunctionCall.Name, ThoughtSignature: sig}, Retries: retries})
				_ = sendEvent(ctx, ch, StreamEvent{Type: EventToolCallDelta, ToolCall: tc, Retries: retries})
				_ = sendEvent(ctx, ch, StreamEvent{Type: EventToolCallEnd, ToolCall: tc, Retries: retries})
			}
		}
		if c.FinishReason != "" {
			_ = sendEvent(ctx, ch, StreamEvent{Type: EventDone, FinishReason: c.FinishReason, TTFTMs: ttft, LatencyMs: time.Since(start).Milliseconds(), Retries: retries})
		}
	}
	if err := scanner.Err(); err != nil {
		_ = sendEvent(ctx, ch, StreamEvent{Type: EventError, Error: redactErr(err), Retries: retries})
	}
}

func toGemRequest(req ChatRequest) gemRequest {
	var sys *gemContent
	var contents []gemContent
	for _, m := range req.Messages {
		switch m.Role {
		case RoleSystem:
			sys = &gemContent{Parts: []gemPart{{Text: m.Content}}}
		case RoleAssistant:
			parts := []gemPart{}
			if m.Content != "" {
				parts = append(parts, gemPart{Text: m.Content, ThoughtSignature: m.ThoughtSignature})
			}
			for _, tc := range m.ToolCalls {
				var args map[string]any
				_ = json.Unmarshal([]byte(tc.Arguments), &args)
				parts = append(parts, gemPart{FunctionCall: &gemFunctionCall{Name: tc.Name, Args: args, ThoughtSignature: tc.ThoughtSignature}})
			}
			contents = append(contents, gemContent{Role: "model", Parts: parts})
		case RoleTool:
			contents = append(contents, gemContent{Role: "user", Parts: []gemPart{{
				FunctionResponse: &gemFunctionResponse{Name: m.Name, Response: map[string]any{"result": m.Content}},
			}}})
		default:
			contents = append(contents, gemContent{Role: "user", Parts: []gemPart{{Text: m.Content}}})
		}
	}
	var tools []gemTool
	if len(req.Tools) > 0 {
		decls := make([]gemFuncDecl, 0, len(req.Tools))
		for _, t := range req.Tools {
			schema := t.Parameters
			if schema == nil {
				schema = map[string]any{"type": "object", "properties": map[string]any{}}
			}
			decls = append(decls, gemFuncDecl{Name: t.Name, Description: t.Description, Parameters: schema})
		}
		tools = []gemTool{{FunctionDeclarations: decls}}
	}
	gen := &gemGenerationConfig{Temperature: req.Temperature}
	if req.MaxTokens > 0 {
		gen.MaxOutputTokens = req.MaxTokens
	}
	return gemRequest{Contents: contents, SystemInstruction: sys, Tools: tools, GenerationConfig: gen}
}
