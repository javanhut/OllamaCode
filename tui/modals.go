package tui

import (
	"encoding/json"
	"fmt"
	"os"
	"sort"
	"strings"
	"time"

	"charm.land/bubbles/v2/textinput"
	"charm.land/lipgloss/v2"
	"github.com/charmbracelet/x/ansi"
	"github.com/javanhut/ollama_code/api"
	"github.com/javanhut/ollama_code/internal/jobs"
	"github.com/javanhut/ollama_code/tools"
)

func (m *Model) overlayModal(base, modal string) string {
	if m.width <= 0 || m.height <= 0 {
		return modal
	}
	mw := lipgloss.Width(modal)
	mh := lipgloss.Height(modal)
	col := max(0, (m.width-mw)/2)
	row := max(0, (m.height-mh)/2)
	return overlay(base, modal, col, row)
}

func overlay(bg, fg string, col, row int) string {
	bgLines := strings.Split(bg, "\n")
	fgLines := strings.Split(fg, "\n")
	fgWidth := 0
	for _, l := range fgLines {
		if w := lipgloss.Width(l); w > fgWidth {
			fgWidth = w
		}
	}
	for i, fgLine := range fgLines {
		target := row + i
		if target < 0 || target >= len(bgLines) {
			continue
		}
		bgLine := bgLines[target]
		bgW := lipgloss.Width(bgLine)
		need := col + fgWidth
		if bgW < need {
			bgLine += strings.Repeat(" ", need-bgW)
		}
		// A wide glyph straddling an edge can't be painted in half. Blank
		// the uncovered cell so the box and everything beyond it stay put.
		left := padCell(ansi.Truncate(bgLine, col, ""), col)
		end := col + lipgloss.Width(fgLine)
		right := ansi.TruncateLeft(bgLine, end, "")
		if lipgloss.Width(right) > max(bgW-end, 0) {
			right = " " + ansi.TruncateLeft(bgLine, end+1, "")
		}
		bgLines[target] = left + fgLine + right
	}
	return strings.Join(bgLines, "\n")
}

func (m *Model) modalWidth() int {
	if m.width <= 0 {
		return 60
	}
	w := min(min(max(m.width*3/5, 50), 78), m.width-4)
	return w
}

// modalInner is the text width inside a modalStyle box: the box width minus its
// border (2) and horizontal padding (4). Getting this wrong by even a column
// wraps every header, so the title and its "esc" hint land on separate lines.
func (m *Model) modalInner() int { return m.modalWidth() - 6 }

func (m *Model) modalHeader(title, hint string, innerW int) string {
	// Too tight for both: the footer repeats the hint, so the title wins.
	if lipgloss.Width(title)+1+lipgloss.Width(hint) > innerW {
		return modalTitleStyle.Render(truncatePlain(title, innerW))
	}
	t := modalTitleStyle.Render(title)
	h := modalHintStyle.Render(hint)
	pad := max(1, innerW-lipgloss.Width(t)-lipgloss.Width(h))
	return t + modalBodyStyle.Render(strings.Repeat(" ", pad)) + h
}

