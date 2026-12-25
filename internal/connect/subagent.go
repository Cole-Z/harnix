package connect

import (
	"bufio"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"os"
	"os/exec"
	"time"
)

// HandoffPacket is the structured JSON handoff to a local subagent.
type HandoffPacket struct {
	TraceID string         `json:"trace_id"`
	Parent  string         `json:"parent_run_id,omitempty"`
	Task    string         `json:"task"`
	Context map[string]any `json:"context,omitempty"`
	Budget  map[string]any `json:"budget,omitempty"`
}

// SubagentResult is returned by a local subagent.
type SubagentResult struct {
	OK       bool           `json:"ok"`
	Output   string         `json:"output"`
	TraceID  string         `json:"trace_id"`
	Metrics  map[string]any `json:"metrics,omitempty"`
	Error    string         `json:"error,omitempty"`
	Latency  time.Duration  `json:"-"`
	ExitCode int            `json:"exit_code"`
}

// Subagent delegates work to a child process over stdio with a JSON handoff.
type Subagent struct {
	Name    string
	Command []string
	Env     []string
}

// NewSubagent constructs a local subagent driver.
func NewSubagent(name string, command []string) *Subagent {
	return &Subagent{Name: name, Command: command}
}

// Delegate sends a handoff packet on stdin and expects a JSON result on stdout.
func (s *Subagent) Delegate(ctx context.Context, packet HandoffPacket) (*SubagentResult, error) {
	if len(s.Command) == 0 {
		return nil, fmt.Errorf("subagent %s: empty command", s.Name)
	}
	if packet.TraceID == "" {
		return nil, fmt.Errorf("subagent %s: trace_id required", s.Name)
	}
	cmd := exec.CommandContext(ctx, s.Command[0], s.Command[1:]...)
	cmd.Env = append(cmd.Environ(), s.Env...)
	stdin, err := cmd.StdinPipe()
	if err != nil {
		return nil, err
	}
	stdout, err := cmd.StdoutPipe()
	if err != nil {
		return nil, err
	}
	cmd.Stderr = os.Stderr
	start := time.Now()
	if err := cmd.Start(); err != nil {
		return nil, err
	}
	enc := json.NewEncoder(stdin)
	if err := enc.Encode(packet); err != nil {
		_ = stdin.Close()
		return nil, err
	}
	_ = stdin.Close()

	reader := bufio.NewReader(stdout)
	line, err := reader.ReadBytes('\n')
	if err != nil && err != io.EOF {
		_ = cmd.Wait()
		return nil, err
	}
	// Allow multi-line JSON by reading remainder if needed.
	rest, _ := io.ReadAll(stdout)
	payload := append(line, rest...)
	waitErr := cmd.Wait()
	res := &SubagentResult{TraceID: packet.TraceID, Latency: time.Since(start)}
	if len(payload) > 0 {
		if err := json.Unmarshal(payload, res); err != nil {
			res.Output = string(payload)
			res.OK = waitErr == nil
		}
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
		res.OK = false
	} else if !res.OK && res.Error == "" && res.Output != "" {
		res.OK = true
	}
	return res, nil
}
