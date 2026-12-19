package tui

import (
	"fmt"
	"strings"

	"charm.land/lipgloss/v2"
	"github.com/charmbracelet/x/ansi"
)

// modalFrame draws a modal that always fits the terminal: header on top, key
// hints on the bottom, and whatever body fits between them. The body used to be
// rendered at its natural height and clipped by the overlay, which cut off the
// bottom first — the key hints, i.e. the only way to learn how to get out.
//
// Each body entry may span several lines; focus is the index of the entry that
// must stay visible when the body has to scroll. With focus -1 the user scrolls
// it instead, through m.modalTop (see scrollModal).
func (m *Model) modalFrame(title, hint string, body []string, focus int, footer string) string {
	innerW := max(m.modalInner(), 1)
	header := m.modalHeader(title, hint, innerW)

	var rows []string
	from, to := 0, 0
	for i, entry := range body {
		if i == focus {
			from = len(rows)
		}
		rows = append(rows, strings.Split(lipgloss.Wrap(entry, innerW, ""), "\n")...)
		if i == focus {
			to = len(rows)
		}
	}

	style := modalStyle.Width(m.modalWidth())
	gap := "\n\n"
	// Border (2), vertical padding (2) and the two blank separators.
	fixed := lipgloss.Height(header) + lipgloss.Height(footer) + 2
	if m.height > 0 && len(rows)+fixed+4 > m.height {
		// Spend the decoration before the content.
		style = style.Padding(0, 2)
		gap = "\n"
		kept := rows[:0:0]
		dropFrom, dropTo := 0, 0
		for i, r := range rows {
			if strings.TrimSpace(ansi.Strip(r)) == "" {
				if i < from {
					dropFrom++
				}
				if i < to {
					dropTo++
				}
				continue
			}
			kept = append(kept, r)
		}
		size := max(m.height-fixed, 1)
		from, to = from-dropFrom, to-dropTo
		if focus < 0 {
			m.modalTop = clamp(m.modalTop, 0, max(len(kept)-size, 0))
			if m.modalTop > 0 {
				from = m.modalTop + 1 // the first step also pays for the "above" marker
				to = from + size - 2
			}
		}
		rows = windowRows(kept, from, to, size)
	} else if focus < 0 {
		m.modalTop = 0
	}
	return style.Render(header + gap + strings.Join(rows, "\n") + gap + footer)
}

// scrollModal moves a focus-less modal's body by one key press, reporting
// whether the key was a scroll key. modalFrame clamps the offset when it draws.
func (m *Model) scrollModal(key string) bool {
	page := max(m.height/2, 1)
	switch key {
	case "up":
		m.modalTop--
	case "down":
		m.modalTop++
	case "pgup":
		m.modalTop -= page
	case "pgdown":
		m.modalTop += page
	default:
		return false
	}
	m.modalTop = max(m.modalTop, 0)
	return true
}

// windowRows cuts rows down to size, keeping [from, to) in view and naming how
// much is hidden on each side.
func windowRows(rows []string, from, to, size int) []string {
	if len(rows) <= size {
		return rows
	}
	if size < 4 { // no room to spend on markers
		start := clamp(to-size, 0, min(from, len(rows)-size))
		return rows[start : start+size]
	}
	// Both markers are budgeted for, so a row freed by a missing one is spare.
	view := size - 2
	start := min(from, clamp(to-view, 0, len(rows)-view))
	if start <= 1 { // the "above" marker would hide no more than it costs
		start, view = 0, size-1
	} else if start+view >= len(rows)-1 {
		start, view = len(rows)-size+1, size-1
	}
	out := make([]string, 0, size)
	if start > 0 {
		out = append(out, modalMutedStyle.Render(fmt.Sprintf("↑ %d more", start)))
	}
	out = append(out, rows[start:start+view]...)
	if below := len(rows) - start - view; below > 0 {
		out = append(out, modalMutedStyle.Render(fmt.Sprintf("↓ %d more", below)))
	}
	return out
}

// modalKeys renders key/label pairs, breaking lines between pairs rather than
// inside them: "enter save" on one row and "& test" on the next reads as two
// different hints.
func modalKeys(width int, pairs ...string) string {
	const sep = "   "
	var lines []string
	line, lineW := "", 0
	for i := 0; i+1 < len(pairs); i += 2 {
		item := modalMutedStyle.Render(pairs[i]+" ") + modalBodyStyle.Render(pairs[i+1])
		w := lipgloss.Width(item)
		if lineW > 0 && lineW+len(sep)+w > width {
			lines = append(lines, line)
			line, lineW = "", 0
		}
		if lineW > 0 {
			line += modalBodyStyle.Render(sep)
			lineW += len(sep)
		}
		line += item
		lineW += w
	}
	return lipgloss.Wrap(strings.Join(append(lines, line), "\n"), max(width, 1), "")
}

// gauge is the progress bar shared by the sidebar, the task list and model
// pulls: heavy rule for what's done, light rule for what's left, so it still
// reads without color.
func gauge(frac float64, width int) (done, left string) {
	width = max(width, 1)
	n := clamp(int(frac*float64(width)), 0, width)
	return strings.Repeat("━", n), strings.Repeat("─", width-n)
}
