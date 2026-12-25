package tools

import (
	"context"
	"fmt"
	"os/exec"
	"runtime"
	"strings"
	"time"
)

// Bashisms that break under PowerShell (narrow set — no false positives on ` or $()).
var powershellBashisms = []string{
	"&&",
	"||",
	"<<-",
	" export ",
	" source ",
}

// GuardPowerShell returns an error if command contains bash-isms unsafe on Windows PowerShell.
// Valid PowerShell backticks and $(...) are allowed.
func GuardPowerShell(command string) error {
	lower := " " + strings.ToLower(command) + " "
	for _, b := range powershellBashisms {
		if strings.Contains(command, b) || strings.Contains(lower, strings.ToLower(b)) {
			return fmt.Errorf("powershell guard: bash-ism %q is not valid in PowerShell; rewrite for Windows (use ';' instead of '&&')", strings.TrimSpace(b))
		}
	}
	// Classic bash heredoc: <<EOF / <<'EOF' / <<EOF (but not PowerShell here-string @" @" )
	if hasBashHeredoc(command) {
		return fmt.Errorf("powershell guard: heredoc (<<) is not valid in PowerShell; use @' ... '@ here-strings")
	}
	return nil
}

func hasBashHeredoc(command string) bool {
	// Match <<WORD or <<-WORD or <<'WORD' but not <<" (PS here-string start is @" / @')
	i := 0
	for i < len(command) {
		j := strings.Index(command[i:], "<<")
		if j < 0 {
			return false
		}
		j += i
		rest := command[j+2:]
		rest = strings.TrimLeft(rest, "-")
		if strings.HasPrefix(rest, "@") {
			// PowerShell here-string @" / @'
			i = j + 2
			continue
		}
		if len(rest) == 0 {
			i = j + 2
			continue
		}
		c := rest[0]
		if c == '\'' || c == '"' || (c >= 'A' && c <= 'Z') || (c >= 'a' && c <= 'z') || c == '_' {
			return true
		}
		i = j + 2
	}
	return false
}

// Shell executes a command with OS-appropriate shell and process-tree cleanup.
func (r *Registry) Shell(ctx context.Context, command string) (Result, error) {
	command = strings.TrimSpace(command)
	if command == "" {
		return Result{Error: "empty command"}, fmt.Errorf("empty command")
	}
	if runtime.GOOS == "windows" {
		if err := GuardPowerShell(command); err != nil {
			return Result{Error: err.Error()}, err
		}
	}

	cmd, err := buildShellCmd(ctx, command, r.WorkDir)
	if err != nil {
		return Result{Error: err.Error()}, err
	}
	stdout := NewBoundedWriter(16 << 20)
	stderr := NewBoundedWriter(16 << 20)
	cmd.Stdout = stdout
	cmd.Stderr = stderr
	setProcessGroup(cmd)

	if err := cmd.Start(); err != nil {
		return Result{Error: err.Error()}, err
	}

	done := make(chan error, 1)
	go func() { done <- cmd.Wait() }()

	var waitErr error
	select {
	case <-ctx.Done():
		killProcessTree(cmd)
		select {
		case waitErr = <-done:
		case <-time.After(2 * time.Second):
			waitErr = ctx.Err()
		}
		if waitErr == nil {
			waitErr = ctx.Err()
		}
	case waitErr = <-done:
	}

	merged := MergeStreams(stdout.Bytes(), stderr.Bytes())
	if stdout.Truncated() || stderr.Truncated() {
		merged = append(merged, []byte(fmt.Sprintf("\n[harnix:capture truncated at 16MiB; total_stdout=%d total_stderr=%d]\n", stdout.Total(), stderr.Total()))...)
	}
	res := ApplyBackpressure(r.BlobDir, merged, r.SpillMax)
	if waitErr != nil {
		res.Error = waitErr.Error()
		return res, waitErr
	}
	return res, nil
}

// ShellTimeout wraps Shell with a wall-clock timeout.
func (r *Registry) ShellTimeout(parent context.Context, command string, d time.Duration) (Result, error) {
	ctx, cancel := context.WithTimeout(parent, d)
	defer cancel()
	return r.Shell(ctx, command)
}

func buildShellCmd(ctx context.Context, command, dir string) (*exec.Cmd, error) {
	var cmd *exec.Cmd
	if runtime.GOOS == "windows" {
		shell, args := windowsShell(command)
		cmd = exec.CommandContext(ctx, shell, args...)
	} else {
		shell := "bash"
		if _, err := exec.LookPath("bash"); err != nil {
			shell = "sh"
		}
		// Use -c (not -lc) to avoid login-shell side effects.
		cmd = exec.CommandContext(ctx, shell, "-c", command)
	}
	cmd.Dir = dir
	cmd.WaitDelay = 2 * time.Second
	return cmd, nil
}

func windowsShell(command string) (string, []string) {
	if _, err := exec.LookPath("pwsh"); err == nil {
		return "pwsh", []string{"-NoProfile", "-NonInteractive", "-Command", command}
	}
	if _, err := exec.LookPath("powershell"); err == nil {
		return "powershell", []string{"-NoProfile", "-NonInteractive", "-Command", command}
	}
	return "cmd", []string{"/C", command}
}
