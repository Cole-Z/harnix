package tools

import (
	"context"
	"os"
)

// Read reads a workspace file with path safety and backpressure.
func (r *Registry) Read(ctx context.Context, path string) (Result, error) {
	_ = ctx
	full, err := r.resolvePath(path)
	if err != nil {
		return Result{Error: err.Error()}, err
	}
	data, err := os.ReadFile(full)
	if err != nil {
		return Result{Error: err.Error()}, err
	}
	return ApplyBackpressure(r.BlobDir, data, r.SpillMax), nil
}
