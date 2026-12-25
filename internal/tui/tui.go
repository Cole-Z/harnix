// Package tui provides a minimal Charmbracelet bubbletea UI for interactive runs.
package tui

import (
	"fmt"
	"strings"

	tea "github.com/charmbracelet/bubbletea"
	"github.com/charmbracelet/lipgloss"

	"github.com/Cole-Z/harnix/internal/harness"
)

var (
	titleStyle = lipgloss.NewStyle().Bold(true).Foreground(lipgloss.Color("255")).Background(lipgloss.Color("63")).Padding(0, 1)
	dimStyle   = lipgloss.NewStyle().Foreground(lipgloss.Color("245"))
	okStyle    = lipgloss.NewStyle().Foreground(lipgloss.Color("78"))
	errStyle   = lipgloss.NewStyle().Foreground(lipgloss.Color("203"))
	toolStyle  = lipgloss.NewStyle().Foreground(lipgloss.Color("117"))
)

// Model is the interactive run view.
type Model struct {
	runID    string
	provider string
	model    string
	status   string
	lines    []string
	done     bool
	exitCode int
	width    int
	events   chan harness.Event
}

// New creates a TUI model. Feed events via Listener().
func New(provider, model string) *Model {
	return &Model{
		provider: provider,
		model:    model,
		status:   "starting",
		events:   make(chan harness.Event, 128),
		width:    80,
	}
}

// Listener returns a harness listener that pumps events into the TUI.
func (m *Model) Listener() harness.Listener {
	return func(ev harness.Event) {
		select {
		case m.events <- ev:
		default:
		}
	}
}

type eventMsg harness.Event

// Init starts event polling.
func (m *Model) Init() tea.Cmd {
	return m.waitEvent()
}

func (m *Model) waitEvent() tea.Cmd {
	return func() tea.Msg {
		ev, ok := <-m.events
		if !ok {
			return tea.Quit()
		}
		return eventMsg(ev)
	}
}

// Update handles tea messages.
func (m *Model) Update(msg tea.Msg) (tea.Model, tea.Cmd) {
	switch msg := msg.(type) {
	case tea.WindowSizeMsg:
		m.width = msg.Width
	case tea.KeyMsg:
		switch msg.String() {
		case "ctrl+c", "q":
			if m.done {
				return m, tea.Quit
			}
			return m, tea.Quit
		}
	case eventMsg:
		m.apply(harness.Event(msg))
		if m.done {
			return m, tea.Quit
		}
		return m, m.waitEvent()
	}
	return m, nil
}

func (m *Model) apply(ev harness.Event) {
	if m.runID == "" {
		m.runID = ev.RunID
	}
	switch ev.Type {
	case harness.EventRunStart:
		m.status = "running"
		m.add(dimStyle.Render(fmt.Sprintf("provider=%s model=%s", m.provider, m.model)))
	case harness.EventModelDelta:
		if t, ok := ev.Payload["text"].(string); ok {
			m.appendText(t)
		}
	case harness.EventModelDone:
		m.add("")
	case harness.EventToolStart:
		name, _ := ev.Payload["name"].(string)
		m.add(toolStyle.Render(fmt.Sprintf("→ tool %s", name)))
	case harness.EventToolEnd:
		name, _ := ev.Payload["name"].(string)
		if errStr, _ := ev.Payload["error"].(string); errStr != "" {
			m.add(errStyle.Render(fmt.Sprintf("✗ %s: %s", name, errStr)))
		} else {
			spilled, _ := ev.Payload["spilled"].(bool)
			suffix := ""
			if spilled {
				suffix = " (spilled)"
			}
			m.add(okStyle.Render(fmt.Sprintf("✓ %s%s", name, suffix)))
		}
	case harness.EventBudgetTrip, harness.EventLoopDetected:
		m.add(errStyle.Render(fmt.Sprintf("! %s", ev.Type)))
	case harness.EventRunEnd:
		m.done = true
		if v, ok := ev.Payload["exit_code"].(float64); ok {
			m.exitCode = int(v)
		}
		status, _ := ev.Payload["status"].(string)
		m.status = status
		m.add(dimStyle.Render(fmt.Sprintf("— %s (exit %d) —", status, m.exitCode)))
	case harness.EventError:
		if e, ok := ev.Payload["error"].(string); ok {
			m.add(errStyle.Render(e))
		}
	}
}

func (m *Model) add(line string) {
	m.lines = append(m.lines, line)
	if len(m.lines) > 200 {
		m.lines = m.lines[len(m.lines)-200:]
	}
}

func (m *Model) appendText(t string) {
	if len(m.lines) == 0 || strings.HasPrefix(m.lines[len(m.lines)-1], "→") || strings.HasPrefix(m.lines[len(m.lines)-1], "✓") || strings.HasPrefix(m.lines[len(m.lines)-1], "✗") || strings.HasPrefix(m.lines[len(m.lines)-1], "—") || strings.HasPrefix(m.lines[len(m.lines)-1], "!") {
		m.lines = append(m.lines, t)
		return
	}
	m.lines[len(m.lines)-1] += t
}

// View renders the UI.
func (m *Model) View() string {
	var b strings.Builder
	b.WriteString(titleStyle.Render(" harnix "))
	b.WriteString(" ")
	b.WriteString(dimStyle.Render(fmt.Sprintf("%s · %s", short(m.runID), m.status)))
	b.WriteString("\n\n")
	for _, line := range m.lines {
		b.WriteString(line)
		b.WriteByte('\n')
	}
	if !m.done {
		b.WriteString(dimStyle.Render("\nstreaming… (ctrl+c to abort)"))
	}
	return b.String()
}

// ExitCode returns the run exit code after completion.
func (m *Model) ExitCode() int { return m.exitCode }

// RunProgram runs the TUI until the harness finishes (caller feeds events).
func RunProgram(m *Model) (tea.Model, error) {
	p := tea.NewProgram(m)
	return p.Run()
}

// CloseEvents closes the event channel (call after harness finishes if needed).
func (m *Model) CloseEvents() { close(m.events) }

func short(id string) string {
	if len(id) > 8 {
		return id[:8]
	}
	if id == "" {
		return "--------"
	}
	return id
}