func (m *Model) settingsModal() string {
	innerW := m.modalInner()
	for _, in := range []*textinput.Model{&m.urlInput, &m.keyInput, &m.nameInput, &m.envInput} {
		in.SetWidth(max(innerW-lipgloss.Width(in.Prompt)-1, 1)) // 1 = the cursor cell
	}

	targets := m.settingsTargets()
	target := m.settingsTargetName()
	label := "default host"
	switch {
	case m.settingsIsNew():
		label = "+ new provider"
	case target != "":
		label = target
	}

	var body []string
	focus := -1
	for _, f := range m.settingsFields() {
		if f == m.settingsFocus {
			focus = len(body)
		}
		switch f {
		case settingsFocusTarget:
			row := modalMutedStyle.Render("Endpoint  ") +
				modalBodyStyle.Render("‹ "+truncatePlain(label, max(innerW-22, 8))+" ›") +
				modalMutedStyle.Render(fmt.Sprintf("  %d/%d", m.settingsTarget+1, len(targets)))
			if m.settingsFocus == settingsFocusTarget {
				row = modalMutedStyle.Render("Endpoint  ") +
					modalAccentStyle.Render("‹ "+truncatePlain(label, max(innerW-22, 8))+" › ") +
					modalMutedStyle.Render(fmt.Sprintf("←→  %d/%d", m.settingsTarget+1, len(targets)))
			}
			body = append(body, row, "")
		case settingsFocusName:
			body = append(body, m.nameInput.View())
		case settingsFocusURL:
			body = append(body, m.urlInput.View())
		case settingsFocusKey:
			body = append(body, m.keyInput.View())
		case settingsFocusEnv:
			body = append(body, m.envInput.View())
		case settingsFocusNative:
			wire := providerKindLabel(m.settingsKind)
			row := modalMutedStyle.Render("Wire  ") + modalBodyStyle.Render("‹ "+wire+" ›")
			if m.settingsFocus == settingsFocusNative {
				row = modalMutedStyle.Render("Wire  ") + modalAccentStyle.Render("‹ "+wire+" › ") +
					modalMutedStyle.Render("space")
			}
			body = append(body, row)

		case settingsFocusTrust:
			state := "off — headless runs abort on Cursor's trust prompt"
			if m.settingsTrust {
				state = "on — passes --trust"
			}
			row := modalMutedStyle.Render("Trust ") + modalBodyStyle.Render("‹ "+state+" ›")
			if m.settingsFocus == settingsFocusTrust {
				row = modalMutedStyle.Render("Trust ") + modalAccentStyle.Render("‹ "+state+" › ") +
					modalMutedStyle.Render("space")
			}
			body = append(body, row)
		}
	}

	body = append(body, modalMutedStyle.Render(ansi.Wrap(m.settingsFieldHint(target), innerW, "")))
	if m.statusMsg != "" {
		style := modalMutedStyle
		if m.statusErr {
			style = modalErrorStyle
		}
		body = append(body, "", style.Render(ansi.Wrap(stripControl(m.statusMsg), innerW, "")))
	}

	keys := []string{"↑↓", "field", "←→", "change", "enter", "save & test", "esc", "close"}
	if target != "" {
		keys = append(keys, "ctrl+d", "delete")
	}
	return m.modalFrame("Endpoints", "esc", body, focus, modalKeys(innerW, keys...))
}

// settingsFieldHint explains the fields for the selected wire format. A cursor
// provider has no URL and needs no key when the CLI is already signed in, so the
// generic key advice would be actively misleading there.
func (m *Model) settingsFieldHint(target string) string {
	if m.settingsKind == api.ProviderCursor {
		if !m.settingsTrust {
			return "Trust off: runs here will fail until you accept Cursor's trust prompt yourself"
		}
		if strings.TrimSpace(os.Getenv("CURSOR_API_KEY")) != "" {
			return "URL is the agent binary path (blank = find it on PATH) · CURSOR_API_KEY is set"
		}
		return "URL is the agent binary path (blank = find it on PATH) · key optional if you already logged in"
	}
	return m.settingsKeyHint(target)
}

// settingsKeyHint explains what the key field actually controls for the selected
// endpoint. An environment variable silently outranks the stored key, so a user
// typing into a field that is being overridden has to be told.
func (m *Model) settingsKeyHint(target string) string {
	if target == "" {
		if strings.TrimSpace(os.Getenv("OLLAMA_API_KEY")) != "" {
			return "OLLAMA_API_KEY is set — it overrides this field"
		}
		return "blank for local · set for ollama.com cloud models"
	}
	p := m.cfg.Providers[target]
	switch {
	case p.APIKeyEnv == "":
		return "key is stored in config.json — naming an env var above keeps it out"
	case strings.TrimSpace(os.Getenv(p.APIKeyEnv)) != "":
		return "$" + p.APIKeyEnv + " is set — it overrides this field"
	default:
		return "$" + p.APIKeyEnv + " is unset — this field is the fallback"
	}
}

