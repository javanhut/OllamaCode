package tui

import (
	"strings"
	"testing"

	tea "charm.land/bubbletea/v2"
	"charm.land/lipgloss/v2"
	"github.com/charmbracelet/x/ansi"
)

func TestHelpWrappingPreservesDetails(t *testing.T) {
	for _, width := range []int{20, 36, 54} {
		plain := ansi.Strip((&Model{}).helpContent(width))
		compact := strings.Join(strings.Fields(plain), "")
		for _, c := range slashCommands {
			for _, part := range []string{c.name, c.desc} {
				if !strings.Contains(compact, strings.Join(strings.Fields(part), "")) {
					t.Errorf("width %d: missing %q", width, part)
				}
			}
		}
		for _, part := range []string{"Permission prompts (write mode)", "select lines (auto-scrolls at edges)", "expand/collapse tool calls in transcript"} {
			if !strings.Contains(compact, strings.Join(strings.Fields(part), "")) {
				t.Errorf("width %d: missing %q", width, part)
			}
		}
		for line := range strings.SplitSeq(plain, "\n") {
			if w := lipgloss.Width(line); w > width {
				t.Errorf("width %d: line width %d: %q", width, w, line)
			}
		}
	}
}

func TestHelpReflowsWhileOpen(t *testing.T) {
	m := press(t, typeKeys(t, newSized(t), "/help"), tea.KeyEnter, 0)
	for _, width := range []int{120, 60, 40, 24, 80} {
		m.Update(tea.WindowSizeMsg{Width: width, Height: 20})
		m = press(t, m, tea.KeyPgDown, 0)
		if m.helpViewport.Width() != m.modalInner() || lipgloss.Height(m.helpModal()) > 20 || lipgloss.Width(m.helpModal()) > width {
			t.Errorf("width %d: help viewport %d, inner %d, box %dx%d", width, m.helpViewport.Width(), m.modalInner(), lipgloss.Width(m.helpModal()), lipgloss.Height(m.helpModal()))
		}
		m.helpViewport.GotoBottom()
		if !strings.Contains(ansi.Strip(m.View().Content), "wheel") {
			t.Errorf("width %d: last shortcut missing", width)
		}
	}
	m = press(t, m, tea.KeyEsc, 0)
	if m.state != stateChat {
		t.Fatal("Esc did not return to chat")
	}
}

func TestHelpOverlayWideCharacterEdges(t *testing.T) {
	got := ansi.Strip(overlay("a目录b", "[]", 2, 0))
	if got != "a [] b" {
		t.Fatalf("overlay shifted a wide character boundary: %q", got)
	}
}
