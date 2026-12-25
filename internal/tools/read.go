package tools

import (
	"context"
	"fmt"
	"os"
)

// Read reads a workspace file with path safety and backpressure.
func (r *Registry) Read(ctx context.Context, path string) (Result, error) {
	_ = ctx
	full, err := r.resolvePath(path)
	if err != nil {
		return Result{Error: err.Error()}, err
	}
	info, err := os.Stat(full)
	if err != nil {
		return Result{Error: err.Error()}, err
	}
	const maxReadBytes = 10 << 20
	if info.Size() > maxReadBytes {
		err := fmt.Errorf("file exceeds 10 MiB read cap")
		return Result{Error: err.Error()}, err
	}
	data, err := os.ReadFile(full)
	if err != nil {
		return Result{Error: err.Error()}, err
	}
	return ApplyBackpressure(r.BlobDir, data, r.SpillMax), nil
}