func (m *Model) pickerModal() string {
	innerW := m.modalInner()
	title := "Select model"
	if m.pickerPurpose == "cursor_pair" {
		title = "Pair Cursor planning model"
	}
	var body []string

	// The endpoint row only earns its space once there is somewhere else to go.
	targets := m.pickerTargets()
	if m.pickerPurpose == "" && len(targets) > 1 {
		label := "default host"
		if m.modelsFrom != "" {
			label = m.modelsFrom
		}
		body = append(body, modalMutedStyle.Render("Endpoint  ")+
			modalAccentStyle.Render("‹ "+truncatePlain(label, max(innerW-24, 8))+" › ")+
			modalMutedStyle.Render(fmt.Sprintf("←→  %d/%d", m.pickerTarget+1, len(targets))))
	}

	endpoint, _ := m.pickerHost()
	host := strings.TrimPrefix(strings.TrimPrefix(endpoint.URL(), "http://"), "https://")
	if m.pickerPurpose == "cursor_pair" {
		host = fmt.Sprintf("%s for explore/write + %s for plan", m.pairLocalModel, m.pairCursor)
	} else {
		if host == "" {
			host = "the cursor agent on PATH"
		}
		host = "on " + host
	}
	body = append(body, modalMutedStyle.Render(truncatePlain(host, innerW)), "")

	// Pull-in-progress view takes over the modal body.
	if m.pulling {
		body = append(body,
			modalAccentStyle.Render(ansi.Wrap("Pulling "+m.pullName, innerW, "")), "",
			modalMutedStyle.Render(truncatePlain(m.pullStatus, innerW)))
		if m.pullTotal > 0 {
			body = append(body, renderProgressBar(m.pullCompleted, m.pullTotal, innerW-5),
				modalMutedStyle.Render(fmt.Sprintf("%s / %s", humanBytes(m.pullCompleted), humanBytes(m.pullTotal))))
		}
		return m.modalFrame(title, "esc", body, -1, modalKeys(innerW, "esc", "cancel"))
	}

	// Browsing to an endpoint that is down must say so — otherwise the list just
	// comes back empty with no reason given.
	if m.statusMsg != "" {
		style := modalMutedStyle
		if m.statusErr {
			style = modalErrorStyle
		}
		body = append(body, style.Render(ansi.Wrap(stripControl(m.statusMsg), innerW, "")), "")
	}

	if m.pullErr != "" {
		body = append(body, modalErrorStyle.Render(ansi.Wrap(stripControl("pull failed: "+m.pullErr), innerW, "")))
		if hint := pullErrorHint(m.cfg.Host, m.pullErr); hint != "" {
			body = append(body, modalMutedStyle.Render(ansi.Wordwrap(hint, innerW, " -")))
		}
		body = append(body, "")
	}

	focus := -1
	if len(m.models) == 0 {
		empty := "no models installed — press p to pull one"
		if m.modelsFrom != "" {
			empty = "no models listed by " + m.modelsFrom
		}
		body = append(body, modalMutedStyle.Render(ansi.Wrap(empty, innerW, "")))
	} else {
		body = append(body, modalAccentStyle.Render("Available"))
		view := pickerWindow(len(m.models), m.picker, 8)
		for i := view.start; i < view.end; i++ {
			name := m.models[i]
			// The stored default is a route spec, so a provider's models only
			// match once the prefix is put back on.
			spec := name
			if m.modelsFrom != "" {
				spec = m.modelsFrom + ":" + name
			}
			marker := "  "
			if spec == m.cfg.Model {
				marker = modalAccentStyle.Render(" •")
			}
			if i == m.picker {
				focus = len(body)
				// The highlighted tag is spelled out: quantization and size sit
				// at the end of it, which is exactly what truncation removes.
				tag := strings.ReplaceAll(ansi.Hardwrap(name, max(innerW-4, 1), true), "\n", "\n ")
				body = append(body, lipgloss.JoinHorizontal(lipgloss.Top, marker,
					modalSelectStyle.Width(max(innerW-2, 1)).Render(" "+tag)))
				continue
			}
			body = append(body, marker+" "+modalBodyStyle.Render(truncatePlain(name, innerW-4)))
		}
		if view.start > 0 || view.end < len(m.models) {
			body = append(body, modalMutedStyle.Render(fmt.Sprintf("   %d / %d", m.picker+1, len(m.models))))
		}
	}

	// Name-entry view for pulling a new model.
	if m.pullInput.Focused() {
		m.pullInput.SetWidth(max(innerW-lipgloss.Width(m.pullInput.Prompt)-1, 1))
		guide := "Use the exact tag from ollama.com — cloud models need the -cloud suffix (e.g. gpt-oss:120b-cloud)."
		if strings.Contains(strings.ToLower(m.cfg.Host), "ollama.com") {
			guide = "Heads up: pulling needs your local daemon (http://localhost:11434), not ollama.com. Cloud models register through the daemon after `ollama signin`."
		}
		body = append(body, "", modalAccentStyle.Render("Pull a model"))
		focus = len(body)
		body = append(body, m.pullInput.View(), modalMutedStyle.Render(ansi.Wordwrap(guide, innerW, " -")))
		return m.modalFrame(title, "esc", body, focus, modalKeys(innerW, "enter", "pull", "esc", "cancel"))
	}

	enterAction := "chat"
	if m.pickerPurpose == "cursor_pair" {
		enterAction = "save pair"
	}
	keys := []string{"↑↓", "select", "enter", enterAction, "r", "refresh"}
	if m.pickerPurpose != "cursor_pair" && m.modelsFrom == "" {
		if cursor := m.cursorPlanProvider(); cursor != "" {
			keys = append(keys, "c", "pair Cursor plan")
		}
		keys = append(keys, "p", "pull")
	}
	return m.modalFrame(title, "esc", body, focus, modalKeys(innerW, append(keys, "esc", "close")...))
}

