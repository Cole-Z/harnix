package connect

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"os"
	"os/exec"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/Cole-Z/harnix/internal/provider"
)

const lazyToolThreshold = 8

type ToolDesc struct {
	Name        string         `json:"name"`
	Description string         `json:"description"`
	Parameters  map[string]any `json:"parameters"`
	Source      string         `json:"source"`
}

type MCPClient struct {
	Name      string
	Transport string
	Command   []string
	URL       string
	Env       []string

	mu         sync.Mutex
	procCancel context.CancelFunc
	cmd        *exec.Cmd
	stdin      io.WriteCloser
	stdout     *bufio.Reader
	idSeq      atomic.Int64
	pending    map[int64]chan jsonRPCResponse
	tools      []ToolDesc
	schemas    map[string]map[string]any
	activated  map[string]provider.ToolSpec
	lazy       bool
	httpClient *http.Client
	sessionID  string
	closed     bool
}

type jsonRPCRequest struct {
	JSONRPC string `json:"jsonrpc"`
	ID      int64  `json:"id,omitempty"`
	Method  string `json:"method"`
	Params  any    `json:"params,omitempty"`
}

type jsonRPCResponse struct {
	JSONRPC string          `json:"jsonrpc"`
	ID      int64           `json:"id"`
	Result  json.RawMessage `json:"result,omitempty"`
	Error   *struct {
		Code    int    `json:"code"`
		Message string `json:"message"`
	} `json:"error,omitempty"`
	Method string `json:"method,omitempty"`
}

func NewMCPClient(name, transport string, command []string, url string) *MCPClient {
	return &MCPClient{
		Name: name, Transport: transport, Command: command, URL: url,
		schemas: map[string]map[string]any{}, activated: map[string]provider.ToolSpec{},
		pending:    map[int64]chan jsonRPCResponse{},
		httpClient: &http.Client{Timeout: 60 * time.Second},
	}
}

func (c *MCPClient) Connect(ctx context.Context) error {
	c.mu.Lock()
	switch strings.ToLower(c.Transport) {
	case "stdio", "":
		if len(c.Command) == 0 {
			c.mu.Unlock()
			return fmt.Errorf("mcp %s: empty command", c.Name)
		}
		procCtx, cancel := context.WithCancel(context.Background())
		c.procCancel = cancel
		cmd := exec.CommandContext(procCtx, c.Command[0], c.Command[1:]...)
		cmd.Env = append(os.Environ(), c.Env...)
		stdin, err := cmd.StdinPipe()
		if err != nil {
			cancel()
			c.mu.Unlock()
			return err
		}
		stdout, err := cmd.StdoutPipe()
		if err != nil {
			cancel()
			c.mu.Unlock()
			return err
		}
		cmd.Stderr = io.Discard
		if err := cmd.Start(); err != nil {
			cancel()
			c.mu.Unlock()
			return err
		}
		c.cmd = cmd
		c.stdin = stdin
		c.stdout = bufio.NewReader(stdout)
		go c.readLoop()
	case "http":
		if c.URL == "" {
			c.mu.Unlock()
			return fmt.Errorf("mcp %s: empty url", c.Name)
		}
	default:
		c.mu.Unlock()
		return fmt.Errorf("mcp %s: unknown transport %q", c.Name, c.Transport)
	}
	c.mu.Unlock()

	handshake, cancel := context.WithTimeout(ctx, 10*time.Second)
	defer cancel()
	if _, err := c.call(handshake, "initialize", map[string]any{
		"protocolVersion": "2024-11-05",
		"capabilities":    map[string]any{},
		"clientInfo":      map[string]any{"name": "harnix", "version": "0.1.0"},
	}); err != nil {
		return fmt.Errorf("mcp initialize: %w", err)
	}
	_ = c.notify(handshake, "notifications/initialized", map[string]any{})
	raw, err := c.call(handshake, "tools/list", map[string]any{})
	if err != nil {
		return fmt.Errorf("mcp tools/list: %w", err)
	}
	var list struct {
		Tools []struct {
			Name        string         `json:"name"`
			Description string         `json:"description"`
			InputSchema map[string]any `json:"inputSchema"`
		} `json:"tools"`
	}
	if err := json.Unmarshal(raw, &list); err != nil {
		return err
	}
	c.mu.Lock()
	c.tools = nil
	for _, t := range list.Tools {
		c.tools = append(c.tools, ToolDesc{Name: t.Name, Description: t.Description, Parameters: t.InputSchema, Source: "mcp:" + c.Name})
		c.schemas[t.Name] = t.InputSchema
	}
	c.lazy = len(c.tools) > lazyToolThreshold
	c.mu.Unlock()
	return nil
}

