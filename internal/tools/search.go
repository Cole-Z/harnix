package tools

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
	"strings"
)

var skipDirs = map[string]bool{
	".git": true, ".harnix": true, "node_modules": true, "vendor": true,
	".idea": true, ".vscode": true, "dist": true, "bin": true,
}

// Search walks the workspace for literal substring matches.
func (r *Registry) Search(ctx context.Context, query, root string) (Result, error) {
	if strings.TrimSpace(query) == "" {
		return Result{Error: "query required"}, fmt.Errorf("query required")
	}
	if root == "" {
		root = "."
	}
	base, err := r.resolvePath(root)
	if err != nil {
		return Result{Error: err.Error()}, err
	}
	var matches []string
	const maxMatches = 50
	err = filepath.WalkDir(base, func(path string, d os.DirEntry, err error) error {
		if err != nil {
			return nil
		}
		select {
		case <-ctx.Done():
			return ctx.Err()
		default:
		}
		name := d.Name()
		if d.IsDir() {
			if skipDirs[name] {
				return filepath.SkipDir
			}
			return nil
		}
		info, err := d.Info()
		if err != nil || info.Size() > 1<<20 {
			return nil
		}
		data, err := os.ReadFile(path)
		if err != nil {
			return nil
		}
		// Skip obvious binaries.
		if strings.ContainsRune(string(data[:min(512, len(data))]), 0) {
			return nil
		}
		rel, _ := filepath.Rel(r.WorkDir, path)
		lines := strings.Split(string(data), "\n")
		for i, line := range lines {
			if strings.Contains(line, query) {
				matches = append(matches, fmt.Sprintf("%s:%d:%s", rel, i+1, truncate(line, 160)))
				if len(matches) >= maxMatches {
					return fmt.Errorf("max matches")
				}
			}
		}
		return nil
	})
	if err != nil && err.Error() != "max matches" && err != context.Canceled {
		// continue with partial
		if !strings.Contains(err.Error(), "max matches") {
			return Result{Error: err.Error()}, err
		}
	}
	out := strings.Join(matches, "\n")
	if out == "" {
		out = "no matches"
	}
	return ApplyBackpressure(r.BlobDir, []byte(out), r.SpillMax), nil
}

func truncate(s string, n int) string {
	if len(s) <= n {
		return s
	}
	return s[:n] + "…"
}

func min(a, b int) int {
	if a < b {
		return a
	}
	return b
}
