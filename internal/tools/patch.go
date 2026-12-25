package tools

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
	"strings"
)

// Patch applies a simple unified-diff-like patch or writes full content.
func (r *Registry) Patch(ctx context.Context, args map[string]any) (Result, error) {
	_ = ctx
	path := StringArg(args, "path")
	if path == "" {
		return Result{Error: "path required"}, fmt.Errorf("path required")
	}
	full, err := r.resolvePath(path)
	if err != nil {
		return Result{Error: err.Error()}, err
	}
	create, _ := args["create"].(bool)
	content, _ := args["content"].(string)
	patch, _ := args["patch"].(string)

	if create || content != "" {
		if err := os.MkdirAll(filepath.Dir(full), 0o755); err != nil {
			return Result{Error: err.Error()}, err
		}
		body := content
		if body == "" {
			body = patch
		}
		if err := os.WriteFile(full, []byte(body), 0o644); err != nil {
			return Result{Error: err.Error()}, err
		}
		msg := fmt.Sprintf("wrote %d bytes to %s", len(body), path)
		return Result{Output: msg, RawBytes: len(msg), ContextBytes: len(msg)}, nil
	}

	if patch == "" {
		return Result{Error: "patch or content required"}, fmt.Errorf("patch or content required")
	}

	orig, err := os.ReadFile(full)
	if err != nil {
		return Result{Error: err.Error()}, err
	}
	updated, err := applySimplePatch(string(orig), patch)
	if err != nil {
		return Result{Error: err.Error()}, err
	}
	if err := os.WriteFile(full, []byte(updated), 0o644); err != nil {
		return Result{Error: err.Error()}, err
	}
	msg := fmt.Sprintf("patched %s (%d → %d bytes)", path, len(orig), len(updated))
	return Result{Output: msg, RawBytes: len(msg), ContextBytes: len(msg)}, nil
}

// applySimplePatch supports a minimal unified-diff subset and search/replace blocks.
// Format A: lines starting with --- / +++ / @@ are ignored; ' ' keep, '-' remove, '+' add.
// Format B: <<<OLD ... === ... >>>NEW search/replace.
func applySimplePatch(orig, patch string) (string, error) {
	if strings.Contains(patch, "<<<OLD") && strings.Contains(patch, ">>>NEW") {
		return applySearchReplace(orig, patch)
	}
	lines := strings.Split(orig, "\n")
	var out []string
	i := 0
	for _, pl := range strings.Split(patch, "\n") {
		if strings.HasPrefix(pl, "---") || strings.HasPrefix(pl, "+++") || strings.HasPrefix(pl, "@@") {
			continue
		}
		if pl == "" && i >= len(lines) {
			continue
		}
		if len(pl) == 0 {
			continue
		}
		switch pl[0] {
		case ' ':
			want := pl[1:]
			if i >= len(lines) || lines[i] != want {
				return "", fmt.Errorf("context mismatch at line %d", i+1)
			}
			out = append(out, lines[i])
			i++
		case '-':
			want := pl[1:]
			if i >= len(lines) || lines[i] != want {
				return "", fmt.Errorf("delete mismatch at line %d", i+1)
			}
			i++
		case '+':
			out = append(out, pl[1:])
		default:
			// treat as context line without prefix
			if i < len(lines) && lines[i] == pl {
				out = append(out, lines[i])
				i++
			} else {
				return "", fmt.Errorf("unrecognized patch line: %q", pl)
			}
		}
	}
	for ; i < len(lines); i++ {
		out = append(out, lines[i])
	}
	return strings.Join(out, "\n"), nil
}

func applySearchReplace(orig, patch string) (string, error) {
	const oldMark = "<<<OLD"
	const midMark = "==="
	const newMark = ">>>NEW"
	start := strings.Index(patch, oldMark)
	mid := strings.Index(patch, midMark)
	end := strings.Index(patch, newMark)
	if start < 0 || mid < 0 || end < 0 || !(start < mid && mid < end) {
		return "", fmt.Errorf("invalid search/replace markers")
	}
	old := strings.TrimPrefix(patch[start+len(oldMark):mid], "\n")
	old = strings.TrimSuffix(old, "\n")
	neu := strings.TrimPrefix(patch[end+len(newMark):], "\n")
	if !strings.Contains(orig, old) {
		return "", fmt.Errorf("search block not found in file")
	}
	return strings.Replace(orig, old, neu, 1), nil
}
