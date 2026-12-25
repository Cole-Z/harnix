package tools

import (
	"bytes"
	"context"
	"fmt"
	"os/exec"
	"runtime"
	"strings"
	"time"
)

// Bashisms that break under PowerShell and should be rejected on Windows.
var powershellBashisms = []string{
	"&&",
	"||",
	"$(",
	"`",
	"<<-",
	"<<",
	"2>&1 |",
	" export ",
	" source ",
	" . /",
}

// GuardPowerShell returns an error if command contains bash-isms unsafe on Windows PowerShell.
func GuardPowerShell(command string) error {
	if runtime.GOOS != "windows" {
		return nil
	}
	lower := " " + strings.ToLower(command) + " "
	for _, b := range powershellBashisms {
		if strings.Contains(command, b) || strings.Contains(lower, strings.ToLower(b)) {
			return fmt.Errorf("powershell guard: bash-ism %q is not valid in PowerShell; rewrite for Windows (use ';' instead of '&&', here-strings instead of heredocs)", strings.TrimSpace(b))
		}
	}
	// Detect classic bash heredoc form: <<EOF / <<'EOF'
	if strings.Contains(command, "<<") {
		return fmt.Errorf("powershell guard: heredoc (<<) is not valid in PowerShell; use @' ... '@ here-strings")
	}
	return nil
}

// Shell executes a command with OS-appropriate shell.
func (r *Registry) Shell(ctx context.Context, command string) (Result, error) {
	command = strings.TrimSpace(command)
	if command == "" {
		return Result{Error: "empty command"}, fmt.Errorf("empty command")
	}
	if err := GuardPowerShell(command); err != nil {
		return Result{Error: err.Error()}, err
	}

	var cmd *exec.Cmd
	if runtime.GOOS == "windows" {
		// Prefer PowerShell; fall back to cmd.exe.
		if _, err := exec.LookPath("powershell"); err == nil {
			cmd = exec.CommandContext(ctx, "powershell", "-NoProfile", "-NonInteractive", "-Command", command)
		} else {
			cmd = exec.CommandContext(ctx, "cmd", "/C", command)
		}
	} else {
		shell := "bash"
		if _, err := exec.LookPath("bash"); err != nil {
			shell = "sh"
		}
		cmd = exec.CommandContext(ctx, shell, "-lc", command)
	}
	cmd.Dir = r.WorkDir
	var stdout, stderr bytes.Buffer
	cmd.Stdout = &stdout
	cmd.Stderr = &stderr

	err := cmd.Run()
	merged := MergeStreams(stdout.Bytes(), stderr.Bytes())
	res := ApplyBackpressure(r.BlobDir, merged, r.SpillMax)
	if err != nil {
		res.Error = err.Error()
		return res, err
	}
	return res, nil
}

// ShellTimeout wraps Shell with a wall-clock timeout.
func (r *Registry) ShellTimeout(parent context.Context, command string, d time.Duration) (Result, error) {
	ctx, cancel := context.WithTimeout(parent, d)
	defer cancel()
	return r.Shell(ctx, command)
}
