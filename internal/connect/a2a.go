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

// A2AClient is a JSON-RPC peer client for A2A/ACP.
type A2AClient struct {
	Name   string
	URL    string
	Kind   string // a2a | acp
	client *http.Client
	idSeq  atomic.Int64
}

// NewA2AClient constructs a peer client.
func NewA2AClient(name, url, kind string) *A2AClient {
	if kind == "" {
		kind = "a2a"
	}
	return &A2AClient{
		Name: name, URL: url, Kind: kind,
		client: &http.Client{Timeout: 120 * time.Second},
	}
}

// Health probes the peer with a lightweight RPC.
func (c *A2AClient) Health(ctx context.Context) error {
	_, err := c.Call(ctx, "health", map[string]any{})
	return err
}

// SendTask submits a task to the peer.
func (c *A2AClient) SendTask(ctx context.Context, task string, meta map[string]any) (json.RawMessage, error) {
	params := map[string]any{"task": task, "meta": meta}
	method := "message/send"
	if c.Kind == "acp" {
		method = "session/prompt"
	}
	return c.Call(ctx, method, params)
}

// Call issues a JSON-RPC 2.0 request.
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
	defer resp.Body.Close()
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

// HandlerFunc handles an inbound A2A/ACP method.
type HandlerFunc func(ctx context.Context, method string, params json.RawMessage) (any, error)

// Server serves a harnix profile over MCP/ACP/A2A JSON-RPC.
type Server struct {
	Addr    string
	Profile string
	Handler HandlerFunc

	mu     sync.Mutex
	httpSrv *http.Server
}

// NewServer constructs a peer server.
func NewServer(addr, profile string, handler HandlerFunc) *Server {
	if handler == nil {
		handler = defaultHandler(profile)
	}
	return &Server{Addr: addr, Profile: profile, Handler: handler}
}

func defaultHandler(profile string) HandlerFunc {
	return func(ctx context.Context, method string, params json.RawMessage) (any, error) {
		_ = ctx
		switch method {
		case "health", "initialize":
			return map[string]any{
				"ok": true, "profile": profile, "server": "harnix", "version": "0.1.0",
			}, nil
		case "message/send", "session/prompt", "tools/list":
			var p map[string]any
			_ = json.Unmarshal(params, &p)
			task, _ := p["task"].(string)
			if task == "" {
				if m, ok := p["message"].(string); ok {
					task = m
				}
			}
			return map[string]any{
				"ok": true, "profile": profile,
				"echo": task,
				"note": "harnix serve stub — wire to harness.Run for production profiles",
			}, nil
		default:
			return nil, fmt.Errorf("method not found: %s", method)
		}
	}
}

// Start listens and serves JSON-RPC over HTTP. Blocks until ctx cancelled or Shutdown.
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
	s.httpSrv = &http.Server{Handler: mux}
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

// Shutdown stops the HTTP server.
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
	result, err := s.Handler(r.Context(), req.Method, params)
	resp := map[string]any{"jsonrpc": "2.0", "id": req.ID}
	if err != nil {
		resp["error"] = map[string]any{"code": -32601, "message": err.Error()}
	} else {
		resp["result"] = result
	}
	w.Header().Set("Content-Type", "application/json")
	_ = json.NewEncoder(w).Encode(resp)
}
