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

// NewGoogle constructs a Gemini provider.
func NewGoogle(cfg Config) *Google {
	if cfg.BaseURL == "" {
		cfg.BaseURL = "https://generativelanguage.googleapis.com/v1beta"
	}
	cfg.BaseURL = strings.TrimRight(cfg.BaseURL, "/")
	return &Google{cfg: cfg, client: &http.Client{Timeout: 10 * time.Minute}}
}

func (g *Google) Name() string { return "google" }

type gemRequest struct {
	Contents         []gemContent         `json:"contents"`
	SystemInstruction *gemContent         `json:"systemInstruction,omitempty"`
	Tools            []gemTool            `json:"tools,omitempty"`
	GenerationConfig *gemGenerationConfig `json:"generationConfig,omitempty"`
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
	Text         string          `json:"text,omitempty"`
	FunctionCall *gemFunctionCall `json:"functionCall,omitempty"`
	FunctionResponse *gemFunctionResponse `json:"functionResponse,omitempty"`
}

type gemFunctionCall struct {
	Name string         `json:"name"`
	Args map[string]any `json:"args"`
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
		Content gemContent `json:"content"`
		FinishReason string `json:"finishReason"`
	} `json:"candidates"`
	UsageMetadata *struct {
		PromptTokenCount     int `json:"promptTokenCount"`
		CandidatesTokenCount int `json:"candidatesTokenCount"`
		CachedContentTokenCount int `json:"cachedContentTokenCount"`
		ThoughtsTokenCount   int `json:"thoughtsTokenCount"`
	} `json:"usageMetadata"`
}

func (g *Google) ChatStream(ctx context.Context, req ChatRequest) (<-chan StreamEvent, error) {
	model := firstNonEmpty(req.Model, g.cfg.Model)
	body := toGemRequest(req)
	raw, err := json.Marshal(body)
	if err != nil {
		return nil, err
	}
	url := fmt.Sprintf("%s/models/%s:streamGenerateContent?alt=sse&key=%s", g.cfg.BaseURL, model, g.cfg.APIKey)
	httpReq, err := http.NewRequestWithContext(ctx, http.MethodPost, url, bytes.NewReader(raw))
	if err != nil {
		return nil, err
	}
	httpReq.Header.Set("Content-Type", "application/json")

	ch := make(chan StreamEvent, 64)
	go func() {
		defer close(ch)
		start := time.Now()
		var ttft int64
		resp, err := g.client.Do(httpReq)
		if err != nil {
			ch <- StreamEvent{Type: EventError, Error: err.Error()}
			return
		}
		defer resp.Body.Close()
		if resp.StatusCode >= 300 {
			b, _ := io.ReadAll(io.LimitReader(resp.Body, 4096))
			ch <- StreamEvent{Type: EventError, Error: fmt.Sprintf("google http %d: %s", resp.StatusCode, string(b))}
			return
		}
		scanner := bufio.NewScanner(resp.Body)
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
				ch <- StreamEvent{Type: EventUsage, Usage: &Usage{
					InputTokens:     chunk.UsageMetadata.PromptTokenCount,
					OutputTokens:    chunk.UsageMetadata.CandidatesTokenCount,
					CachedTokens:    chunk.UsageMetadata.CachedContentTokenCount,
					ReasoningTokens: chunk.UsageMetadata.ThoughtsTokenCount,
				}, TTFTMs: ttft, LatencyMs: time.Since(start).Milliseconds()}
			}
			if len(chunk.Candidates) == 0 {
				continue
			}
			c := chunk.Candidates[0]
			for _, p := range c.Content.Parts {
				if p.Text != "" {
					ch <- StreamEvent{Type: EventTextDelta, Text: p.Text, TTFTMs: ttft}
				}
				if p.FunctionCall != nil {
					callN++
					id := fmt.Sprintf("gem_%d", callN)
					args, _ := json.Marshal(p.FunctionCall.Args)
					tc := &ToolCall{ID: id, Name: p.FunctionCall.Name, Arguments: string(args)}
					ch <- StreamEvent{Type: EventToolCallStart, ToolCall: &ToolCall{ID: id, Name: p.FunctionCall.Name}}
					ch <- StreamEvent{Type: EventToolCallDelta, ToolCall: tc}
					ch <- StreamEvent{Type: EventToolCallEnd, ToolCall: tc}
				}
			}
			if c.FinishReason != "" {
				ch <- StreamEvent{Type: EventDone, FinishReason: c.FinishReason, TTFTMs: ttft, LatencyMs: time.Since(start).Milliseconds()}
			}
		}
	}()
	return ch, nil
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
				parts = append(parts, gemPart{Text: m.Content})
			}
			for _, tc := range m.ToolCalls {
				var args map[string]any
				_ = json.Unmarshal([]byte(tc.Arguments), &args)
				parts = append(parts, gemPart{FunctionCall: &gemFunctionCall{Name: tc.Name, Args: args}})
			}
			contents = append(contents, gemContent{Role: "model", Parts: parts})
		case RoleTool:
			contents = append(contents, gemContent{Role: "user", Parts: []gemPart{{
				FunctionResponse: &gemFunctionResponse{
					Name: m.Name,
					Response: map[string]any{"result": m.Content},
				},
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
	gen := &gemGenerationConfig{}
	if req.MaxTokens > 0 {
		gen.MaxOutputTokens = req.MaxTokens
	}
	gen.Temperature = req.Temperature
	return gemRequest{Contents: contents, SystemInstruction: sys, Tools: tools, GenerationConfig: gen}
}
