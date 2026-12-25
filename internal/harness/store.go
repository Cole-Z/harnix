package harness

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"strings"

	"github.com/Cole-Z/harnix/internal/provider"
	"github.com/Cole-Z/harnix/internal/secrets"
)

const (
	dirPerm  = 0o700
	filePerm = 0o600
)

// Store persists runs under .harnix/runs/<id>/.
type Store struct {
	Root string // .harnix
}

// NewStore ensures directory layout.
func NewStore(harnixDir string) (*Store, error) {
	for _, d := range []string{
		harnixDir,
		filepath.Join(harnixDir, "runs"),
		filepath.Join(harnixDir, "blobs"),
	} {
		if err := os.MkdirAll(d, dirPerm); err != nil {
			return nil, err
		}
	}
	return &Store{Root: harnixDir}, nil
}

// SafeRunID rejects unsafe run identifiers.
func SafeRunID(id string) error {
	if id == "" {
		return fmt.Errorf("empty run id")
	}
	if id == "." || strings.Contains(id, ".") || strings.Contains(id, "..") || strings.ContainsAny(id, `/\`) {
		return fmt.Errorf("invalid run id %q", id)
	}
	if filepath.IsAbs(id) {
		return fmt.Errorf("absolute run id %q", id)
	}
	return nil
}

func (s *Store) runDir(id string) (string, error) {
	if err := SafeRunID(id); err != nil {
		return "", err
	}
	return filepath.Join(s.Root, "runs", id), nil
}

// InitRun creates the run directory and initial state/events files.
func (s *Store) InitRun(st *State) error {
	dir, err := s.runDir(st.RunID)
	if err != nil {
		return err
	}
	if err := os.MkdirAll(dir, dirPerm); err != nil {
		return err
	}
	if err := s.SaveState(st); err != nil {
		return err
	}
	events := filepath.Join(dir, "events.jsonl")
	return writeFileAtomic(events, nil, true)
}

// SaveState writes compaction-safe state.json.
func (s *Store) SaveState(st *State) error {
	dir, err := s.runDir(st.RunID)
	if err != nil {
		return err
	}
	if err := os.MkdirAll(dir, dirPerm); err != nil {
		return err
	}
	data, err := json.MarshalIndent(redactState(st), "", "  ")
	if err != nil {
		return err
	}
	return writeFileAtomic(filepath.Join(dir, "state.json"), data, false)
}

func redactState(st *State) *State {
	if st == nil {
		return nil
	}
	cp := *st
	cp.Prompt = secrets.Redact(st.Prompt)
	cp.LastError = secrets.Redact(st.LastError)
	if st.Messages != nil {
		cp.Messages = make([]provider.Message, len(st.Messages))
		for i, m := range st.Messages {
			m.Content = secrets.Redact(m.Content)
			cp.Messages[i] = m
		}
	}
	return &cp
}

// LoadState loads state.json for a run.
func (s *Store) LoadState(id string) (*State, error) {
	dir, err := s.runDir(id)
	if err != nil {
		return nil, err
	}
	data, err := os.ReadFile(filepath.Join(dir, "state.json"))
	if err != nil {
		return nil, fmt.Errorf("load state %s: %w", id, err)
	}
	var st State
	if err := json.Unmarshal(data, &st); err != nil {
		return nil, err
	}
	return &st, nil
}

// AppendEvent appends one JSONL event (payload redacted).
func (s *Store) AppendEvent(id string, ev Event) error {
	dir, err := s.runDir(id)
	if err != nil {
		return err
	}
	b, err := json.Marshal(ev)
	if err != nil {
		return err
	}
	line := append([]byte(secrets.Redact(string(b))), '\n')
	path := filepath.Join(dir, "events.jsonl")
	return appendFileAtomic(path, line)
}

// LoadEvents reads all events for a run. Corrupt lines are reported in corrupt;
// a non-nil error indicates the file could not be read.
func (s *Store) LoadEvents(id string) ([]Event, []error, error) {
	dir, err := s.runDir(id)
	if err != nil {
		return nil, nil, err
	}
	data, err := os.ReadFile(filepath.Join(dir, "events.jsonl"))
	if err != nil {
		return nil, nil, err
	}
	var out []Event
	var corrupt []error
	lines := strings.Split(string(data), "\n")
	for i, line := range lines {
		line = strings.TrimSpace(line)
		if line == "" {
			continue
		}
		var ev Event
		if err := json.Unmarshal([]byte(line), &ev); err != nil {
			corrupt = append(corrupt, fmt.Errorf("line %d: %w", i+1, err))
			continue
		}
		out = append(out, ev)
	}
	return out, corrupt, nil
}

// ListRuns returns run IDs sorted by mtime descending.
func (s *Store) ListRuns() ([]string, error) {
	entries, err := os.ReadDir(filepath.Join(s.Root, "runs"))
	if err != nil {
		if os.IsNotExist(err) {
			return nil, nil
		}
		return nil, err
	}
	type item struct {
		id  string
		mod int64
	}
	var items []item
	for _, e := range entries {
		if !e.IsDir() {
			continue
		}
		if err := SafeRunID(e.Name()); err != nil {
			continue
		}
		info, err := e.Info()
		if err != nil {
			continue
		}
		items = append(items, item{id: e.Name(), mod: info.ModTime().UnixNano()})
	}
	sort.Slice(items, func(i, j int) bool { return items[i].mod > items[j].mod })
	out := make([]string, len(items))
	for i, it := range items {
		out[i] = it.id
	}
	return out, nil
}

// BlobDir returns the shared blob directory.
func (s *Store) BlobDir() string {
	return filepath.Join(s.Root, "blobs")
}

func writeFileAtomic(path string, data []byte, createOnly bool) error {
	dir := filepath.Dir(path)
	if err := os.MkdirAll(dir, dirPerm); err != nil {
		return err
	}
	base := filepath.Base(path)
	tmp, err := os.CreateTemp(dir, base+".*.tmp")
	if err != nil {
		return err
	}
	tmpName := tmp.Name()
	defer func() { _ = os.Remove(tmpName) }()
	if data != nil {
		if _, err := tmp.Write(data); err != nil {
			_ = tmp.Close()
			return err
		}
	}
	if err := tmp.Chmod(filePerm); err != nil {
		_ = tmp.Close()
		return err
	}
	if err := tmp.Close(); err != nil {
		return err
	}
	if createOnly {
		if _, err := os.Stat(path); err == nil {
			return nil
		}
	}
	return os.Rename(tmpName, path)
}

func appendFileAtomic(path string, line []byte) error {
	dir := filepath.Dir(path)
	if err := os.MkdirAll(dir, dirPerm); err != nil {
		return err
	}
	f, err := os.OpenFile(path, os.O_APPEND|os.O_CREATE|os.O_WRONLY, filePerm)
	if err != nil {
		return err
	}
	_, werr := f.Write(line)
	cerr := f.Close()
	if werr != nil {
		return werr
	}
	return cerr
}