// jobRow is one row in the /jobs modal: a background shell job
// (run_shell background=true) or a background sub-agent job.
// jobRegistry is the job source for the /jobs modal. It is a variable so tests
// can point the modal at a fresh registry: the process registry is global and
// keeps finished jobs forever, so one test starting a background shell would
// otherwise show up in every later test's rows.
var jobRegistry = jobs.Default

type jobRow struct {
	shell  bool // true = shell job; false = sub-agent job
	id     int
	done   bool
	status string // "running (…)" / "exited N" / "done (…)"
	text   string // command line or task summary
}

// jobRows snapshots both job registries. Both keep finished jobs on purpose,
// so the modal doubles as a "what ran" list, not just a kill switch.
func (m *Model) jobRows() []jobRow {
	var rows []jobRow
	// Shell jobs live in the unified registry (internal/jobs); their label is
	// already the one-line form of the command, so a heredoc or multi-line
	// script cannot wreck the list layout.
	for _, j := range jobRegistry().List() {
		if j.Kind() != jobs.KindShell {
			continue
		}
		rows = append(rows, jobRow{
			shell:  true,
			id:     j.ID(),
			done:   j.State() != jobs.StatusRunning,
			status: j.StatusLine(),
			text:   j.Label(),
		})
	}
	if m.subagents != nil {
		for _, j := range m.subagents.all() {
			done, _, _ := j.snapshot()
			tasks := "1 task"
			if len(j.tasks) != 1 {
				tasks = fmt.Sprintf("%d tasks", len(j.tasks))
			}
			rows = append(rows, jobRow{id: j.id, done: done, status: j.statusLine(), text: tasks + ": " + strings.Join(j.tasks, " | ")})
		}
	}
	return rows
}

// jobsModal lists background shell and sub-agent jobs, mirroring the model
// picker's scrollable-list chrome.
func (m *Model) jobsModal() string {
	innerW := m.modalInner()
	var body []string
	focus := -1
	rows := m.jobRows()
	if len(rows) == 0 {
		body = append(body, modalMutedStyle.Render(ansi.Wrap("no background jobs — run_shell background jobs and sub-agents show up here", innerW, "")))
	} else {
		if m.jobsCursor >= len(rows) {
			m.jobsCursor = len(rows) - 1
		}
		view := pickerWindow(len(rows), m.jobsCursor, 8)
		for i := view.start; i < view.end; i++ {
			r := rows[i]
			kind := "agent"
			if r.shell {
				kind = "shell"
			}
			if i == m.jobsCursor {
				focus = len(body)
				// The selected job gets a second line, so what x would kill is
				// readable even when the list truncates it.
				head := truncatePlain(fmt.Sprintf("#%-3d %-5s %s", r.id, kind, r.status), innerW-4)
				body = append(body, "  "+modalSelectStyle.Render(padCell(" "+head+" ", innerW-2)),
					"     "+modalMutedStyle.Render(truncatePlain(r.text, innerW-5)))
				continue
			}
			body = append(body, "   "+modalBodyStyle.Render(truncatePlain(fmt.Sprintf("#%-3d %-5s %-24s %s", r.id, kind, r.status, r.text), innerW-4)))
		}
		if view.start > 0 || view.end < len(rows) {
			body = append(body, modalMutedStyle.Render(fmt.Sprintf("   %d / %d", m.jobsCursor+1, len(rows))))
		}
	}
	return m.modalFrame("Background jobs", "esc", body, focus,
		modalKeys(innerW, "↑↓", "select", "x/d", "kill", "r", "refresh", "esc", "close"))
}

