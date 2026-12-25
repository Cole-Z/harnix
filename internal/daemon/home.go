package daemon

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"sync"
)

const (
	homeDirPerm  = 0o700
	homeFilePerm = 0o600
)

var (
	homeMu      sync.Mutex
	homeOverride string
)

// SetHomeOverride forces ~/.harnix for tests.
func SetHomeOverride(dir string) {
	homeMu.Lock()
	defer homeMu.Unlock()
	homeOverride = dir
}

// HomeDir returns ~/.harnix (or override).
func HomeDir() (string, error) {
	homeMu.Lock()
	ov := homeOverride
	homeMu.Unlock()
	if ov != "" {
		return ov, nil
	}
	home, err := os.UserHomeDir()
	if err != nil {
		return "", err
	}
	return filepath.Join(home, ".harnix"), nil
}

func ensureHome() (string, error) {
	dir, err := HomeDir()
	if err != nil {
		return "", err
	}
	if err := os.MkdirAll(dir, homeDirPerm); err != nil {
		return "", err
	}
	return dir, nil
}

func writeJSONAtomic(path string, v any) error {
	dir := filepath.Dir(path)
	if err := os.MkdirAll(dir, homeDirPerm); err != nil {
		return err
	}
	data, err := json.MarshalIndent(v, "", "  ")
	if err != nil {
		return err
	}
	tmp, err := os.CreateTemp(dir, ".harnix-*.tmp")
	if err != nil {
		return err
	}
	name := tmp.Name()
	if _, err := tmp.Write(data); err != nil {
		_ = tmp.Close()
		_ = os.Remove(name)
		return err
	}
	_ = tmp.Chmod(homeFilePerm)
	if err := tmp.Close(); err != nil {
		_ = os.Remove(name)
		return err
	}
	return os.Rename(name, path)
}

func readJSON(path string, v any) error {
	data, err := os.ReadFile(path)
	if err != nil {
		return err
	}
	return json.Unmarshal(data, v)
}

func discoveryPath() (string, error) {
	dir, err := ensureHome()
	if err != nil {
		return "", err
	}
	return filepath.Join(dir, "daemon.json"), nil
}

func spacesPath() (string, error) {
	dir, err := ensureHome()
	if err != nil {
		return "", err
	}
	return filepath.Join(dir, "spaces.json"), nil
}

func policyPath() (string, error) {
	dir, err := ensureHome()
	if err != nil {
		return "", err
	}
	return filepath.Join(dir, "policy.json"), nil
}

func mcpPath() (string, error) {
	dir, err := ensureHome()
	if err != nil {
		return "", err
	}
	return filepath.Join(dir, "mcp.json"), nil
}

func loadSpaces() (*SpaceStore, error) {
	p, err := spacesPath()
	if err != nil {
		return nil, err
	}
	var s SpaceStore
	if err := readJSON(p, &s); err != nil {
		if os.IsNotExist(err) {
			return &SpaceStore{Version: 1, Spaces: []Space{}}, nil
		}
		return nil, err
	}
	if s.Spaces == nil {
		s.Spaces = []Space{}
	}
	if s.Version == 0 {
		s.Version = 1
	}
	return &s, nil
}

func saveSpaces(s *SpaceStore) error {
	p, err := spacesPath()
	if err != nil {
		return err
	}
	return writeJSONAtomic(p, s)
}

func defaultPolicy() PolicyView {
	return PolicyView{
		Allow: []string{"read", "search"},
		Ask:   []string{"shell", "patch"},
		Deny:  []string{},
	}
}

func loadPolicy() (PolicyView, error) {
	p, err := policyPath()
	if err != nil {
		return PolicyView{}, err
	}
	var pol PolicyView
	if err := readJSON(p, &pol); err != nil {
		if os.IsNotExist(err) {
			return defaultPolicy(), nil
		}
		return PolicyView{}, err
	}
	return pol, nil
}

func savePolicy(pol PolicyView) error {
	p, err := policyPath()
	if err != nil {
		return err
	}
	return writeJSONAtomic(p, pol)
}

type mcpStore struct {
	Version int             `json:"version"`
	Servers []MCPConnection `json:"servers"`
}

func loadMCP() (*mcpStore, error) {
	p, err := mcpPath()
	if err != nil {
		return nil, err
	}
	var s mcpStore
	if err := readJSON(p, &s); err != nil {
		if os.IsNotExist(err) {
			return &mcpStore{Version: 1, Servers: []MCPConnection{}}, nil
		}
		return nil, err
	}
	if s.Servers == nil {
		s.Servers = []MCPConnection{}
	}
	return &s, nil
}

func saveMCP(s *mcpStore) error {
	p, err := mcpPath()
	if err != nil {
		return err
	}
	return writeJSONAtomic(p, s)
}

// ReadDiscovery loads ~/.harnix/daemon.json if present.
func ReadDiscovery() (*DiscoveryFile, error) {
	p, err := discoveryPath()
	if err != nil {
		return nil, err
	}
	var d DiscoveryFile
	if err := readJSON(p, &d); err != nil {
		return nil, err
	}
	if d.Addr == "" || d.Token == "" {
		return nil, fmt.Errorf("incomplete daemon discovery file")
	}
	return &d, nil
}
