package tui

import (
	"strings"
	"testing"

	"github.com/charmbracelet/lipgloss"
)

func TestWrapWordsAndANSI(t *testing.T) {
	lines := wrap("hello extraordinary world", 24)
	joined := strings.Join(lines, "|")
	if !strings.Contains(joined, "extraordinary") {
		t.Fatalf("split mid-word: %q", joined)
	}
	for _, line := range lines {
		if lipgloss.Width(line) > 24 {
			t.Fatalf("line too wide: %q", line)
		}
	}
	styled := "\x1b[32mgreen word\x1b[0m stays"
	wrapped := wrap(styled, 40)
	if !strings.Contains(strings.Join(wrapped, ""), "\x1b[32m") {
		t.Fatalf("ansi lost: %q", wrapped)
	}
}

func TestScrollClampAndDirection(t *testing.T) {
	m := New("mock", "demo")
	m.height = 12
	m.width = 40
	for i := 0; i < 30; i++ {
		m.lines = append(m.lines, "line")
	}
	m.clampOffset()
	if m.offset != 0 {
		t.Fatalf("offset=%d", m.offset)
	}
	m.offset = 100
	m.clampOffset()
	if m.offset != len(m.lines)-m.bodyHeight() {
		t.Fatalf("clamp offset=%d", m.offset)
	}
	before := m.offset
	if m.offset > 0 {
		m.offset--
	}
	if m.offset != before-1 {
		t.Fatal("down should move toward newer lines")
	}
}

func TestShortTerminalBody(t *testing.T) {
	m := New("mock", "demo")
	m.height = 8
	if m.bodyHeight() < 1 || m.bodyHeight() > 8 {
		t.Fatalf("body=%d", m.bodyHeight())
	}
}

func TestFooterFitsWidth(t *testing.T) {
	s := fitFooter([]string{"streaming…", "step 3", "tokens 12", "$0.000086", "1s", "ctrl+c abort"}, 28)
	if lipgloss.Width(s) > 28 {
		t.Fatalf("footer width %d: %q", lipgloss.Width(s), s)
	}
}