// pullErrorHint maps the common /api/pull failure modes to actionable guidance,
// since the daemon's raw error ("file does not exist", "unauthorized") rarely
// tells the user what to actually do. Returns "" when nothing useful applies.
func pullErrorHint(host, errMsg string) string {
	e := strings.ToLower(errMsg)
	onCloudHost := strings.Contains(strings.ToLower(host), "ollama.com")
	switch {
	case strings.Contains(e, "unauthorized") || strings.Contains(e, "401"):
		return "Cloud models are pulled through your LOCAL daemon (URL http://localhost:11434) after `ollama signin` — not directly against ollama.com, which only serves chat."
	case strings.Contains(e, "manifest"), strings.Contains(e, "does not exist"), strings.Contains(e, "not found"):
		if onCloudHost {
			return "You can't pull from ollama.com — point the URL at your local daemon (http://localhost:11434) to register a cloud model, then chat."
		}
		return "Check the exact tag — cloud models need the full size and the -cloud suffix (e.g. gpt-oss:120b-cloud). Copy the name from the model's page on ollama.com."
	default:
		return ""
	}
}

// humanBytes formats a byte count as a compact human-readable string.
func humanBytes(n int64) string {
	const unit = 1024
	if n < unit {
		return fmt.Sprintf("%d B", n)
	}
	div, exp := int64(unit), 0
	for x := n / unit; x >= unit; x /= unit {
		div *= unit
		exp++
	}
	return fmt.Sprintf("%.1f %cB", float64(n)/float64(div), "KMGTPE"[exp])
}

// renderProgressBar draws a gauge of the given width followed by a percentage
// (5 more columns).
func renderProgressBar(completed, total int64, width int) string {
	frac := 0.0
	if total > 0 {
		frac = min(max(float64(completed)/float64(total), 0), 1)
	}
	done, left := gauge(frac, max(width, 4))
	return modalAccentStyle.Render(done) + modalMutedStyle.Render(left+fmt.Sprintf(" %3.0f%%", frac*100))
}

func (m *Model) helpModal() string {
	w := m.modalWidth()
	innerW := m.modalInner()
	header := m.modalHeader("Help", "esc", innerW)
	scroll := ""
	if !(m.helpViewport.AtTop() && m.helpViewport.AtBottom()) {
		scroll = fmt.Sprintf(" · %d%%", int(m.helpViewport.ScrollPercent()*100))
	}
	keys := "↑/↓ · pgup/pgdn scroll · esc close"
	if lipgloss.Width(keys+scroll) > innerW {
		keys = "↑/↓ · pgup/pgdn"
	}
	if lipgloss.Width(keys+scroll) > innerW {
		keys = "↑/↓"
	}
	hint := modalMutedStyle.Render(keys + scroll)
	return modalStyle.Width(w).Render(header + "\n" + hint + "\n\n" + m.helpViewport.View())
}

// helpContent renders the help rows into the given width. Kept separate from
// helpModal so the /help entry point can load it into the scroll viewport.
type helpRow struct{ key, desc string }

func (m *Model) helpContent(innerW int) string {
	rows := []helpRow{
		{"", "Modes"},
		{"explore", "read-only — model can only inspect"},
		{"plan", "read + update session notes"},
		{"write", "all tools; writes need your approval"},
		{"auto", "autonomous — unlimited changes in workspace"},
		{"shift+tab", "cycle modes"},
		{"", ""},
		{"", "Slash commands"},
	}
	// Generated from the completion menu's list so the two can't drift — the help
	// screen used to hardcode half of them.
	for _, c := range slashCommands {
		rows = append(rows, helpRow{c.name, c.desc})
	}
	rows = append(rows, []helpRow{
		{"", ""},
		{"", "Keys"},
		{"enter", "send message"},
		{"shift+enter", "newline in input"},
		{"shift+↑/↓", "scroll one line"},
		{"ctrl+↑/↓", "scroll one line (alt)"},
		{"pgup/pgdn", "page up/down"},
		{"ctrl+u/d", "half page up/down"},
		{"ctrl+g", "jump to the newest output"},
		{"ctrl+f", "find in the transcript (n/N to step)"},
		{"ctrl+c", "quit"},
		{"ctrl+t", "expand/collapse tool calls in transcript"},
		{"ctrl+o", "full tool results on/off (same as /verbose)"},
		{"ctrl+s/esc", "stop a streaming response"},
		{"", ""},
		{"", "Permission prompts (write mode)"},
		{"y/enter", "allow this call"},
		{"a", "allow all calls in this turn"},
		{"s", "allow the shown rule for this session"},
		{"A", "always allow the shown rule (saved to config)"},
		{"↑/↓", "scroll a long request before deciding"},
		{"n/esc", "deny this call"},
		{"", ""},
		{"", "Mouse"},
		{"click+drag", "select lines (auto-scrolls at edges)"},
		{"release", "copy selection to clipboard"},
		{"wheel", "scroll viewport"},
	}...)

	var b strings.Builder
	keyW := 14
	keyStyle := modalBodyStyle.Foreground(secondaryColor).Bold(true)
	for _, r := range rows {
		if r.key == "" && r.desc == "" {
			b.WriteString("\n")
			continue
		}
		if r.key == "" {
			b.WriteString(modalAccentStyle.Render(ansi.Wrap(r.desc, max(1, innerW), "")))
			b.WriteString("\n")
			continue
		}
		if innerW <= keyW+8 || lipgloss.Width(r.key) >= keyW {
			b.WriteString(keyStyle.Render(ansi.Wrap(r.key, max(1, innerW), "")))
			b.WriteString("\n")
			indent := min(2, max(0, innerW-1))
			wrapped := ansi.Wrap(r.desc, max(1, innerW-indent), "")
			pad := strings.Repeat(" ", indent)
			b.WriteString(modalBodyStyle.Render(pad + strings.ReplaceAll(wrapped, "\n", "\n"+pad)))
			b.WriteString("\n")
			continue
		}
		k := padCell(r.key, keyW)
		b.WriteString(keyStyle.Render(k))
		wrapped := ansi.Wrap(r.desc, max(1, innerW-keyW), "")
		for i, line := range strings.Split(wrapped, "\n") {
			if i > 0 {
				b.WriteString("\n")
				b.WriteString(strings.Repeat(" ", keyW))
			}
			b.WriteString(modalBodyStyle.Render(line))
		}
		b.WriteString("\n")
	}
	return b.String()
}

