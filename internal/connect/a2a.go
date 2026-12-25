package connect

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net"
	"net/http"
	"sync"
	"sync/atomic"
	"time"
)

type A2AClient struct {
	Name   string
	URL    string
	Kind   string
	client *http.Client
	idSeq  atomic.Int64
}

func NewA2AClient(name, url, kind string) *A2AClient {
	if kind == "" {
		kind = "a2a"
	}
	return &A2AClient{Name: name, URL: url, Kind: kind, client: &http.Client{Timeout: 120 * time.Second}}
}

func (c *A2AClient) Health(ctx context.Context) error {
	_, err := c.Call(ctx, "health", map[string]any{})
	return err
}

func (c *A2AClient) SendTask(ctx context.Context, task string, meta map[string]any) (json.RawMessage, error) {
	method := "message/send"
	params := any(map[string]any{
		"message": map[string]any{
			"role": "user",
			"parts": []map[string]any{{"type": "text", "text": task}},
		},
		"meta": meta,
	})
	if c.Kind == "acp" {
		method = "session/prompt"
		params = map[string]any{"sessionId": "default", "prompt": task, "meta": meta}
	}
	return c.Call(ctx, method, params)
}

func (c *A2AClient) Call(ctx context.Context, method string, params any) (json.RawMessage, error) {
	id := c.idSeq.Add(1)
	body, err := json.Marshal(jsonRPCRequest{JSONRPC: "2.0", ID: id, Method: method, Params: params})
	if err != nil {
		return nil, err
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, c.URL, bytes.NewReader(body))
	if err != nil {
		return nil, err
	}
	req.Header.Set("Content-Type", "application/json")
	resp, err := c.client.Do(req)
	if err != nil {
		return nil, err
	}
	defer func() { _ = resp.Body.Close() }()
	data, err := io.ReadAll(io.LimitReader(resp.Body, 8<<20))
	if err != nil {
		return nil, err
	}
	var rpc jsonRPCResponse
	if err := json.Unmarshal(data, &rpc); err != nil {
		return nil, err
	}
	if rpc.Error != nil {
		return nil, fmt.Errorf("%s rpc: %s", c.Kind, rpc.Error.Message)
	}
	return rpc.Result, nil
}

// RunFunc executes a real harness task for serve mode.
type RunFunc func(ctx context.Context, task string, meta map[string]any) (any, error)

type HandlerFunc func(ctx context.Context, method string, params json.RawMessage) (any, error)

type Server struct {
	Addr    string
	Profile string
	Run     RunFunc
	Handler HandlerFunc

	mu      sync.Mutex
	httpSrv *http.Server
}

func NewServer(addr, profile string, run RunFunc) *Server {
	s := &Server{Addr: addr, Profile: profile, Run: run}
	s.Handler = s.defaultHandler
	return s
}

func (s *Server) defaultHandler(ctx context.Context, method string, params json.RawMessage) (any, error) {
	switch method {
	case "health", "initialize":
		return map[string]any{"ok": true, "profile": s.Profile, "server": "harnix", "version": "0.1.0"}, nil
	case "message/send", "session/prompt":
		task := extractTask(params)
		if s.Run != nil {
			return s.Run(ctx, task, map[string]any{"method": method})
		}
		return map[string]any{
			"ok": true, "profile": s.Profile, "echo": task,
			"note": "no RunFunc wired — pass harness runner to serve",
		}, nil
	case "tools/list":
		return map[string]any{"tools": []any{}}, nil
	default:
		return nil, fmt.Errorf("method not found: %s", method)
	}
}

func extractTask(params json.RawMessage) string {
	var p map[string]any
	_ = json.Unmarshal(params, &p)
	if t, ok := p["task"].(string); ok {
		return t
	}
	if t, ok := p["prompt"].(string); ok {
		return t
	}
	if t, ok := p["message"].(string); ok {
		return t
	}
	if m, ok := p["message"].(map[string]any); ok {
		if parts, ok := m["parts"].([]any); ok {
			for _, part := range parts {
				if pm, ok := part.(map[string]any); ok {
					if tx, ok := pm["text"].(string); ok {
						return tx
					}
				}
			}
		}
	}
	return ""
}

func (s *Server) Start(ctx context.Context) error {
	mux := http.NewServeMux()
	mux.HandleFunc("/", s.serveRPC)
	mux.HandleFunc("/health", func(w http.ResponseWriter, r *http.Request) {
		_ = json.NewEncoder(w).Encode(map[string]any{"ok": true, "profile": s.Profile})
	})
	ln, err := net.Listen("tcp", s.Addr)
	if err != nil {
		return err
	}
	s.mu.Lock()
	s.httpSrv = &http.Server{Handler: mux, ReadHeaderTimeout: 10 * time.Second}
	s.mu.Unlock()
	go func() {
		<-ctx.Done()
		_ = s.Shutdown(context.Background())
	}()
	err = s.httpSrv.Serve(ln)
	if err == http.ErrServerClosed {
		return nil
	}
	return err
}

func (s *Server) Shutdown(ctx context.Context) error {
	s.mu.Lock()
	srv := s.httpSrv
	s.mu.Unlock()
	if srv == nil {
		return nil
	}
	return srv.Shutdown(ctx)
}

func (s *Server) serveRPC(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		http.Error(w, "POST required", http.StatusMethodNotAllowed)
		return
	}
	data, err := io.ReadAll(io.LimitReader(r.Body, 8<<20))
	if err != nil {
		http.Error(w, err.Error(), 400)
		return
	}
	var req jsonRPCRequest
	if err := json.Unmarshal(data, &req); err != nil {
		_ = json.NewEncoder(w).Encode(map[string]any{
			"jsonrpc": "2.0", "error": map[string]any{"code": -32700, "message": "parse error"},
		})
		return
	}
	params, _ := json.Marshal(req.Params)
	h := s.Handler
	if h == nil {
		h = s.defaultHandler
	}
	result, err := h(r.Context(), req.Method, params)
	resp := map[string]any{"jsonrpc": "2.0", "id": req.ID}
	if err != nil {
		resp["error"] = map[string]any{"code": -32601, "message": err.Error()}
	} else {
		resp["result"] = result
	}
	w.Header().Set("Content-Type", "application/json")
	_ = json.NewEncoder(w).Encode(resp)
}