func (c *MCPClient) readLoop() {
	for {
		c.mu.Lock()
		closed := c.closed
		r := c.stdout
		c.mu.Unlock()
		if closed || r == nil {
			return
		}
		line, err := r.ReadBytes('\n')
		if err != nil {
			return
		}
		var resp jsonRPCResponse
		if err := json.Unmarshal(line, &resp); err != nil {
			continue
		}
		if resp.Method != "" && strings.HasPrefix(resp.Method, "notifications/") {
			continue // async notification — ignore
		}
		c.mu.Lock()
		ch := c.pending[resp.ID]
		delete(c.pending, resp.ID)
		c.mu.Unlock()
		if ch != nil {
			ch <- resp
		}
	}
}

func (c *MCPClient) Close() error {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.closed = true
	if c.stdin != nil {
		_ = c.stdin.Close()
	}
	if c.procCancel != nil {
		c.procCancel()
	}
	if c.cmd != nil && c.cmd.Process != nil {
		_ = c.cmd.Process.Kill()
		_, _ = c.cmd.Process.Wait()
	}
	return nil
}

func (c *MCPClient) Specs() []provider.ToolSpec {
	c.mu.Lock()
	defer c.mu.Unlock()
	if !c.lazy {
		out := make([]provider.ToolSpec, 0, len(c.tools))
		for _, t := range c.tools {
			out = append(out, provider.ToolSpec{Name: t.Name, Description: t.Description, Parameters: t.Parameters})
		}
		return out
	}
	out := []provider.ToolSpec{{
		Name:        "tool_search",
		Description: fmt.Sprintf("Search %d MCP tools from %s by keyword; activates matching schemas.", len(c.tools), c.Name),
		Parameters: map[string]any{
			"type":       "object",
			"properties": map[string]any{"query": map[string]any{"type": "string"}},
			"required":   []string{"query"},
		},
	}}
	for _, sp := range c.activated {
		out = append(out, sp)
	}
	return out
}

func (c *MCPClient) ActivateTools(names []string) []provider.ToolSpec {
	c.mu.Lock()
	defer c.mu.Unlock()
	var out []provider.ToolSpec
	for _, name := range names {
		for _, t := range c.tools {
			if t.Name == name {
				sp := provider.ToolSpec{Name: t.Name, Description: t.Description, Parameters: t.Parameters}
				c.activated[name] = sp
				out = append(out, sp)
			}
		}
	}
	return out
}

func (c *MCPClient) ActivatedSpecs() []provider.ToolSpec {
	c.mu.Lock()
	defer c.mu.Unlock()
	out := make([]provider.ToolSpec, 0, len(c.activated))
	for _, sp := range c.activated {
		out = append(out, sp)
	}
	return out
}

func (c *MCPClient) ToolSearch(query string) []ToolDesc {
	c.mu.Lock()
	defer c.mu.Unlock()
	q := strings.ToLower(query)
	var out []ToolDesc
	for _, t := range c.tools {
		if strings.Contains(strings.ToLower(t.Name), q) || strings.Contains(strings.ToLower(t.Description), q) {
			out = append(out, t)
		}
	}
	return out
}

func (c *MCPClient) IsLazy() bool {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.lazy
}

func (c *MCPClient) Tools() []ToolDesc {
	c.mu.Lock()
	defer c.mu.Unlock()
	out := make([]ToolDesc, len(c.tools))
	copy(out, c.tools)
	return out
}