func (m *Model) notesModal() string {
	innerW := m.modalInner()
	var body []string
	if notes := m.notes.get(); notes == "" {
		body = append(body, modalMutedStyle.Render("(empty)"),
			modalMutedStyle.Render(ansi.Wrap("The model can read/append/replace these via tools.", innerW, "")))
	} else {
		body = append(body, modalBodyStyle.Render(ansi.Wrap(stripControl(notes), innerW, "")))
	}
	return m.modalFrame("Session notes", "esc", body, -1, modalKeys(innerW, "esc", "close"))
}

// statsModal reports what the session has cost so far, built from the per-turn
// records the transcript footers already use.
func (m *Model) statsModal() string {
	innerW := m.modalInner()
	footer := modalKeys(innerW, "esc", "close")
	var body []string
	row := func(k, v string) {
		body = append(body, modalMutedStyle.Render(padCell(k, 16))+modalBodyStyle.Render(v))
	}

	var total, tools, slowest time.Duration
	var calls, turns int
	for _, r := range m.turnRecords {
		turns++
		total += r.total
		tools += r.tools
		calls += r.calls
		slowest = max(slowest, r.total)
	}
	if turns == 0 {
		return m.modalFrame("Session stats", "esc", []string{modalMutedStyle.Render("No completed turns yet.")}, -1, footer)
	}

	row("turns", fmt.Sprintf("%d", turns))
	row("total time", shortDuration(total))
	row("thinking", shortDuration(total-tools))
	row("tools", fmt.Sprintf("%s · %d call%s", shortDuration(tools), calls, plural(calls)))
	row("slowest turn", shortDuration(slowest))
	row("average turn", shortDuration(total/time.Duration(turns)))
	body = append(body, "")
	if m.contextLimit > 0 {
		m.ensureMeasuredRatio()
		row("context", fmt.Sprintf("%dk / %dk tokens", m.displayTokens()/1000, m.contextLimit/1000))
	}
	row("model", m.modelName)
	row("mode", strings.ToUpper(m.mode.String()))
	return m.modalFrame("Session stats", "esc", body, -1, footer)
}

// diffModal renders the full-screen, scrollable diff viewer (/diff). It uses a
// bordered box with no filled background so the diff colors from colorizeDiff
// read the same as they do in the transcript.
func (m *Model) diffModal() string {
	c := m.mode.color()
	style := lipgloss.NewStyle().
		Border(lipgloss.RoundedBorder()).
		BorderForeground(c).
		Padding(0, 1).
		Width(m.diffWidth())
	title := "Diff — last turn"
	for _, hint := range []string{"  ↑/↓ scroll · esc close", "  esc"} {
		if lipgloss.Width(title+hint) <= m.diffWidth()-4 {
			return style.Render(headingStyle.Foreground(c).Render(title) + mutedStyle.Render(hint) + "\n\n" + m.diffViewport.View())
		}
	}
	return style.Render(headingStyle.Foreground(c).Render(truncatePlain(title, m.diffWidth()-4)) + "\n\n" + m.diffViewport.View())
}

