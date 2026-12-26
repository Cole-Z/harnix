package daemon

import (
	"encoding/json"
	"fmt"
	"net"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"sync"
	"time"

	"github.com/google/uuid"
)

const (
	homeDirPerm  = 0o700
	homeFilePerm = 0o600
)

var (
	homeMu       sync.Mutex
	homeOverride string
	storeMu      sync.Mutex // serializes spaces/mcp/policy/runs persistence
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
	_ = os.Chmod(dir, homeDirPerm)
	return dir, nil
}

func writeJSONAtomic(path string, v any) error {
	dir := filepath.Dir(path)
	if err := os.MkdirAll(dir, homeDirPerm); err != nil {
		return err
	}
	_ = os.Chmod(dir, homeDirPerm)
	data, err := json.MarshalIndent(v, "", "  ")
	if err != nil {
		return err
	}
	tmp, err := os.CreateTemp(dir, ".harnix-*.tmp")
	if err != nil {
		return err
	}
	name := tmp.Name()
	cleanup := true
	defer func() {
		if cleanup {
			_ = os.Remove(name)
		}
	}()
	if _, err := tmp.Write(data); err != nil {
		_ = tmp.Close()
		return err
	}
	if err := applyOwnerOnlyPerms(tmp); err != nil {
		_ = tmp.Close()
		return err
	}
	if err := tmp.Close(); err != nil {
		return err
	}
	if err := os.Rename(name, path); err != nil {
		return err
	}
	cleanup = false
	_ = applyOwnerOnlyPath(path)
	return nil
}

func applyOwnerOnlyPerms(f *os.File) error {
	if runtime.GOOS == "windows" {
		return nil
	}
	return f.Chmod(homeFilePerm)
}

