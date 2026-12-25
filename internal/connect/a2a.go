package connect

import (
	"bytes"
	"context"
	"crypto/rand"
	"crypto/sha256"
	"crypto/subtle"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/url"
	"strings"
	"sync"
	"sync/atomic"
	"time"
)

type A2AClient struct {
	Name   string
	URL    string
	Kind   string
	Token  string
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
			"role":  "user",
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
	if c.Token != "" {
		req.Header.Set("Authorization", "Bearer "+c.Token)
	}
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
	Token   string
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

// NewServeToken returns a random 32-byte hex bearer token.
func NewServeToken() (string, error) {
	b := make([]byte, 32)
	if _, err := rand.Read(b); err != nil {
		return "", err
	}
	return hex.EncodeToString(b), nil
}

// AddrIsLoopback reports whether addr binds only to loopback.
func AddrIsLoopback(addr string) bool {
	host, _, err := net.SplitHostPort(addr)
	if err != nil {
		host = addr
	}
	host = strings.Trim(host, "[]")
	if host == "" || host == "0.0.0.0" || host == "::" {
		return false
	}
	ip := net.ParseIP(host)
	if ip != nil {
		return ip.IsLoopback()
	}
	return strings.EqualFold(host, "localhost")
}

// TokenEqual compares bearer tokens in constant time via SHA-256 digests.
func TokenEqual(got, want string) bool {
	if want == "" {
		return false
	}
	gh := sha256.Sum256([]byte(got))
	wh := sha256.Sum256([]byte(want))
	return subtle.ConstantTimeCompare(gh[:], wh[:]) == 1
}

// RequestHostOK validates the HTTP Host header for loopback or non-loopback binds.
func RequestHostOK(host string, loopback bool) bool {
	h := host
	if hh, _, err := net.SplitHostPort(host); err == nil {
		h = hh
	}
	h = strings.Trim(h, "[]")
	if !loopback {
		return h != ""
	}
	return h == "127.0.0.1" || strings.EqualFold(h, "localhost") || h == "::1"
}

// OriginOK validates Origin for browser clients (empty Origin is allowed for non-browser callers).
// On loopback, only Vite/dev localhost and pinned Tauri origins are accepted.
func OriginOK(origin string, loopback bool) bool {
	if origin == "" {
		return true
	}
	u, err := url.Parse(origin)
	if err != nil {
		return false
	}
	scheme := strings.ToLower(u.Scheme)
	host := strings.ToLower(u.Hostname())
	if scheme == "tauri" || scheme == "asset" {
		// Pin Tauri custom-protocol origins (no open host).
		return true
	}
	if !loopback {
		return RequestHostOK(u.Host, false)
	}
	switch host {
	case "localhost", "127.0.0.1", "::1", "tauri.localhost", "ipc.localhost":
		return true
	}
	return strings.HasSuffix(host, ".localhost")
}

// GuardHTTP enforces Host/Origin/bearer (+ optional JSON Content-Type) checks.
// Returns false after writing an error response.
func GuardHTTP(w http.ResponseWriter, r *http.Request, addr, token string, requireJSON bool) bool {
	loopback := AddrIsLoopback(addr)
	if !RequestHostOK(r.Host, loopback) {
		http.Error(w, "invalid host", http.StatusForbidden)
		return false
	}
	if !OriginOK(r.Header.Get("Origin"), loopback) {
		http.Error(w, "invalid origin", http.StatusForbidden)
		return false
	}
	authz := r.Header.Get("Authorization")
	const prefix = "Bearer "
	if !strings.HasPrefix(authz, prefix) || !TokenEqual(strings.TrimPrefix(authz, prefix), token) {
		http.Error(w, "unauthorized", http.StatusUnauthorized)
		return false
	}
	if requireJSON {
		ct := r.Header.Get("Content-Type")
		if ct != "application/json" && !strings.HasPrefix(ct, "application/json;") {
			http.Error(w, "content-type application/json required", http.StatusUnsupportedMediaType)
			return false
		}
	}
	return true
}

func (s *Server) guard(w http.ResponseWriter, r *http.Request, requireJSON bool) bool {
	return GuardHTTP(w, r, s.Addr, s.Token, requireJSON)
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

// Handler returns the guarded HTTP handler used by Start.
func (s *Server) HTTPHandler() http.Handler {
	mux := http.NewServeMux()
	mux.HandleFunc("/", s.serveRPC)
	mux.HandleFunc("/health", func(w http.ResponseWriter, r *http.Request) {
		if !s.guard(w, r, false) {
			return
		}
		w.Header().Set("Content-Type", "application/json")
		_ = json.NewEncoder(w).Encode(map[string]any{"ok": true, "profile": s.Profile})
	})
	return mux
}

func (s *Server) Start(ctx context.Context) error {
	if s.Token == "" {
		return fmt.Errorf("serve token required")
	}
	ln, err := net.Listen("tcp", s.Addr)
	if err != nil {
		return err
	}
	s.mu.Lock()
	s.httpSrv = &http.Server{
		Handler:           s.HTTPHandler(),
		ReadHeaderTimeout: 10 * time.Second,
		ReadTimeout:       30 * time.Second,
		WriteTimeout:      60 * time.Second,
		IdleTimeout:       120 * time.Second,
	}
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
	if !s.guard(w, r, true) {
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