// diffWidth is the diff viewer's box width. Code wants columns more than prose
// does, so it takes most of the screen instead of the other modals' 78.
func (m *Model) diffWidth() int { return max(min(m.width-4, 140), 1) }

// styleDiffLine colorizes one diff preview line on the modal background:
// additions green, deletions red, everything else muted.
func styleDiffLine(line string, w int) string {
	line = truncatePlain(expandTabs(line), w)
	switch {
	case strings.HasPrefix(line, "+"):
		return modalDiffAdd.Render(line)
	case strings.HasPrefix(line, "-"):
		return modalDiffDel.Render(line)
	default:
		return modalMutedStyle.Render(line)
	}
}

// routeConfirmModal offers the plan-mode model for a request that scored as
// planning work. Declining is the default: it costs nothing and stays local.
func (m *Model) routeConfirmModal() string {
	innerW := m.modalInner()
	body := []string{
		modalBodyStyle.Render("Run it in plan mode on") + " " + modalAccentStyle.Render(m.modelForMode(PlanMode)) + modalBodyStyle.Render("?"),
		modalMutedStyle.Render(ansi.Wrap("staying local keeps "+m.modelName+" in "+m.mode.String()+" mode", innerW, "")),
	}
	if len(m.routeReasons) > 0 {
		body = append(body, "", modalMutedStyle.Render(ansi.Wrap("matched: "+strings.Join(m.routeReasons, ", "), innerW, "")))
	}
	return m.modalFrame("This looks like planning work", "n=stay local", body, -1,
		modalKeys(innerW, "y/enter", "switch to plan", "n/esc", "stay local"))
}

// questionModal renders an ask_user call as a pick-one list. The options are
// the model's own labels, so whichever one is chosen comes back as text it
// already knows how to read — which is the whole point of the picker over a
// free-text reply it has to parse. A recommended option is marked, and a
// multi-select question gets checkboxes (space toggles, enter confirms).
func (m *Model) questionModal() string {
	innerW := m.modalInner()
	body := []string{modalBodyStyle.Render(ansi.Wrap(stripControl(m.question.Question), innerW, "")), ""}
	focus := 0
	for i, opt := range m.question.Options {
		prefix, suffix := "", ""
		if m.question.MultiSelect {
			prefix = "[ ] "
			if m.questionChecked[i] {
				prefix = "[x] "
			}
		}
		if m.question.Recommended != "" && opt == m.question.Recommended {
			suffix = " (recommended)"
		}
		if i == m.questionCursor {
			focus = len(body)
		}
		body = append(body, modalOption(prefix+fmt.Sprintf("%d. ", i+1), stripControl(opt)+suffix, i == m.questionCursor, innerW))
	}
	last := len(m.question.Options)
	if m.questionCursor == last {
		focus = len(body)
	}
	body = append(body, modalOption(fmt.Sprintf("%d. ", last+1), "Type a different answer…", m.questionCursor == last, innerW))

	keys := []string{"↑/↓", "move", "1-9", "pick", "type/esc", "own answer"}
	if m.question.MultiSelect {
		keys = []string{"↑/↓", "move", "space", "toggle", "enter", "confirm", "type/esc", "own answer"}
	}
	return m.modalFrame("The model is asking", "esc=type instead", body, focus, modalKeys(innerW, keys...))
}

// modalOption renders one numbered choice. Long labels wrap under their own
// text: a choice cut off at "Wrap on word boundaries and..." can't be made.
func modalOption(number, label string, selected bool, innerW int) string {
	indent := strings.Repeat(" ", lipgloss.Width(number)+2)
	text := "  " + number + strings.ReplaceAll(
		ansi.Wrap(label, max(innerW-len(indent)-1, 1), ""), "\n", "\n"+indent)
	if selected {
		return modalSelectStyle.Render("›" + text[1:])
	}
	return modalBodyStyle.Render(text)
}

// loopGuardModal asks the human to call a detected doom loop: end the turn,
// let the agent keep going, or take the looping tool away. The turn is parked
// behind it — no stream runs until a choice lands.
func (m *Model) loopGuardModal() string {
	innerW := m.modalInner()
	reason := ""
	options := []string{"Stop turn", "Continue anyway"}
	if m.loopEscalation != nil {
		reason = m.loopEscalation.reason()
		options = loopEscalationOptions(m.loopEscalation)
	}
	body := []string{modalBodyStyle.Render(ansi.Wrap(reason, innerW, "")), ""}
	focus := len(body) + m.loopGuardCursor
	for i, opt := range options {
		body = append(body, modalOption(fmt.Sprintf("%d. ", i+1), opt, i == m.loopGuardCursor, innerW))
	}
	return m.modalFrame("Agent appears stuck", "esc=stop turn", body, focus,
		modalKeys(innerW, "↑/↓", "move", "1-9", "pick", "enter", "choose", "esc", "stop turn"))
}

