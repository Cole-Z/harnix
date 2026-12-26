// Package subcli detects and safely invokes first-party subscription CLIs
// (Claude Code, Codex, Gemini CLI) without ever reading OAuth tokens,
// cookies, or credential files from ~/.claude, ~/.codex, ~/.gemini, etc.
package subcli

import (
	"context"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"time"
)

// IDs used as provider names in the daemon / desktop composer.
const (
	IDClaude   = "claude"
	IDCodex    = "codex"
	IDGemini   = "gemini"
	IDOpenCode = "opencode"
)

// Status describes a safe, non-destructive probe of a subscription CLI.
type Status struct {
	ID          string `json:"id"`
	Name        string `json:"name"`
	Binary      string `json:"binary"`
	InstallCmd  string `json:"install_cmd"`
	LoginCmd    string `json:"login_cmd"`
	Installed   bool   `json:"installed"`
	Path        string `json:"path,omitempty"`
	Version     string `json:"version,omitempty"`
	AuthOK      *bool  `json:"auth_ok,omitempty"` // nil = unknown (never scraped)
	Detail      string `json:"detail,omitempty"`
	Recommended bool   `json:"recommended"`
}

// Spec is a known first-party subscription CLI.
type Spec struct {
	ID         string
	Name       string
	Binary     string
	InstallCmd string
	LoginArgs  []string // args after binary for interactive vendor login
}

// Specs returns the built-in subscription CLI catalog.
func Specs() []Spec {
	return []Spec{
		{
			ID: IDClaude, Name: "Claude Code", Binary: "claude",
			InstallCmd: "npm i -g @anthropic-ai/claude-code",
			LoginArgs:  nil, // interactive `claude` handles subscription sign-in
		},
		{
			ID: IDCodex, Name: "Codex / ChatGPT", Binary: "codex",
			InstallCmd: "npm i -g @openai/codex",
			LoginArgs:  []string{"login"},
		},
		{
			ID: IDGemini, Name: "Gemini CLI", Binary: "gemini",
			InstallCmd: "npm i -g @google/gemini-cli",
			LoginArgs:  nil, // interactive `gemini` handles Google OAuth
		},
		{
			ID: IDOpenCode, Name: "OpenCode", Binary: "opencode",
			InstallCmd: "npm i -g opencode-ai",
			LoginArgs:  []string{"auth", "login"},
		},
	}
}

// LookupSpec finds a subscription CLI by id or binary name.
func LookupSpec(id string) (Spec, bool) {
	n := strings.ToLower(strings.TrimSpace(id))
	aliases := map[string]string{
		"claude": "claude", "claude-code": "claude", "anthropic-cli": "claude",
		"codex": "codex", "openai-codex": "codex", "chatgpt": "codex",
		"gemini": "gemini", "gemini-cli": "gemini", "google-cli": "gemini",
		"opencode": "opencode", "open-code": "opencode",
	}
	if mapped, ok := aliases[n]; ok {
		n = mapped
	}
	for _, s := range Specs() {
		if s.ID == n || s.Binary == n {
			return s, true
		}
	}
	return Spec{}, false
}

// IsSubscription reports whether name is a subscription CLI provider id.
func IsSubscription(name string) bool {
	_, ok := LookupSpec(name)
	return ok
}

// ExtraPathDirs are common install locations GUI apps miss on macOS/Linux.
func ExtraPathDirs() []string {
	home, _ := os.UserHomeDir()
	dirs := []string{
		"/opt/homebrew/bin",
		"/usr/local/bin",
		"/usr/bin",
	}
	if home != "" {
		dirs = append(dirs,
			filepath.Join(home, ".local", "bin"),
			filepath.Join(home, ".npm-global", "bin"),
			filepath.Join(home, "Library", "pnpm"),
			filepath.Join(home, ".nvm", "current", "bin"),
			filepath.Join(home, ".volta", "bin"),
			filepath.Join(home, ".asdf", "shims"),
			filepath.Join(home, "AppData", "Roaming", "npm"), // Windows npm
		)
	}
	if runtime.GOOS == "windows" {
		dirs = append(dirs,
			`C:\Program Files\nodejs`,
			`C:\ProgramData\chocolatey\bin`,
		)
	}
	return dirs
}

