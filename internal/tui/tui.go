package tui

import (
	"fmt"
	"strings"
	"time"
	"unicode"
	"unicode/utf8"

	tea "github.com/charmbracelet/bubbletea"
	"github.com/charmbracelet/lipgloss"

	"github.com/Cole-Z/harnix/internal/harness"
)

var (
	titleStyle = lipgloss.NewStyle().Bold(true).
			Foreground(lipgloss.AdaptiveColor{Light: "#102018", Dark: "#F4FFF8"}).
			Background(lipgloss.AdaptiveColor{Light: "#C8F0DC", Dark: "#1F4D3A"}).
			Padding(0, 1)
	dimStyle  = lipgloss.NewStyle().Foreground(lipgloss.AdaptiveColor{Light: "#3A3A3A", Dark: "#C8C8C8"})
	okStyle   = lipgloss.NewStyle().Foreground(lipgloss.AdaptiveColor{Light: "#0B5A32", Dark: "#5EE0A0"})
	errStyle  = lipgloss.NewStyle().Foreground(lipgloss.AdaptiveColor{Light: "#8B1515", Dark: "#FF8A8A"})
	toolStyle = lipgloss.NewStyle().Foreground(lipgloss.AdaptiveColor{Light: "#0B3D75", Dark: "#8EC5FF"})
)

