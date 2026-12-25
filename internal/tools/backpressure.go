package tools

import (
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"os"
	"path/filepath"
	"strings"
)

const defaultSpillThreshold = 4096

// ApplyBackpressure spills oversized output to a content-addressed blob and
// returns a compact head/tail preview plus the blob path.
func ApplyBackpressure(blobDir string, data []byte, threshold int) Result {
	if threshold <= 0 {
		threshold = defaultSpillThreshold
	}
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
	if err := os.MkdirAll(blobDir, 0o755); err != nil {
		return Result{Error: fmt.Sprintf("blob dir: %v", err), RawBytes: raw}
	}
	blobPath := filepath.Join(blobDir, hash)
	if _, err := os.Stat(blobPath); err != nil {
		if err := os.WriteFile(blobPath, data, 0o644); err != nil {
			return Result{Error: fmt.Sprintf("write blob: %v", err), RawBytes: raw}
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
	return Result{
		Output:       preview,
		RawBytes:     raw,
		ContextBytes: len(preview),
		BlobPath:     blobPath,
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
