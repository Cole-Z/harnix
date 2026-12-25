package tui

import (
	"fmt"
	"strings"
	"time"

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

type Model struct {
	runID         string
	provider      string
	modelName     string
	status        string
	lines         []string
	streaming     bool
	done          bool
	exitCode      int
	width         int
	height        int
	offset        int
	events        chan harness.Event
	step          int
	tokens        int
	cost          float64
	started       time.Time
	OnQuit        func()
	VoiceEnabled  bool
	PushToTalk    bool // visual indicator while user holds/toggles voice
	OnVoiceToggle func()
}

func New(provider, model string) *Model {
	return &Model{
		provider: provider, modelName: model, status: "starting",
		events: make(chan harness.Event, 256), width: 80, height: 24, started: time.Now(),
	}
}

func (m *Model) Listener() harness.Listener {
	return func(ev harness.Event) {
		select {
		case m.events <- ev:
		case <-time.After(2 * time.Second):
			// non-dropping: block briefly then best-effort
			select {
			case m.events <- ev:
			default:
			}
		}
	}
}

type eventMsg harness.Event
type tickMsg time.Time

func (m *Model) Init() tea.Cmd {
	return tea.Batch(m.waitEvent(), tea.Tick(time.Second, func(t time.Time) tea.Msg { return tickMsg(t) }))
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

func (m *Model) Update(msg tea.Msg) (tea.Model, tea.Cmd) {
	switch msg := msg.(type) {
	case tea.WindowSizeMsg:
		m.width = msg.Width
		m.height = msg.Height
	case tea.KeyMsg:
		switch msg.String() {
		case "ctrl+c", "q":
			if m.OnQuit != nil {
				m.OnQuit()
			}
			return m, tea.Quit
		case "ctrl+v", "v":
			// Push-to-talk toggle when idle (between streams).
			if m.VoiceEnabled && !m.streaming && !m.done {
				m.PushToTalk = !m.PushToTalk
				if m.PushToTalk {
					m.add(okStyle.Render("🎙 push-to-talk — dictate then re-run with: harnix run --voice"))
				} else {
					m.add(dimStyle.Render("⏹ push-to-talk off"))
				}
				if m.OnVoiceToggle != nil {
					m.OnVoiceToggle()
				}
			}
		case "up", "k":
			if m.offset > 0 {
				m.offset--
			}
		case "down", "j":
			m.offset++
		}
	case tickMsg:
		if m.done {
			return m, nil
		}
		return m, tea.Tick(time.Second, func(t time.Time) tea.Msg { return tickMsg(t) })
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
	case harness.EventRunStart, harness.EventRunResume:
		m.status = "running"
		m.add(dimStyle.Render(fmt.Sprintf("provider=%s model=%s", m.provider, m.modelName)))
	case harness.EventStepStart:
		m.step = ev.Step
		m.streaming = false
	case harness.EventModelDelta:
		if t, ok := ev.Payload["text"].(string); ok {
			m.appendText(t)
		}
	case harness.EventModelDone:
		m.streaming = false
		m.add("")
		if u, ok := ev.Payload["usage"].(map[string]any); ok {
			m.tokens += asInt(u["input_tokens"]) + asInt(u["output_tokens"])
		}
		if c, ok := ev.Payload["cost_usd"].(float64); ok {
			m.cost += c
		}
	case harness.EventToolStart:
		m.streaming = false
		name, _ := ev.Payload["name"].(string)
		m.add(toolStyle.Render(fmt.Sprintf("→ tool %s", name)))
	case harness.EventToolEnd:
		m.streaming = false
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
		m.streaming = false
		reason, _ := ev.Payload["reason"].(string)
		m.add(errStyle.Render(fmt.Sprintf("! %s %s — raise budgets in harnix.yaml or shorten the task", ev.Type, reason)))
	case harness.EventRunEnd:
		m.streaming = false
		m.done = true
		m.exitCode = asInt(ev.Payload["exit_code"])
		status, _ := ev.Payload["status"].(string)
		m.status = status
		if errStr, _ := ev.Payload["error"].(string); errStr != "" {
			m.add(errStyle.Render(errStr))
		}
		m.add(dimStyle.Render(fmt.Sprintf("— %s (exit %d) —", status, m.exitCode)))
	case harness.EventError:
		m.streaming = false
		if e, ok := ev.Payload["error"].(string); ok {
			m.add(errStyle.Render(e))
		}
	}
}

func asInt(v any) int {
	switch n := v.(type) {
	case float64:
		return int(n)
	case int:
		return n
	case int64:
		return int(n)
	default:
		return 0
	}
}

func (m *Model) add(line string) {
	m.streaming = false
	wrapped := wrap(line, max(20, m.width-2))
	m.lines = append(m.lines, wrapped...)
	if len(m.lines) > 400 {
		m.lines = m.lines[len(m.lines)-400:]
	}
}

func (m *Model) appendText(t string) {
	if !m.streaming || len(m.lines) == 0 {
		m.lines = append(m.lines, t)
		m.streaming = true
		return
	}
	m.lines[len(m.lines)-1] += t
	// re-wrap last soft line if needed
	if m.width > 10 && lipgloss.Width(m.lines[len(m.lines)-1]) > m.width-2 {
		last := m.lines[len(m.lines)-1]
		m.lines = m.lines[:len(m.lines)-1]
		m.lines = append(m.lines, wrap(last, m.width-2)...)
	}
}

func (m *Model) View() string {
	var b strings.Builder
	b.WriteString(titleStyle.Render(" harnix "))
	b.WriteString(" ")
	b.WriteString(dimStyle.Render(fmt.Sprintf("%s · %s", short(m.runID), m.status)))
	b.WriteString("\n\n")

	bodyH := m.height - 5
	if bodyH < 5 {
		bodyH = 12
	}
	start := 0
	if len(m.lines) > bodyH {
		start = len(m.lines) - bodyH - m.offset
		if start < 0 {
			start = 0
		}
	}
	end := start + bodyH
	if end > len(m.lines) {
		end = len(m.lines)
	}
	for _, line := range m.lines[start:end] {
		b.WriteString(line)
		b.WriteByte('\n')
	}

	elapsed := time.Since(m.started).Truncate(time.Second)
	footer := fmt.Sprintf("step %d · tokens %d · $%.6f · %s · ctrl+c abort", m.step, m.tokens, m.cost, elapsed)
	if m.VoiceEnabled {
		if m.PushToTalk {
			footer = "🎙 RECORDING · " + footer + " · v/ctrl+v toggle"
		} else {
			footer += " · v/ctrl+v voice"
		}
	}
	if !m.done {
		footer = "streaming… · " + footer
	}
	b.WriteString("\n")
	b.WriteString(dimStyle.Render(footer))
	return b.String()
}

func (m *Model) ExitCode() int { return m.exitCode }

func RunProgram(m *Model) (tea.Model, error) {
	p := tea.NewProgram(m, tea.WithAltScreen())
	return p.Run()
}

func (m *Model) CloseEvents() {
	select {
	case <-m.events:
	default:
	}
	close(m.events)
}

func short(id string) string {
	if len(id) > 8 {
		return id[:8]
	}
	if id == "" {
		return "--------"
	}
	return id
}

func wrap(s string, width int) []string {
	if width <= 0 || s == "" {
		return []string{s}
	}
	var out []string
	for _, para := range strings.Split(s, "\n") {
		for len(para) > width {
			out = append(out, para[:width])
			para = para[width:]
		}
		out = append(out, para)
	}
	return out
}

func max(a, b int) int {
	if a > b {
		return a
	}
	return b
}
