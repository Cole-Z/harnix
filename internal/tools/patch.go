package tools

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
)

var hunkHeaderRE = regexp.MustCompile(`^@@\s+-(\d+)(?:,(\d+))?\s+\+(\d+)(?:,(\d+))?\s@@`)

// Patch applies a unified diff, search/replace, or write/create.
func (r *Registry) Patch(ctx context.Context, args map[string]any) (Result, error) {
	if err := ctx.Err(); err != nil {
		return Result{Error: err.Error()}, err
	}
	path := StringArg(args, "path")
	if path == "" {
		return Result{Error: "path required"}, fmt.Errorf("path required")
	}
	create, _ := args["create"].(bool)
	overwrite, _ := args["overwrite"].(bool)
	content, _ := args["content"].(string)
	patch, _ := args["patch"].(string)

	if create || content != "" {
		full, err := r.resolvePathForCreate(path)
		if err != nil {
			return Result{Error: err.Error()}, err
		}
		if create {
			if _, err := os.Lstat(full); err == nil && !overwrite {
				return Result{Error: fmt.Sprintf("file exists: %s (set overwrite=true)", path)}, fmt.Errorf("file exists")
			}
		}
		if err := os.MkdirAll(filepath.Dir(full), 0o700); err != nil {
			return Result{Error: err.Error()}, err
		}
		body := content
		if body == "" {
			body = patch
		}
		if err := atomicWrite(full, []byte(body), 0o600); err != nil {
			return Result{Error: err.Error()}, err
		}
		msg := fmt.Sprintf("wrote %d bytes to %s", len(body), path)
		return Result{Output: msg, RawBytes: len(msg), ContextBytes: len(msg)}, nil
	}

	if patch == "" {
		return Result{Error: "patch or content required"}, fmt.Errorf("patch or content required")
	}
	full, err := r.resolvePath(path)
	if err != nil {
		return Result{Error: err.Error()}, err
	}
	origBytes, err := os.ReadFile(full)
	if err != nil {
		return Result{Error: err.Error()}, err
	}
	crlf := bytesHasCRLF(origBytes)
	orig := string(origBytes)
	if crlf {
		orig = strings.ReplaceAll(orig, "\r\n", "\n")
	}

	var updated string
	if strings.Contains(patch, "<<<OLD") && strings.Contains(patch, ">>>NEW") {
		updated, err = applySearchReplace(orig, normalizeNewlines(patch))
	} else {
		updated, err = applyUnifiedDiff(orig, normalizeNewlines(patch))
	}
	if err != nil {
		return Result{Error: err.Error()}, err
	}
	out := updated
	if crlf {
		out = strings.ReplaceAll(updated, "\n", "\r\n")
	}
	if err := atomicWrite(full, []byte(out), 0o600); err != nil {
		return Result{Error: err.Error()}, err
	}
	msg := fmt.Sprintf("patched %s (%d → %d bytes)", path, len(origBytes), len(out))
	return Result{Output: msg, RawBytes: len(msg), ContextBytes: len(msg)}, nil
}

func normalizeNewlines(s string) string {
	return strings.ReplaceAll(s, "\r\n", "\n")
}

func bytesHasCRLF(b []byte) bool {
	return strings.Contains(string(b), "\r\n")
}

