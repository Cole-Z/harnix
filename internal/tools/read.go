package tools

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
	"strings"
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

func (r *Registry) resolvePath(path string) (string, error) {
	path = strings.TrimSpace(path)
	if path == "" {
		return "", fmt.Errorf("empty path")
	}
	root, err := filepath.Abs(r.WorkDir)
	if err != nil {
		return "", err
	}
	var full string
	if filepath.IsAbs(path) {
		full = filepath.Clean(path)
	} else {
		full = filepath.Clean(filepath.Join(root, path))
	}
	// Ensure path stays within workdir (allow equal root).
	rel, err := filepath.Rel(root, full)
	if err != nil || strings.HasPrefix(rel, "..") {
		return "", fmt.Errorf("path %q escapes workdir", path)
	}
	return full, nil
}
