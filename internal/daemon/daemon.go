package daemon

import (
	"context"
	"fmt"
	"net"
	"net/http"
	"os"
	"sync"
	"time"

	"github.com/Cole-Z/harnix/internal/connect"
)

// Options configures the daemon listener.
type Options struct {
	Addr    string // empty → 127.0.0.1:0
	Token   string // empty → auto-generate
	Version string
}

// Daemon is the persistent Mission Control backend.
type Daemon struct {
	opts    Options
	token   string
	addr    string
	version string

	mu           sync.RWMutex
	runs         map[string]*managedRun
	approvals    map[string]*pendingApproval
	sessionAllow map[string]map[string]bool // runID → tool → allowed for session
	httpSrv      *http.Server
	listener     net.Listener
	runsWG       sync.WaitGroup

	hub *eventHub
}

type pendingApproval struct {
	Approval
	result chan string // decision
}

// New constructs a daemon (does not listen yet).
func New(opts Options) (*Daemon, error) {
	token := opts.Token
	if token == "" {
		var err error
		token, err = connect.NewServeToken()
		if err != nil {
			return nil, err
		}
	}
	ver := opts.Version
	if ver == "" {
		ver = "0.3.0"
	}
	d := &Daemon{
		opts:         opts,
		token:        token,
		version:      ver,
		runs:         map[string]*managedRun{},
		approvals:    map[string]*pendingApproval{},
		sessionAllow: map[string]map[string]bool{},
		hub:          newEventHub(),
	}
	return d, nil
}

// Addr returns the bound listen address (host:port).
func (d *Daemon) Addr() string {
	d.mu.RLock()
	defer d.mu.RUnlock()
	return d.addr
}

// Token returns the bearer token.
func (d *Daemon) Token() string { return d.token }

// Start listens, writes discovery, and serves until ctx is canceled.
func (d *Daemon) Start(ctx context.Context) error {
	addr := d.opts.Addr
	if addr == "" {
		addr = "127.0.0.1:0"
	}
	if !connect.AddrIsLoopback(addr) && d.opts.Token == "" {
		return fmt.Errorf("non-loopback --addr requires an explicit token")
	}
	ln, err := net.Listen("tcp", addr)
	if err != nil {
		return err
	}
	d.listener = ln
	d.mu.Lock()
	d.addr = ln.Addr().String()
	d.mu.Unlock()

	d.hydrateRunsFromDisk()
	_ = MigrateSpacesDedupe()
	_, _ = EnsureDefaultSpace()

	if err := d.writeDiscovery(); err != nil {
		_ = ln.Close()
		return err
	}

	d.httpSrv = &http.Server{
		Handler:           d.routes(),
		ReadHeaderTimeout: 10 * time.Second,
		ReadTimeout:       60 * time.Second,
		// WriteTimeout left unset so SSE streams can stay open.
		IdleTimeout: 120 * time.Second,
	}

	errCh := make(chan error, 1)
	go func() {
		err := d.httpSrv.Serve(ln)
		if err == http.ErrServerClosed {
			errCh <- nil
			return
		}
		errCh <- err
	}()

	select {
	case <-ctx.Done():
		shutdownCtx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		defer cancel()
		_ = d.Shutdown(shutdownCtx)
		return nil
	case err := <-errCh:
		return err
	}
}

// Shutdown cancels active runs, waits for run goroutines to finish writing,
// stops the HTTP server, and removes discovery when owned.
func (d *Daemon) Shutdown(ctx context.Context) error {
	d.cancelAllRuns()
	d.waitRuns(ctx)
	var err error
	if d.httpSrv != nil {
		err = d.httpSrv.Shutdown(ctx)
	}
	_ = d.removeDiscoveryIfOwned()
	return err
}

func (d *Daemon) waitRuns(ctx context.Context) {
	done := make(chan struct{})
	go func() {
		d.runsWG.Wait()
		close(done)
	}()
	timer := time.NewTimer(5 * time.Second)
	defer timer.Stop()
	select {
	case <-done:
	case <-ctx.Done():
	case <-timer.C:
	}
}

func (d *Daemon) writeDiscovery() error {
	p, err := discoveryPath()
	if err != nil {
		return err
	}
	df := DiscoveryFile{
		PID:     os.Getpid(),
		Addr:    d.Addr(),
		Token:   d.token,
		Version: d.version,
	}
	return writeJSONAtomic(p, df)
}

func (d *Daemon) removeDiscoveryIfOwned() error {
	p, err := discoveryPath()
	if err != nil {
		return err
	}
	var df DiscoveryFile
	if err := readJSON(p, &df); err != nil {
		return nil
	}
	if df.PID != os.Getpid() {
		return nil
	}
	return os.Remove(p)
}

// ServeHTTP exposes the handler for tests (httptest).
func (d *Daemon) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	d.routes().ServeHTTP(w, r)
}

// StartTest binds to a random loopback port without blocking (for tests).
func (d *Daemon) StartTest() (addr string, cleanup func(), err error) {
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		return "", nil, err
	}
	d.listener = ln
	d.mu.Lock()
	d.addr = ln.Addr().String()
	d.mu.Unlock()
	d.hydrateRunsFromDisk()
	_ = MigrateSpacesDedupe()
	if err := d.writeDiscovery(); err != nil {
		_ = ln.Close()
		return "", nil, err
	}
	d.httpSrv = &http.Server{
		Handler:           d.routes(),
		ReadHeaderTimeout: 5 * time.Second,
	}
	go func() { _ = d.httpSrv.Serve(ln) }()
	var once sync.Once
	cleanup = func() {
		once.Do(func() {
			ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
			defer cancel()
			_ = d.Shutdown(ctx)
		})
	}
	return d.Addr(), cleanup, nil
}