func (c *MCPClient) CallTool(ctx context.Context, name string, args map[string]any) (string, error) {
	raw, err := c.call(ctx, "tools/call", map[string]any{"name": name, "arguments": args})
	if err != nil {
		return "", err
	}
	var res struct {
		Content []struct {
			Type string `json:"type"`
			Text string `json:"text"`
		} `json:"content"`
		IsError bool `json:"isError"`
	}
	if err := json.Unmarshal(raw, &res); err != nil {
		return string(raw), nil
	}
	var b strings.Builder
	for _, part := range res.Content {
		b.WriteString(part.Text)
	}
	out := b.String()
	if res.IsError {
		return out, fmt.Errorf("mcp tool error: %s", out)
	}
	return out, nil
}

// call sends a JSON-RPC request without holding mu while waiting for the reply
// (readLoop needs mu to deliver into pending).
func (c *MCPClient) call(ctx context.Context, method string, params any) (json.RawMessage, error) {
	id := c.idSeq.Add(1)
	req := jsonRPCRequest{JSONRPC: "2.0", ID: id, Method: method, Params: params}
	raw, err := json.Marshal(req)
	if err != nil {
		return nil, err
	}
	c.mu.Lock()
	transport := strings.ToLower(c.Transport)
	stdin := c.stdin
	if transport == "http" {
		c.mu.Unlock()
		return c.httpCall(ctx, raw)
	}
	ch := make(chan jsonRPCResponse, 1)
	c.pending[id] = ch
	c.mu.Unlock()
	if stdin == nil {
		return nil, fmt.Errorf("mcp not connected")
	}
	if _, err := stdin.Write(append(raw, '\n')); err != nil {
		c.mu.Lock()
		delete(c.pending, id)
		c.mu.Unlock()
		return nil, err
	}
	select {
	case <-ctx.Done():
		c.mu.Lock()
		delete(c.pending, id)
		c.mu.Unlock()
		return nil, ctx.Err()
	case resp := <-ch:
		if resp.Error != nil {
			return nil, fmt.Errorf("rpc %s: %s", method, resp.Error.Message)
		}
		return resp.Result, nil
	}
}

func (c *MCPClient) notify(ctx context.Context, method string, params any) error {
	req := map[string]any{"jsonrpc": "2.0", "method": method, "params": params}
	raw, err := json.Marshal(req)
	if err != nil {
		return err
	}
	c.mu.Lock()
	transport := strings.ToLower(c.Transport)
	stdin := c.stdin
	c.mu.Unlock()
	if transport == "http" {
		_, err := c.httpCall(ctx, raw)
		return err
	}
	if stdin == nil {
		return fmt.Errorf("mcp not connected")
	}
	_, err = stdin.Write(append(raw, '\n'))
	return err
}

func (c *MCPClient) httpCall(ctx context.Context, body []byte) (json.RawMessage, error) {
	httpReq, err := http.NewRequestWithContext(ctx, http.MethodPost, c.URL, bytes.NewReader(body))
	if err != nil {
		return nil, err
	}
	httpReq.Header.Set("Content-Type", "application/json")
	httpReq.Header.Set("Accept", "application/json, text/event-stream")
	if c.sessionID != "" {
		httpReq.Header.Set("Mcp-Session-Id", c.sessionID)
	}
	resp, err := c.httpClient.Do(httpReq)
	if err != nil {
		return nil, err
	}
	defer func() { _ = resp.Body.Close() }()
	if sid := resp.Header.Get("Mcp-Session-Id"); sid != "" {
		c.sessionID = sid
	}
	data, err := io.ReadAll(io.LimitReader(resp.Body, 4<<20))
	if err != nil {
		return nil, err
	}
	payload := data
	if bytes.Contains(data, []byte("data: ")) {
		for _, line := range bytes.Split(data, []byte("\n")) {
			if bytes.HasPrefix(line, []byte("data: ")) {
				payload = bytes.TrimPrefix(line, []byte("data: "))
				break
			}
		}
	}
	var rpc jsonRPCResponse
	if err := json.Unmarshal(payload, &rpc); err != nil {
		return nil, fmt.Errorf("http mcp decode: %w", err)
	}
	if rpc.Error != nil {
		return nil, fmt.Errorf("rpc: %s", rpc.Error.Message)
	}
	return rpc.Result, nil
}
