// Package sdk is a compact Go embedding API for harnix.
package sdk

import (
	"context"
	"path/filepath"

	"github.com/Cole-Z/harnix/internal/config"
	"github.com/Cole-Z/harnix/internal/harness"
	"github.com/Cole-Z/harnix/internal/provider"
	"github.com/Cole-Z/harnix/internal/tools"
)

// Options configures an embedded harness run.
type Options struct {
	WorkDir  string
	Config   *config.Config
	Provider provider.Provider
	Model    string
	Listener harness.Listener
	System   string
	ResumeID string
	TraceID  string
}

// Result is the outcome of an embedded run.
type Result struct {
	State    *harness.State
	ExitCode int
}

// Run executes a prompt with the given options.
func Run(ctx context.Context, prompt string, opts Options) (*Result, error) {
	cfg := opts.Config
	if cfg == nil {
		cfg = config.Default()
		cfg.Provider.Name = "mock"
		cfg.Model = "mock-demo"
	}
	prov := opts.Provider
	if prov == nil {
		var err error
		prov, err = provider.New(provider.Config{
			Name:    cfg.Provider.Name,
			BaseURL: cfg.Provider.BaseURL,
			APIKey:  cfg.Provider.APIKey,
			Model:   first(opts.Model, cfg.Model),
		})
		if err != nil {
			return nil, err
		}
	}
	wd := opts.WorkDir
	if wd == "" {
		wd = "."
	}
	harnixDir := filepath.Join(wd, ".harnix")
	reg := tools.NewRegistry(wd, filepath.Join(harnixDir, "blobs"), cfg.Tools)
	h, err := harness.New(harness.Options{
		WorkDir:   wd,
		HarnixDir: harnixDir,
		Config:    cfg,
		Provider:  prov,
		Model:     first(opts.Model, cfg.Model),
		Tools:     reg,
		Listener:  opts.Listener,
		System:    opts.System,
		ResumeID:  opts.ResumeID,
		TraceID:   opts.TraceID,
	})
	if err != nil {
		return nil, err
	}
	st, code := h.Run(ctx, prompt)
	return &Result{State: st, ExitCode: code}, nil
}

// NewMockProvider returns the deterministic demo provider.
func NewMockProvider() provider.Provider {
	return provider.NewMock(provider.Config{Name: "mock", Model: "mock-demo"})
}

func first(a, b string) string {
	if a != "" {
		return a
	}
	return b
}