func applySearchReplace(orig, patch string) (string, error) {
	const oldMark = "<<<OLD"
	const midMark = "==="
	const newMark = ">>>NEW"
	start := strings.Index(patch, oldMark)
	mid := strings.Index(patch, midMark)
	end := strings.Index(patch, newMark)
	if start < 0 || mid < 0 || end < 0 || start >= mid || mid >= end {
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

type hunk struct {
	oldStart int
	lines    []string // prefixed with ' ','-','+'
}

func applyUnifiedDiff(orig, patch string) (string, error) {
	origLines := splitKeepNL(orig)
	hunks, err := parseHunks(patch)
	if err != nil {
		return "", err
	}
	if len(hunks) == 0 {
		return "", fmt.Errorf("no hunks found in patch")
	}
	var out []string
	cursor := 0 // 0-based index into origLines
	for _, h := range hunks {
		start := h.oldStart - 1
		if start < 0 {
			start = 0
		}
		if start < cursor {
			return "", fmt.Errorf("overlapping or out-of-order hunk at line %d", h.oldStart)
		}
		out = append(out, origLines[cursor:start]...)
		cursor = start
		for _, pl := range h.lines {
			if pl == "" {
				continue
			}
			tag := pl[0]
			body := ""
			if len(pl) > 1 {
				body = pl[1:]
			}
			switch tag {
			case ' ':
				if cursor >= len(origLines) || stripNL(origLines[cursor]) != body {
					return "", fmt.Errorf("context mismatch at line %d: want %q", cursor+1, body)
				}
				out = append(out, origLines[cursor])
				cursor++
			case '-':
				if cursor >= len(origLines) || stripNL(origLines[cursor]) != body {
					return "", fmt.Errorf("delete mismatch at line %d: want %q", cursor+1, body)
				}
				cursor++
			case '+':
				nl := "\n"
				if !strings.HasSuffix(orig, "\n") && cursor >= len(origLines) {
					nl = ""
				}
				out = append(out, body+nl)
			case '\\':
				// "\ No newline at end of file" — strip trailing NL from last out line
				if strings.Contains(pl, "No newline") && len(out) > 0 {
					out[len(out)-1] = stripNL(out[len(out)-1])
				}
			default:
				return "", fmt.Errorf("unrecognized patch line: %q", pl)
			}
		}
	}
	out = append(out, origLines[cursor:]...)
	return strings.Join(out, ""), nil
}

func parseHunks(patch string) ([]hunk, error) {
	var hunks []hunk
	var cur *hunk
	rawLines := strings.Split(strings.TrimSuffix(patch, "\n"), "\n")
	for i, line := range rawLines {
		if strings.HasPrefix(line, "---") || strings.HasPrefix(line, "+++") {
			continue
		}
		if m := hunkHeaderRE.FindStringSubmatch(line); m != nil {
			if cur != nil {
				hunks = append(hunks, *cur)
			}
			oldStart, _ := strconv.Atoi(m[1])
			cur = &hunk{oldStart: oldStart}
			continue
		}
		if cur == nil {
			// tolerate leading blank / noise
			continue
		}
		if line == "" {
			// Blank context (no prefix). Ignore a final empty artifact from
			// splitting a trailing newline — only keep interior blanks.
			if i == len(rawLines)-1 {
				continue
			}
			cur.lines = append(cur.lines, " ")
			continue
		}
		switch line[0] {
		case ' ', '-', '+', '\\':
			cur.lines = append(cur.lines, line)
		default:
			return nil, fmt.Errorf("invalid hunk line: %q", line)
		}
	}
	if cur != nil {
		hunks = append(hunks, *cur)
	}
	return hunks, nil
}

func splitKeepNL(s string) []string {
	if s == "" {
		return nil
	}
	parts := strings.SplitAfter(s, "\n")
	if parts[len(parts)-1] == "" {
		parts = parts[:len(parts)-1]
	}
	return parts
}

func stripNL(s string) string {
	return strings.TrimSuffix(s, "\n")
}

func atomicWrite(path string, data []byte, mode os.FileMode) error {
	dir := filepath.Dir(path)
	tmp, err := os.CreateTemp(dir, ".harnix-write-*.tmp")
	if err != nil {
		return err
	}
	name := tmp.Name()
	if _, err := tmp.Write(data); err != nil {
		_ = tmp.Close()
		_ = os.Remove(name)
		return err
	}
	if err := tmp.Chmod(mode); err != nil {
		_ = tmp.Close()
		_ = os.Remove(name)
		return err
	}
	if err := tmp.Close(); err != nil {
		_ = os.Remove(name)
		return err
	}
	return os.Rename(name, path)
}
