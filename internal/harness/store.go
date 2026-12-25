package harness

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"strings"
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
		if err := os.MkdirAll(d, 0o755); err != nil {
			return nil, err
		}
	}
	return &Store{Root: harnixDir}, nil
}

func (s *Store) runDir(id string) string {
	return filepath.Join(s.Root, "runs", id)
}

// InitRun creates the run directory and initial state/events files.
func (s *Store) InitRun(st *State) error {
	dir := s.runDir(st.RunID)
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return err
	}
	if err := s.SaveState(st); err != nil {
		return err
	}
	events := filepath.Join(dir, "events.jsonl")
	f, err := os.OpenFile(events, os.O_CREATE|os.O_WRONLY, 0o644)
	if err != nil {
		return err
	}
	return f.Close()
}

// SaveState writes compaction-safe state.json.
func (s *Store) SaveState(st *State) error {
	dir := s.runDir(st.RunID)
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return err
	}
	data, err := json.MarshalIndent(st, "", "  ")
	if err != nil {
		return err
	}
	tmp := filepath.Join(dir, "state.json.tmp")
	if err := os.WriteFile(tmp, data, 0o644); err != nil {
		return err
	}
	return os.Rename(tmp, filepath.Join(dir, "state.json"))
}

// LoadState loads state.json for a run.
func (s *Store) LoadState(id string) (*State, error) {
	data, err := os.ReadFile(filepath.Join(s.runDir(id), "state.json"))
	if err != nil {
		return nil, fmt.Errorf("load state %s: %w", id, err)
	}
	var st State
	if err := json.Unmarshal(data, &st); err != nil {
		return nil, err
	}
	return &st, nil
}

// AppendEvent appends one JSONL event.
func (s *Store) AppendEvent(id string, ev Event) error {
	path := filepath.Join(s.runDir(id), "events.jsonl")
	f, err := os.OpenFile(path, os.O_APPEND|os.O_CREATE|os.O_WRONLY, 0o644)
	if err != nil {
		return err
	}
	defer f.Close()
	b, err := json.Marshal(ev)
	if err != nil {
		return err
	}
	_, err = f.Write(append(b, '\n'))
	return err
}

// LoadEvents reads all events for a run.
func (s *Store) LoadEvents(id string) ([]Event, error) {
	data, err := os.ReadFile(filepath.Join(s.runDir(id), "events.jsonl"))
	if err != nil {
		return nil, err
	}
	var out []Event
	for _, line := range strings.Split(string(data), "\n") {
		line = strings.TrimSpace(line)
		if line == "" {
			continue
		}
		var ev Event
		if err := json.Unmarshal([]byte(line), &ev); err != nil {
			continue
		}
		out = append(out, ev)
	}
	return out, nil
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