func (m *Model) permissionModal() string {
	innerW := m.modalInner()
	const title, hint = "Tool wants to run", "n=deny"
	if m.pending == nil || m.pending.index >= len(m.pending.calls) {
		return m.modalFrame(title, hint, []string{modalMutedStyle.Render("(no pending call)")}, -1, modalKeys(innerW, "esc", "close"))
	}
	call := m.pending.calls[m.pending.index]

	// Name the exact rule shift+A would write. "Always allow" is a permanent
	// widening of the safety boundary, so it should never be a mystery key.
	rule, scoped := tools.ScopedPermissionRuleFor(call)
	ruleText := modalMutedStyle.Render("rule ") +
		modalAccentStyle.Render(ansi.Wrap(stripControl(rule.String()), max(innerW-5, 1), ""))
	footer := modalKeys(innerW, "y/enter", "allow once", "a", "allow all in this turn", "n/esc", "deny") + "\n"
	if scoped {
		footer += ruleText + "\n" + modalKeys(innerW, "s", "allow rule for this session", "A", "always (saves it to config)")
	} else {
		footer += modalKeys(innerW, "s / A", "allow once only — this command is too complex to scope into a reusable rule")
	}

	// The diff below already shows what an edit changes, so its arguments stay
	// one line each; anything else has no other place to be read in full.
	isDiff := diffPreviewTools[call.Function.Name]
	args := formatToolArgs(call.Function.Arguments, innerW, !isDiff)
	body := []string{modalAccentStyle.Render(truncatePlain(stripControl(call.Function.Name), innerW)), ""}
	// On a tiny screen the hints would leave no room for the call itself. Shorten
	// them and let the rule scroll with the body.
	if m.height > 0 && lipgloss.Height(footer) > max(m.height/3, 3) {
		keys := []string{"y", "once", "a", "turn", "n", "deny"}
		if scoped {
			body = append(body, ruleText)
			keys = append(keys, "s", "session", "A", "always")
		}
		footer = modalKeys(innerW, keys...)
	}
	for _, line := range args {
		body = append(body, modalBodyStyle.Render(line))
	}
	if m.pending.preview != "" {
		body = append(body, "", modalMutedStyle.Render("Preview:"))
		for line := range strings.SplitSeq(stripControl(m.pending.preview), "\n") {
			if isDiff {
				body = append(body, styleDiffLine(line, innerW))
			} else {
				body = append(body, modalMutedStyle.Render(ansi.Wrap(expandTabs(line), innerW, "")))
			}
		}
	}
	return m.modalFrame(title, hint, body, -1, footer)
}

// formatToolArgs lists a call's arguments as "key: value" lines no wider than
// width. With wrap set, long values continue on indented lines instead of being
// cut: approving a command whose tail is hidden is approving something unread.
func formatToolArgs(raw json.RawMessage, width int, wrap bool) []string {
	if len(raw) == 0 {
		return []string{"(no args)"}
	}
	fit := func(line string) []string {
		line = expandTabs(stripControl(line))
		if !wrap {
			return []string{truncatePlain(line, width)}
		}
		lines := strings.Split(ansi.Wrap(line, max(width-2, 1), ""), "\n")
		for i := 1; i < len(lines); i++ {
			lines[i] = "  " + lines[i]
		}
		return lines
	}
	var obj map[string]any
	if err := json.Unmarshal(raw, &obj); err != nil {
		return fit(strings.ReplaceAll(string(raw), "\n", "⏎ "))
	}
	keys := make([]string, 0, len(obj))
	for k := range obj {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	var out []string
	for _, k := range keys {
		val := fmt.Sprint(obj[k])
		if s, ok := obj[k].(string); ok {
			val = s
		}
		out = append(out, fit(k+": "+strings.ReplaceAll(val, "\n", "⏎ "))...)
	}
	return out
}

func pickerWindow(total, cursor, size int) windowRange {
	if total <= size {
		return windowRange{0, total}
	}
	start := max(cursor-size/2, 0)
	end := start + size
	if end > total {
		end = total
		start = end - size
	}
	return windowRange{start, end}
}