type Model struct {
	runID     string
	provider  string
	modelName string
	status    string
	lines     []string
	streaming bool
	done      bool
	exitCode  int
	width     int
	height    int
	offset    int
	events    chan harness.Event
	step      int
	tokens    int
	cost      float64
	started   time.Time
	OnQuit    func()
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
		m.clampOffset()
	case tea.KeyMsg:
		switch msg.String() {
		case "ctrl+c", "q":
			if m.OnQuit != nil {
				m.OnQuit()
			}
			return m, tea.Quit
		case "up", "k":
			// Older lines.
			m.offset++
			m.clampOffset()
		case "down", "j":
			// Newer lines.
			if m.offset > 0 {
				m.offset--
			}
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
	wrapped := wrap(line, max(8, m.width-2))
	m.lines = append(m.lines, wrapped...)
	if len(m.lines) > 400 {
		m.lines = m.lines[len(m.lines)-400:]
	}
	m.clampOffset()
}

func (m *Model) appendText(t string) {
	if !m.streaming || len(m.lines) == 0 {
		m.lines = append(m.lines, t)
		m.streaming = true
		return
	}
	m.lines[len(m.lines)-1] += t
	if m.width > 10 && lipgloss.Width(m.lines[len(m.lines)-1]) > m.width-2 {
		last := m.lines[len(m.lines)-1]
		m.lines = m.lines[:len(m.lines)-1]
		m.lines = append(m.lines, wrap(last, m.width-2)...)
	}
}

func (m *Model) bodyHeight() int {
	bodyH := m.height - 5
	if m.height < 10 {
		bodyH = m.height - 3
	}
	if bodyH < 1 {
		bodyH = 1
	}
	return bodyH
}

func (m *Model) clampOffset() {
	maxOff := len(m.lines) - m.bodyHeight()
	if maxOff < 0 {
		maxOff = 0
	}
	if m.offset > maxOff {
		m.offset = maxOff
	}
	if m.offset < 0 {
		m.offset = 0
	}
}

func (m *Model) View() string {
	var b strings.Builder
	b.WriteString(titleStyle.Render(" harnix "))
	b.WriteString(" ")
	b.WriteString(dimStyle.Render(fmt.Sprintf("%s · %s", short(m.runID), m.status)))
	b.WriteString("\n\n")

	bodyH := m.bodyHeight()
	m.clampOffset()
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
	parts := []string{
		fmt.Sprintf("step %d", m.step),
		fmt.Sprintf("tokens %d", m.tokens),
		fmt.Sprintf("$%.6f", m.cost),
		elapsed.String(),
		"ctrl+c abort",
	}
	if !m.done {
		parts = append([]string{"streaming…"}, parts...)
	}
	footer := fitFooter(parts, max(8, m.width))
	b.WriteString("\n")
	b.WriteString(dimStyle.Render(footer))
	return b.String()
}

func (m *Model) ExitCode() int { return m.exitCode }

// Transcript returns the visible run lines without terminal styling chrome.
func (m *Model) Transcript() string {
	return strings.Join(m.lines, "\n")
}

func RunProgram(m *Model) (tea.Model, error) {
	p := tea.NewProgram(m)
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

func fitFooter(parts []string, width int) string {
	for len(parts) > 1 {
		s := strings.Join(parts, " · ")
		if lipgloss.Width(s) <= width {
			return s
		}
		parts = parts[:len(parts)-1]
	}
	s := strings.Join(parts, " · ")
	if lipgloss.Width(s) <= width {
		return s
	}
	return clipVisible(s, width)
}

func wrap(s string, width int) []string {
	if width <= 0 || s == "" {
		return []string{s}
	}
	var out []string
	for _, para := range strings.Split(s, "\n") {
		out = append(out, wrapPara(para, width)...)
	}
	return out
}

func wrapPara(s string, width int) []string {
	if lipgloss.Width(s) <= width {
		return []string{s}
	}
	var lines []string
	var cur strings.Builder
	curW := 0
	flush := func() {
		lines = append(lines, strings.TrimRight(cur.String(), " "))
		cur.Reset()
		curW = 0
	}
	for _, word := range splitWords(s) {
		ww := lipgloss.Width(word)
		if ww > width {
			if curW > 0 {
				flush()
			}
			lines = append(lines, splitLong(word, width)...)
			continue
		}
		need := ww
		if curW > 0 {
			need++
		}
		if curW > 0 && curW+need > width {
			flush()
		}
		if curW > 0 {
			cur.WriteByte(' ')
			curW++
		}
		cur.WriteString(word)
		curW += ww
	}
	if cur.Len() > 0 || len(lines) == 0 {
		flush()
	}
	return lines
}

func splitWords(s string) []string {
	var words []string
	var b strings.Builder
	flush := func() {
		if b.Len() > 0 {
			words = append(words, b.String())
			b.Reset()
		}
	}
	i := 0
	for i < len(s) {
		if s[i] == 0x1b {
			seq, n := ansiSeq(s[i:])
			b.WriteString(seq)
			i += n
			continue
		}
		r, n := utf8.DecodeRuneInString(s[i:])
		if unicode.IsSpace(r) {
			flush()
			i += n
			continue
		}
		b.WriteRune(r)
		i += n
	}
	flush()
	return words
}

func splitLong(word string, width int) []string {
	var out []string
	var b strings.Builder
	w := 0
	i := 0
	for i < len(word) {
		if word[i] == 0x1b {
			seq, n := ansiSeq(word[i:])
			b.WriteString(seq)
			i += n
			continue
		}
		r, n := utf8.DecodeRuneInString(word[i:])
		rw := lipgloss.Width(string(r))
		if w > 0 && w+rw > width {
			out = append(out, b.String())
			b.Reset()
			w = 0
		}
		b.WriteRune(r)
		w += rw
		i += n
	}
	if b.Len() > 0 {
		out = append(out, b.String())
	}
	return out
}

func ansiSeq(s string) (string, int) {
	if len(s) < 2 || s[0] != 0x1b {
		return s[:1], 1
	}
	if s[1] == '[' {
		i := 2
		for i < len(s) {
			c := s[i]
			i++
			if c >= 0x40 && c <= 0x7e {
				return s[:i], i
			}
		}
		return s, len(s)
	}
	return s[:2], 2
}

func clipVisible(s string, width int) string {
	if width <= 1 {
		return ""
	}
	var b strings.Builder
	w := 0
	i := 0
	for i < len(s) {
		if s[i] == 0x1b {
			seq, n := ansiSeq(s[i:])
			b.WriteString(seq)
			i += n
			continue
		}
		r, n := utf8.DecodeRuneInString(s[i:])
		rw := lipgloss.Width(string(r))
		if w+rw > width-1 {
			break
		}
		b.WriteRune(r)
		w += rw
		i += n
	}
	b.WriteRune('…')
	return b.String()
}

func max(a, b int) int {
	if a > b {
		return a
	}
	return b
}
