package connect

import (
	"bufio"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"os/exec"
	"strings"
	"time"
)

// CLIAgent wraps an external agent CLI (Claude Code, Codex, OpenCode, Pi)
// over stdio/JSONL under the same budget/policy/metrics contract.
type CLIAgent struct {
	Name    string
	Command []string
	Env     []string
}

// CLIAgentEvent is a normalized event from a CLI agent JSONL stream.
type CLIAgentEvent struct {
	Type    string          `json:"type"`
	Text    string          `json:"text,omitempty"`
	Tool    string          `json:"tool,omitempty"`
	Usage   map[string]any  `json:"usage,omitempty"`
	Error   string          `json:"error,omitempty"`
	Raw     json.RawMessage `json:"-"`
}

// CLIAgentResult is the aggregated outcome of a CLI-agent invocation.
type CLIAgentResult struct {
	Output   string
	Events   []CLIAgentEvent
	ExitCode int
	Latency  time.Duration
	Error    string
}

// NewCLIAgent constructs a CLI-agent driver.
func NewCLIAgent(name string, command []string) *CLIAgent {
	return &CLIAgent{Name: name, Command: command}
}

// Run executes the CLI agent with a prompt on stdin and parses JSONL stdout.
// Non-JSON lines are treated as plain text deltas.
func (a *CLIAgent) Run(ctx context.Context, prompt string, extraArgs ...string) (*CLIAgentResult, error) {
	if len(a.Command) == 0 {
		return nil, fmt.Errorf("cli-agent %s: empty command", a.Name)
	}
	args := append(append([]string{}, a.Command[1:]...), extraArgs...)
	cmd := exec.CommandContext(ctx, a.Command[0], args...)
	cmd.Env = append(cmd.Environ(), a.Env...)
	stdin, err := cmd.StdinPipe()
	if err != nil {
		return nil, err
	}
	stdout, err := cmd.StdoutPipe()
	if err != nil {
		return nil, err
	}
	stderr, err := cmd.StderrPipe()
	if err != nil {
		return nil, err
	}
	start := time.Now()
	if err := cmd.Start(); err != nil {
		return nil, err
	}
	_, _ = io.WriteString(stdin, prompt)
	_ = stdin.Close()

	res := &CLIAgentResult{}
	var out strings.Builder
	scanner := bufio.NewScanner(stdout)
	scanner.Buffer(make([]byte, 0, 64*1024), 1024*1024)
	for scanner.Scan() {
		line := scanner.Text()
		ev := parseCLILine(line)
		res.Events = append(res.Events, ev)
		if ev.Text != "" {
			out.WriteString(ev.Text)
		} else if ev.Type == "text" || ev.Type == "" {
			out.WriteString(line)
			out.WriteByte('\n')
		}
		if ev.Error != "" && res.Error == "" {
			res.Error = ev.Error
		}
	}
	errBuf, _ := io.ReadAll(io.LimitReader(stderr, 64*1024))
	waitErr := cmd.Wait()
	res.Latency = time.Since(start)
	res.Output = out.String()
	if res.Output == "" && len(errBuf) > 0 {
		res.Output = string(errBuf)
	}
	if waitErr != nil {
		if ee, ok := waitErr.(*exec.ExitError); ok {
			res.ExitCode = ee.ExitCode()
		} else {
			res.ExitCode = 1
		}
		if res.Error == "" {
			res.Error = waitErr.Error()
		}
	}
	return res, nil
}

func parseCLILine(line string) CLIAgentEvent {
	line = strings.TrimSpace(line)
	ev := CLIAgentEvent{Raw: json.RawMessage(line)}
	if line == "" || line[0] != '{' {
		ev.Type = "text"
		ev.Text = line
		return ev
	}
	var m map[string]any
	if err := json.Unmarshal([]byte(line), &m); err != nil {
		ev.Type = "text"
		ev.Text = line
		return ev
	}
	if t, ok := m["type"].(string); ok {
		ev.Type = t
	}
	if t, ok := m["text"].(string); ok {
		ev.Text = t
	} else if c, ok := m["content"].(string); ok {
		ev.Text = c
	}
	if t, ok := m["tool"].(string); ok {
		ev.Tool = t
	} else if t, ok := m["name"].(string); ok && ev.Type == "tool" {
		ev.Tool = t
	}
	if u, ok := m["usage"].(map[string]any); ok {
		ev.Usage = u
	}
	if e, ok := m["error"].(string); ok {
		ev.Error = e
	}
	if ev.Type == "" {
		ev.Type = "event"
	}
	return ev
}