func applyOwnerOnlyPath(path string) error {
	if runtime.GOOS == "windows" {
		return nil
	}
	return os.Chmod(path, homeFilePerm)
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

// DiscoveryFilePath returns the absolute path to ~/.harnix/daemon.json.
func DiscoveryFilePath() (string, error) {
	return discoveryPath()
}

// isFilesystemRoot reports path that must not become a default workspace
// (GUI apps often start with cwd "/").
func isFilesystemRoot(p string) bool {
	clean := filepath.Clean(strings.TrimSpace(p))
	if clean == "" || clean == "." {
		return true
	}
	if clean == string(filepath.Separator) {
		return true
	}
	if vol := filepath.VolumeName(clean); vol != "" {
		rest := strings.TrimPrefix(clean, vol)
		if rest == `\` || rest == `/` || rest == "" {
			return true
		}
	}
	return false
}

// normalizeSpacePath returns an absolute, cleaned directory path for Spaces.
// Symlink evaluation is best-effort so identical folders reuse one Space.
func normalizeSpacePath(path string) (string, error) {
	trimmed := strings.TrimSpace(path)
	if trimmed == "" {
		return "", fmt.Errorf("path required")
	}
	abs, err := filepath.Abs(trimmed)
	if err != nil {
		return "", err
	}
	abs = filepath.Clean(abs)
	if eval, err := filepath.EvalSymlinks(abs); err == nil {
		abs = eval
	}
	return abs, nil
}

func sameSpacePath(a, b string) bool {
	na, errA := normalizeSpacePath(a)
	nb, errB := normalizeSpacePath(b)
	if errA != nil || errB != nil {
		return filepath.Clean(a) == filepath.Clean(b)
	}
	if runtime.GOOS == "windows" {
		return strings.EqualFold(na, nb)
	}
	return na == nb
}

// EnsureDefaultSpace seeds a demo Space when none exist so first-launch Run works.
// Always uses ~/.harnix/harnix-demo — never process cwd. GUI apps often start with
// cwd "/" (shown as a useless Space) or the .app/Contents path / source checkout
// ("desktop"), which confused v0.2.0 users.
func EnsureDefaultSpace() (*Space, error) {
	homeHarnix, err := HomeDir()
	if err != nil {
		homeHarnix = filepath.Join(mustHome(), ".harnix")
	}
	path := filepath.Join(homeHarnix, "harnix-demo")
	if err := os.MkdirAll(path, 0o755); err != nil {
		return nil, err
	}
	if norm, err := normalizeSpacePath(path); err == nil {
		path = norm
	}
	var created *Space
	err = mutateSpaces(func(st *SpaceStore) error {
		if len(st.Spaces) > 0 {
			created = &st.Spaces[0]
			return nil
		}
		sp := Space{
			ID:              uuid.NewString(),
			Name:            "harnix-demo",
			Path:            path,
			DefaultProvider: "mock",
			DefaultModel:    "mock-demo",
			Trust:           TrustUntrusted,
		}
		st.Spaces = append(st.Spaces, sp)
		created = &sp
		return nil
	})
	return created, err
}

func mustHome() string {
	h, err := os.UserHomeDir()
	if err != nil {
		return os.TempDir()
	}
	return h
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

func runsIndexPath() (string, error) {
	dir, err := ensureHome()
	if err != nil {
		return "", err
	}
	return filepath.Join(dir, "runs.json"), nil
}

func loadSpacesUnlocked() (*SpaceStore, error) {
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

func trustRank(t string) int {
	switch normalizeTrust(t) {
	case TrustTrusted:
		return 2
	case TrustReadOnly:
		return 1
	default:
		return 0
	}
}

// dedupeSpacesInPlace collapses Spaces that share the same normalized folder path.
// Prefer the highest trust level; on a tie keep the earliest entry. Returns whether
// the slice changed (callers should persist).
func dedupeSpacesInPlace(st *SpaceStore) bool {
	if st == nil || len(st.Spaces) < 2 {
		return false
	}
	type pick struct {
		idx   int
		space Space
	}
	best := map[string]pick{}
	order := make([]string, 0, len(st.Spaces))
	changed := false
	for i, sp := range st.Spaces {
		key := sp.Path
		if n, err := normalizeSpacePath(sp.Path); err == nil {
			key = n
			if runtime.GOOS == "windows" {
				key = strings.ToLower(key)
			}
			if sp.Path != n {
				sp.Path = n
				changed = true
			}
		}
		sp.Trust = spaceTrust(&sp)
		prev, ok := best[key]
		if !ok {
			best[key] = pick{idx: i, space: sp}
			order = append(order, key)
			continue
		}
		changed = true
		if trustRank(sp.Trust) > trustRank(prev.space.Trust) {
			best[key] = pick{idx: i, space: sp}
		}
	}
	if !changed && len(best) == len(st.Spaces) {
		return false
	}
	out := make([]Space, 0, len(order))
	for _, k := range order {
		out = append(out, best[k].space)
	}
	if len(out) == len(st.Spaces) && !changed {
		return false
	}
	st.Spaces = out
	return true
}

// MigrateSpacesDedupe rewrites spaces.json when duplicate folder paths exist
// (e.g. users who created the same Desktop Space multiple times on v0.2.0).
func MigrateSpacesDedupe() error {
	storeMu.Lock()
	defer storeMu.Unlock()
	st, err := loadSpacesUnlocked()
	if err != nil {
		return err
	}
	if !dedupeSpacesInPlace(st) {
		return nil
	}
	p, err := spacesPath()
	if err != nil {
		return err
	}
	return writeJSONAtomic(p, st)
}

func loadSpaces() (*SpaceStore, error) {
	storeMu.Lock()
	defer storeMu.Unlock()
	return loadSpacesUnlocked()
}

// mutateSpaces applies fn under the store mutex (read-modify-write atomic).
func mutateSpaces(fn func(*SpaceStore) error) error {
	storeMu.Lock()
	defer storeMu.Unlock()
	st, err := loadSpacesUnlocked()
	if err != nil {
		return err
	}
	if err := fn(st); err != nil {
		return err
	}
	p, err := spacesPath()
	if err != nil {
		return err
	}
	return writeJSONAtomic(p, st)
}

func defaultPolicy() PolicyView {
	return PolicyView{
		Allow: []string{"read", "search"},
		Ask:   []string{"shell", "patch"},
		Deny:  []string{},
	}
}

func loadPolicy() (PolicyView, error) {
	storeMu.Lock()
	defer storeMu.Unlock()
	p, err := policyPath()
	if err != nil {
		return PolicyView{}, err
	}
	var pol PolicyView
	if err := readJSON(p, &pol); err != nil {
		if os.IsNotExist(err) {
			return defaultPolicy(), nil
		}
		// fail-closed on corrupt policy
		return PolicyView{}, fmt.Errorf("corrupt policy.json: %w", err)
	}
	return pol, nil
}

func savePolicy(pol PolicyView) error {
	storeMu.Lock()
	defer storeMu.Unlock()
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

func loadMCPUnlocked() (*mcpStore, error) {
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

func loadMCP() (*mcpStore, error) {
	storeMu.Lock()
	defer storeMu.Unlock()
	return loadMCPUnlocked()
}

func mutateMCPStore(fn func(*mcpStore) error) error {
	storeMu.Lock()
	defer storeMu.Unlock()
	st, err := loadMCPUnlocked()
	if err != nil {
		return err
	}
	if err := fn(st); err != nil {
		return err
	}
	p, err := mcpPath()
	if err != nil {
		return err
	}
	return writeJSONAtomic(p, st)
}

type runsIndex struct {
	Version int          `json:"version"`
	Runs    []RunSummary `json:"runs"`
}

func loadRunsIndex() (*runsIndex, error) {
	storeMu.Lock()
	defer storeMu.Unlock()
	p, err := runsIndexPath()
	if err != nil {
		return nil, err
	}
	var idx runsIndex
	if err := readJSON(p, &idx); err != nil {
		if os.IsNotExist(err) {
			return &runsIndex{Version: 1, Runs: []RunSummary{}}, nil
		}
		return nil, err
	}
	if idx.Runs == nil {
		idx.Runs = []RunSummary{}
	}
	return &idx, nil
}

func persistRunSummary(sum RunSummary) error {
	storeMu.Lock()
	defer storeMu.Unlock()
	p, err := runsIndexPath()
	if err != nil {
		return err
	}
	var idx runsIndex
	if err := readJSON(p, &idx); err != nil {
		if !os.IsNotExist(err) {
			return err
		}
		idx = runsIndex{Version: 1}
	}
	found := false
	for i := range idx.Runs {
		if idx.Runs[i].ID == sum.ID {
			idx.Runs[i] = sum
			found = true
			break
		}
	}
	if !found {
		idx.Runs = append(idx.Runs, sum)
	}
	if idx.Version == 0 {
		idx.Version = 1
	}
	return writeJSONAtomic(p, idx)
}

// discoveryAddrLoopback reports whether addr (host:port or URL) is loopback-only.
func discoveryAddrLoopback(addr string) bool {
	a := strings.TrimSpace(addr)
	if a == "" {
		return false
	}
	if !strings.Contains(a, "://") {
		a = "http://" + a
	}
	u, err := url.Parse(a)
	if err != nil {
		return false
	}
	host := u.Hostname()
	if host == "" {
		host, _, err = net.SplitHostPort(strings.TrimPrefix(addr, "http://"))
		if err != nil {
			host = strings.TrimSpace(addr)
		}
	}
	host = strings.Trim(host, "[]")
	if host == "127.0.0.1" || strings.EqualFold(host, "localhost") || host == "::1" {
		return true
	}
	ip := net.ParseIP(host)
	return ip != nil && ip.IsLoopback()
}

func discoveryHealthURL(addr string) string {
	a := strings.TrimSpace(addr)
	if !strings.Contains(a, "://") {
		a = "http://" + a
	}
	return strings.TrimRight(a, "/") + "/v1/health"
}

// ReadDiscovery loads ~/.harnix/daemon.json if present and verifies the process is alive + healthy.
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
	if !discoveryAddrLoopback(d.Addr) {
		return nil, fmt.Errorf("daemon discovery addr is not loopback")
	}
	if d.PID > 0 && !pidAlive(d.PID) {
		return nil, fmt.Errorf("daemon pid %d not running", d.PID)
	}
	client := &http.Client{Timeout: 2 * time.Second}
	req, err := http.NewRequest(http.MethodGet, discoveryHealthURL(d.Addr), nil)
	if err != nil {
		return nil, err
	}
	req.Header.Set("Authorization", "Bearer "+d.Token)
	req.Host = "127.0.0.1"
	resp, err := client.Do(req)
	if err != nil {
		return nil, fmt.Errorf("daemon health check failed: %w", err)
	}
	defer func() { _ = resp.Body.Close() }()
	if resp.StatusCode != http.StatusOK {
		return nil, fmt.Errorf("daemon health status %d", resp.StatusCode)
	}
	return &d, nil
}