// LookPath resolves binary using PATH plus ExtraPathDirs. Never reads credential dirs.
func LookPath(binary string) (string, error) {
	if binary == "" || strings.ContainsAny(binary, `/\`) || binary == "." || binary == ".." {
		return "", fmt.Errorf("invalid binary name")
	}
	if p, err := exec.LookPath(binary); err == nil {
		return p, nil
	}
	for _, dir := range ExtraPathDirs() {
		cand := filepath.Join(dir, binary)
		if runtime.GOOS == "windows" {
			for _, ext := range []string{"", ".exe", ".cmd", ".bat"} {
				c := cand + ext
				if st, err := os.Stat(c); err == nil && !st.IsDir() {
					return c, nil
				}
			}
			continue
		}
		if st, err := os.Stat(cand); err == nil && !st.IsDir() {
			return cand, nil
		}
	}
	return "", fmt.Errorf("%s not found on PATH", binary)
}

// Probe returns installed/version/auth status without reading credential stores.
func Probe(ctx context.Context, id string) Status {
	spec, ok := LookupSpec(id)
	if !ok {
		return Status{ID: id, Detail: "unknown subscription CLI"}
	}
	st := Status{
		ID:          spec.ID,
		Name:        spec.Name,
		Binary:      spec.Binary,
		InstallCmd:  spec.InstallCmd,
		LoginCmd:    loginCommandLine(spec),
		Recommended: spec.ID == IDClaude || spec.ID == IDCodex || spec.ID == IDGemini,
	}
	path, err := LookPath(spec.Binary)
	if err != nil {
		st.Detail = "Not installed — copy the install command below"
		return st
	}
	st.Installed = true
	st.Path = path
	st.Version = probeVersion(ctx, path)
	switch spec.ID {
	case IDCodex:
		okAuth := probeCodexAuth(ctx, path)
		st.AuthOK = &okAuth
		if okAuth {
			st.Detail = "Installed — subscription signed in"
		} else {
			st.Detail = "Installed — Sign in via CLI"
		}
	default:
		st.Detail = "Installed — Sign in via CLI"
	}
	return st
}

// ProbeAll probes every known subscription CLI.
func ProbeAll(ctx context.Context) []Status {
	specs := Specs()
	out := make([]Status, 0, len(specs))
	for _, s := range specs {
		out = append(out, Probe(ctx, s.ID))
	}
	return out
}

func loginCommandLine(spec Spec) string {
	parts := append([]string{spec.Binary}, spec.LoginArgs...)
	return strings.Join(parts, " ")
}

// LoginArgv returns argv for the vendor's own interactive login (no Harnix capture).
func LoginArgv(id string) (argv []string, err error) {
	spec, ok := LookupSpec(id)
	if !ok {
		return nil, fmt.Errorf("unknown subscription CLI %q", id)
	}
	path, err := LookPath(spec.Binary)
	if err != nil {
		return nil, err
	}
	return append([]string{path}, spec.LoginArgs...), nil
}

func probeVersion(ctx context.Context, path string) string {
	cctx, cancel := context.WithTimeout(ctx, 3*time.Second)
	defer cancel()
	cmd := exec.CommandContext(cctx, path, "--version")
	cmd.Env = sanitizedEnv()
	out, err := cmd.CombinedOutput()
	if err != nil {
		return ""
	}
	line := strings.TrimSpace(string(out))
	if i := strings.IndexByte(line, '\n'); i >= 0 {
		line = line[:i]
	}
	if len(line) > 80 {
		line = line[:80]
	}
	return line
}

// probeCodexAuth only inspects exit status of `codex login status` — never stdout secrets.
func probeCodexAuth(ctx context.Context, path string) bool {
	cctx, cancel := context.WithTimeout(ctx, 4*time.Second)
	defer cancel()
	cmd := exec.CommandContext(cctx, path, "login", "status")
	cmd.Env = sanitizedEnv()
	cmd.Stdout = nil
	cmd.Stderr = nil
	err := cmd.Run()
	return err == nil
}

// TrustLevel mirrors daemon workspace trust for CLI sandbox selection.
type TrustLevel string

const (
	TrustUntrusted TrustLevel = "untrusted"
	TrustReadOnly  TrustLevel = "read_only"
	TrustTrusted   TrustLevel = "trusted"
)

// RunOpts configures a non-interactive subscription CLI turn.
type RunOpts struct {
	ID           string
	WorkDir      string
	Prompt       string
	Trust        TrustLevel
	Continue     bool   // continue prior CLI session when supported
	SessionHint  string // optional vendor session id (never a credential)
	ExtraContext string // prior conversation summary for CLIs without resume
}

// BuildRunArgv constructs argv for a non-interactive run. Prompt is never
// interpolated through a shell — callers must pass argv to exec.CommandContext.
func BuildRunArgv(opts RunOpts) (argv []string, err error) {
	spec, ok := LookupSpec(opts.ID)
	if !ok {
		return nil, fmt.Errorf("unknown subscription CLI %q", opts.ID)
	}
	if strings.TrimSpace(opts.Prompt) == "" {
		return nil, fmt.Errorf("prompt required")
	}
	if opts.Trust == TrustUntrusted || opts.Trust == "" {
		return nil, fmt.Errorf("workspace is untrusted — trust this folder before running agents")
	}
	path, err := LookPath(spec.Binary)
	if err != nil {
		return nil, err
	}
	prompt := opts.Prompt
	if opts.ExtraContext != "" {
		prompt = "Prior conversation context:\n" + opts.ExtraContext + "\n\nUser:\n" + opts.Prompt
	}
	switch spec.ID {
	case IDClaude:
		argv = []string{path, "-p", prompt, "--output-format", "text"}
		if opts.Continue {
			argv = append(argv, "--continue")
		}
		if opts.Trust == TrustReadOnly {
			argv = append(argv, "--permission-mode", "plan")
		}
	case IDCodex:
		argv = []string{path, "exec", "--skip-git-repo-check"}
		if opts.WorkDir != "" {
			argv = append(argv, "--cd", opts.WorkDir)
		}
		switch opts.Trust {
		case TrustReadOnly:
			argv = append(argv, "--sandbox", "read-only")
		case TrustTrusted:
			argv = append(argv, "--sandbox", "workspace-write")
		}
		if opts.Continue {
			argv = append(argv, "resume", "--last")
		}
		argv = append(argv, prompt)
	case IDGemini:
		argv = []string{path, "-p", prompt}
		if opts.Continue {
			argv = append(argv, "-r", "latest")
		}
		// Read-only (and trusted): do not pass --yolo / auto-edit. The CLI's
		// default approval prompts keep mutating actions interactive.
	case IDOpenCode:
		argv = []string{path, "run", prompt}
		if opts.WorkDir != "" {
			argv = []string{path, "run", "--dir", opts.WorkDir, prompt}
		}
	default:
		return nil, fmt.Errorf("unsupported CLI %q", spec.ID)
	}
	return argv, nil
}

// sanitizedEnv returns the process environment without injecting secrets.
// Intentionally does not load or strip vendor credential files — those stay
// with the official CLI; Harnix never opens them.
func sanitizedEnv() []string {
	return os.Environ()
}
