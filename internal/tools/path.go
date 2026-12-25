package tools

import (
	"fmt"
	"os"
	"path/filepath"
	"strings"
)

// resolvePath resolves path under workdir with symlink evaluation.
// Allows names like "..foo" inside the workspace while blocking escapes via "..".
func (r *Registry) resolvePath(path string) (string, error) {
	return resolveUnder(r.WorkDir, path, false)
}

// resolvePathForCreate resolves a path that may not exist yet (patch create).
func (r *Registry) resolvePathForCreate(path string) (string, error) {
	return resolveUnder(r.WorkDir, path, true)
}

func resolveUnder(workDir, path string, allowMissing bool) (string, error) {
	path = strings.TrimSpace(path)
	if path == "" {
		return "", fmt.Errorf("empty path")
	}
	rootAbs, err := filepath.Abs(workDir)
	if err != nil {
		return "", err
	}
	rootEval, err := filepath.EvalSymlinks(rootAbs)
	if err != nil {
		// workdir may not exist yet in tests
		rootEval = rootAbs
	}

	var candidate string
	if filepath.IsAbs(path) {
		candidate = filepath.Clean(path)
	} else {
		candidate = filepath.Clean(filepath.Join(rootAbs, path))
	}

	check := candidate
	if allowMissing {
		if _, err := os.Lstat(candidate); err != nil {
			// Walk up to an existing parent for symlink evaluation.
			parent := filepath.Dir(candidate)
			for {
				if _, err := os.Lstat(parent); err == nil {
					check = parent
					break
				}
				next := filepath.Dir(parent)
				if next == parent {
					check = rootAbs
					break
				}
				parent = next
			}
		}
	}

	eval, err := filepath.EvalSymlinks(check)
	if err != nil {
		if !allowMissing {
			return "", fmt.Errorf("resolve path: %w", err)
		}
		eval = check
	}

	// If we evaluated a parent, rebuild the full path under the evaluated parent.
	full := eval
	if allowMissing && check != candidate {
		relTail, relErr := filepath.Rel(check, candidate)
		if relErr != nil {
			return "", relErr
		}
		full = filepath.Clean(filepath.Join(eval, relTail))
	} else if !allowMissing {
		full = eval
	} else if _, err := os.Lstat(candidate); err == nil {
		full = eval
	} else {
		full = candidate
		if pe, err := filepath.EvalSymlinks(filepath.Dir(candidate)); err == nil {
			full = filepath.Join(pe, filepath.Base(candidate))
		}
	}

	if !underRoot(rootEval, full) {
		return "", fmt.Errorf("path %q escapes workdir", path)
	}
	return full, nil
}

func underRoot(root, target string) bool {
	rel, err := filepath.Rel(root, target)
	if err != nil {
		return false
	}
	if rel == ".." {
		return false
	}
	sep := string(filepath.Separator)
	if strings.HasPrefix(rel, ".."+sep) {
		return false
	}
	return true
}
