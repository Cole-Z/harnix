package tools

import (
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"os"
	"path/filepath"
	"strings"

	"github.com/Cole-Z/harnix/internal/secrets"
)

const defaultSpillThreshold = 4096

// ApplyBackpressure spills oversized output to a content-addressed blob and
// returns a compact head/tail preview plus the blob path.
// Spill happens only when preview would be smaller than raw bytes.
func ApplyBackpressure(blobDir string, data []byte, threshold int) Result {
	if threshold <= 0 {
		threshold = defaultSpillThreshold
	}
	data = []byte(secrets.Redact(string(data)))
	raw := len(data)
	if raw <= threshold {
		return Result{
			Output:       string(data),
			RawBytes:     raw,
			ContextBytes: raw,
			Spilled:      false,
		}
	}
	sum := sha256.Sum256(data)
	hash := hex.EncodeToString(sum[:])
	if err := os.MkdirAll(blobDir, 0o700); err != nil {
		return Result{Error: fmt.Sprintf("blob dir: %v", err), RawBytes: raw}
	}
	blobPath := filepath.Join(blobDir, hash)
	if _, err := os.Stat(blobPath); err != nil {
		tmp, err := os.CreateTemp(blobDir, "blob-*.tmp")
		if err != nil {
			return Result{Error: fmt.Sprintf("temp blob: %v", err), RawBytes: raw}
		}
		tmpName := tmp.Name()
		if _, err := tmp.Write(data); err != nil {
			_ = tmp.Close()
			_ = os.Remove(tmpName)
			return Result{Error: fmt.Sprintf("write blob: %v", err), RawBytes: raw}
		}
		_ = tmp.Close()
		_ = os.Chmod(tmpName, 0o600)
		if err := os.Rename(tmpName, blobPath); err != nil {
			_ = os.Remove(tmpName)
			return Result{Error: fmt.Sprintf("rename blob: %v", err), RawBytes: raw}
		}
	}
	headN := threshold / 2
	tailN := threshold - headN
	if headN > raw {
		headN = raw
	}
	if tailN > raw-headN {
		tailN = raw - headN
	}
	head := string(data[:headN])
	tail := string(data[raw-tailN:])
	preview := fmt.Sprintf(
		"[harnix:backpressure spilled %d bytes → %s]\n--- head (%d B) ---\n%s\n--- tail (%d B) ---\n%s\n",
		raw, blobPath, headN, head, tailN, tail,
	)
	if len(preview) >= raw {
		// Never spill if preview isn't smaller.
		return Result{Output: string(data), RawBytes: raw, ContextBytes: raw, Spilled: false}
	}
	return Result{
		Output:       preview,
		RawBytes:     raw,
		ContextBytes: len(preview),
		BlobPath:     blobPath,
		BlobHash:     hash,
		Spilled:      true,
	}
}

// MergeStreams concatenates stdout/stderr with labels for backpressure.
func MergeStreams(stdout, stderr []byte) []byte {
	var b strings.Builder
	if len(stdout) > 0 {
		b.Write(stdout)
	}
	if len(stderr) > 0 {
		if b.Len() > 0 {
			b.WriteString("\n")
		}
		b.WriteString("[stderr]\n")
		b.Write(stderr)
	}
	return []byte(b.String())
}

// BoundedWriter caps memory while capturing command output.
type BoundedWriter struct {
	Max  int
	buf  []byte
	n    int
	full bool
}

func NewBoundedWriter(max int) *BoundedWriter {
	if max <= 0 {
		max = 16 << 20
	}
	return &BoundedWriter{Max: max, buf: make([]byte, 0, min(max, 64*1024))}
}

func (w *BoundedWriter) Write(p []byte) (int, error) {
	w.n += len(p)
	if w.full {
		return len(p), nil
	}
	remain := w.Max - len(w.buf)
	if remain <= 0 {
		w.full = true
		return len(p), nil
	}
	if len(p) > remain {
		w.buf = append(w.buf, p[:remain]...)
		w.full = true
	} else {
		w.buf = append(w.buf, p...)
	}
	return len(p), nil
}

func (w *BoundedWriter) Bytes() []byte { return w.buf }
func (w *BoundedWriter) Total() int    { return w.n }
func (w *BoundedWriter) Truncated() bool {
	return w.full || w.n > len(w.buf)
}
