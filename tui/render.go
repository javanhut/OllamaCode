package tui

import (
	"encoding/json"
	"fmt"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"unicode"
	"unicode/utf8"

	"charm.land/lipgloss/v2"
	"github.com/charmbracelet/glamour"
	glamourAnsi "github.com/charmbracelet/glamour/ansi"
	glamourStyles "github.com/charmbracelet/glamour/styles"
	"github.com/charmbracelet/x/ansi"
	"github.com/javanhut/ollama_code/tools"
)

var (
	diffAddStyle  = lipgloss.NewStyle().Foreground(lipgloss.Color("42"))  // additions: green
	diffDelStyle  = lipgloss.NewStyle().Foreground(lipgloss.Color("203")) // deletions: red
	diffMetaStyle = lipgloss.NewStyle().Foreground(lipgloss.Color("244")) // hunk/file headers: dim
)

// splitDiff separates a mutating-tool result into its human summary (everything
// before the unified-diff block) and the diff itself. diff is "" when the result
// carries no diff. Matches the "--- path" / "+++ path" header unifiedDiff emits.
func splitDiff(result string) (summary, diff string) {
	lines := strings.Split(result, "\n")
	for i := 0; i+1 < len(lines); i++ {
		if strings.HasPrefix(lines[i], "--- ") && strings.HasPrefix(lines[i+1], "+++ ") {
			return strings.TrimRight(strings.Join(lines[:i], "\n"), "\n"), strings.Join(lines[i:], "\n")
		}
	}
	return result, ""
}

// diffLineKind classifies a diff line: 'm' file/hunk header, '+' addition,
// '-' deletion, ' ' context. Header prefixes ("+++"/"---") are checked before
// the single "+"/"-" cases so they aren't miscolored as add/delete.
func diffLineKind(ln string) byte {
	switch {
	case strings.HasPrefix(ln, "@@"), strings.HasPrefix(ln, "+++"), strings.HasPrefix(ln, "---"):
		return 'm'
	case strings.HasPrefix(ln, "+"):
		return '+'
	case strings.HasPrefix(ln, "-"):
		return '-'
	default:
		return ' '
	}
}

// hunkRe matches the "@@ -old,n +new,m @@" header unifiedDiff emits, capturing
// the line each hunk starts at in the old and new file.
var hunkRe = regexp.MustCompile(`^@@ -(\d+),\d+ \+(\d+),\d+ @@`)

// colorizeDiff styles a unified-diff block: additions green, deletions red,
// file/hunk headers dim. Each line gets a line-number gutter — the new file's
// number, except deletions which show the old file's. Long lines wrap under
// their own text; the block and each line are capped so one large edit or a
// minified file can't flood the transcript.
func colorizeDiff(diff string, width int) string {
	const maxLines = 200
	const gutter = 5 // "1234 "
	body := max(width-gutter, 4)
	maxWrap := max(400/body, 4) // rows one source line may take: ~400 columns of it
	lines := strings.Split(expandTabs(stripControl(diff)), "\n")
	truncated := false
	if len(lines) > maxLines {
		lines = lines[:maxLines]
		truncated = true
	}
	var b strings.Builder
	oldNo, newNo := 0, 0
	for _, ln := range lines {
		kind := diffLineKind(ln)
		num := ""
		switch kind {
		case 'm':
			if mt := hunkRe.FindStringSubmatch(ln); mt != nil {
				oldNo, _ = strconv.Atoi(mt[1])
				newNo, _ = strconv.Atoi(mt[2])
			}
		case '+':
			num = strconv.Itoa(newNo)
			newNo++
		case '-':
			num = strconv.Itoa(oldNo)
			oldNo++
		default:
			num = strconv.Itoa(newNo)
			oldNo++
			newNo++
		}
		style := mutedStyle
		switch kind {
		case 'm':
			style = diffMetaStyle
		case '+':
			style = diffAddStyle
		case '-':
			style = diffDelStyle
		}
		// Continuation rows sit one column in, past the +/- marker.
		rows := []string{ln}
		if lipgloss.Width(ln) > body {
			_, size := utf8.DecodeRuneInString(ln)
			rows = strings.Split(ansi.Wrap(ln[size:], body-2, ""), "\n")
			rows[0] = ln[:size] + rows[0]
		}
		if len(rows) > maxWrap {
			rows = rows[:maxWrap]
			rows[maxWrap-1] = ansi.Truncate(rows[maxWrap-1], body-2, "") + "…"
		}
		for i, row := range rows {
			if i > 0 {
				num, row = "", " "+row
			}
			b.WriteString(diffMetaStyle.Render(fmt.Sprintf("%4s ", num)))
			b.WriteString(style.Render(row))
			b.WriteByte('\n')
		}
	}
	if truncated {
		b.WriteString(diffMetaStyle.Render("… (diff truncated)"))
		b.WriteByte('\n')
	}
	return strings.TrimRight(b.String(), "\n")
}

// lastNonEmptyLine returns the last line of s with content, for one-line tickers.
func lastNonEmptyLine(s string) string {
	lines := strings.Split(s, "\n")
	for _, line := range slices.Backward(lines) {
		if ln := strings.TrimSpace(line); ln != "" {
			return ln
		}
	}
	return ""
}

func plural(n int) string {
	if n == 1 {
		return ""
	}
	return "s"
}

// expandTabs replaces tabs with spaces. Width functions count a tab as zero
// columns and the viewport draws it as several, so any tab left in measured text
// overflows its row — which for gofmt'd code is nearly every line of a diff.
func expandTabs(s string) string { return strings.ReplaceAll(s, "\t", "    ") }

// stripControl removes ANSI escape sequences and stray control characters
// (except \n and \t) so pasted text or tool output can't corrupt the terminal
// layout when echoed back into the transcript. That includes DEL and the C1
// block, where some terminals accept U+009B as the start of an escape sequence.
func stripControl(s string) string {
	s = ansi.Strip(s)
	return strings.Map(func(r rune) rune {
		if unicode.IsControl(r) && r != '\n' && r != '\t' {
			return -1
		}
		return r
	}, s)
}

// Render tool data literally. Markdown would reinterpret output and add a
// second wrap margin behind the viewport's back. full lifts the cap on result
// lines (/verbose, ctrl+o).
func renderToolEntry(entry toolCallEntry, width int, full bool) string {
	status, style := "pending", headingStyle
	content := entry.result
	var hint string
	if entry.hasResult {
		status, style = "completed", diffAddStyle
		if !tools.ToolResultOK(content) {
			status, style = "failed", diffDelStyle
		}
		if result, ok := tools.DecodeToolResult(content); ok {
			details := result.Evidence
			if len(result.Data) > 0 {
				details = append(details, string(result.Data))
			}
			content = strings.Join(details, "\n")
			if content == "" || !result.OK {
				content = strings.TrimRight(result.Summary+"\n"+content, "\n")
			}
			hint = result.Hint
		}
	}
	width = max(width, 4)
	var b strings.Builder
	name := stripControl(entry.call.Function.Name)
	header := bodyStyle.Bold(true).Render("› "+name) + " " + style.Render("("+status+")")
	b.WriteString(lipgloss.Wrap(header, width, ""))
	writeField := func(label, value string) {
		b.WriteString("\n  " + mutedStyle.Render(label) + "\n")
		value = expandTabs(stripControl(value))
		for i, line := range strings.Split(ansi.Hardwrap(value, width-2, true), "\n") {
			if i > 0 {
				b.WriteByte('\n')
			}
			b.WriteString("  " + bodyStyle.Render(line))
		}
	}
	args := strings.TrimSpace(string(entry.call.Function.Arguments))
	if args == "" {
		args = "{}"
	}
	writeField("Arguments:", args)
	if entry.hasResult {
		// Cap source lines, not wrapped rows, so a long path keeps its tail.
		const maxLines = 12
		lines := strings.Split(strings.TrimRight(content, "\n"), "\n")
		if hidden := len(lines) - maxLines; hidden > 0 && !full {
			lines = append(lines[:maxLines], fmt.Sprintf("… %d more line%s · ctrl+o shows all", hidden, plural(hidden)))
		}
		writeField("Result:", strings.Join(lines, "\n"))
		if hint != "" {
			b.WriteString("\n" + mutedStyle.Render(ansi.Wrap(stripControl(hint), width, "")))
		}
	}
	return b.String()
}

// toolSubject is what a call acts on — the file, command or query — as one line
// of plain text, so a collapsed call still says more than its tool's name.
func toolSubject(call tools.ToolCall, width int) string {
	var args map[string]any
	if json.Unmarshal(call.Function.Arguments, &args) != nil {
		return ""
	}
	for _, key := range []string{"path", "file_path", "command", "pattern", "query", "symbol", "url", "question", "name", "task", "id"} {
		val := args[key]
		if val == nil || val == "" {
			continue
		}
		text := strings.Join(strings.Fields(stripControl(fmt.Sprint(val))), " ")
		if over := lipgloss.Width(text) - width; over > 0 && strings.HasSuffix(key, "path") {
			return "…" + ansi.TruncateLeft(text, over+1, "") // a path's useful end is its last
		}
		return ansi.Truncate(text, width, "…")
	}
	return ""
}

// renderToolRow is one collapsed call: outcome, tool, subject, and for a failure
// the reason. A run of calls used to collapse to a list of names that looked the
// same whether every one had worked or every one had failed.
func renderToolRow(entry toolCallEntry, width int) string {
	mark, style := "○", mutedStyle
	failed := entry.hasResult && !tools.ToolResultOK(entry.result)
	switch {
	case failed:
		mark, style = "✗", diffDelStyle
	case entry.hasResult:
		mark, style = "✔", diffAddStyle
	}
	name := ansi.Truncate(stripControl(entry.call.Function.Name), max(width-4, 1), "…")
	row := "  " + style.Render(mark) + " " + bodyStyle.Render(name)
	if room := width - lipgloss.Width(row) - 2; room >= 8 {
		if subject := toolSubject(entry.call, room); subject != "" {
			row += "  " + mutedStyle.Render(subject)
		}
	}
	if failed {
		reason := entry.result
		if result, ok := tools.DecodeToolResult(reason); ok {
			reason = result.Summary
		}
		reason = strings.TrimSpace(strings.TrimPrefix(strings.TrimSpace(stripControl(reason)), "error:"))
		reason, _, _ = strings.Cut(reason, "\n")
		if reason != "" {
			row += "\n" + diffDelStyle.Render("    "+ansi.Truncate(expandTabs(reason), max(width-4, 1), "…"))
		}
	}
	return row
}

// laylaMarkdownStyle returns a glamour style based on the dark theme but with
// heading prefixes ("##", "###", …) stripped and replaced with bold colored
// titles, so headings actually look like headings instead of literal hashes.
func laylaMarkdownStyle() glamourAnsi.StyleConfig {
	s := glamourStyles.DarkStyleConfig
	bold := true
	makeHeading := func(color string, prefix string) glamourAnsi.StyleBlock {
		return glamourAnsi.StyleBlock{
			StylePrimitive: glamourAnsi.StylePrimitive{
				BlockPrefix: "\n",
				BlockSuffix: "\n",
				Prefix:      prefix,
				Color:       &color,
				Bold:        &bold,
			},
		}
	}
	s.H2 = makeHeading("39", "")
	s.H3 = makeHeading("45", "")
	s.H4 = makeHeading("51", "")
	s.H5 = makeHeading("80", "")
	s.H6 = makeHeading("110", "")
	return s
}

// stripLatexMath converts $…$ and $$…$$ into Markdown inline code, skipping
// content inside fenced code blocks where the dollars might be intentional.
func stripLatexMath(s string) string {
	if !strings.Contains(s, "$") && !strings.Contains(s, "\\(") && !strings.Contains(s, "\\[") {
		return s
	}

	// Split on ``` fences and rewrite math only in the non-code segments
	// (even indices), so $…$ inside code blocks stays literal.
	segments := strings.Split(s, "```")
	for i := 0; i < len(segments); i += 2 {
		segments[i] = rewriteMath(segments[i])
	}
	return strings.Join(segments, "```")
}

// rewriteMath applies the math replacements to a single non-code segment:
// multi-line $$ … $$ and \[ … \] blocks become code blocks, inline $ … $
// and \( … \) become inline code.
func rewriteMath(s string) string {
	s = regexp.MustCompile(`(?s)\$\$(.*?)\$\$`).ReplaceAllString(s, "```latex\n$1\n```")
	s = regexp.MustCompile(`(?s)\\\[(.*?)\\\]`).ReplaceAllString(s, "```latex\n$1\n```")
	s = regexp.MustCompile(`\\\((.*?)\\\)`).ReplaceAllString(s, "`$1`")
	s = mathInlineRe.ReplaceAllString(s, "`$1`")
	return s
}

// markdownRenderer wraps a glamour renderer with its own wrap width and render
// cache. Each panel (chat, notes) owns one so their differing widths don't
// thrash a shared renderer and blow away each other's cache.
type markdownRenderer struct {
	renderer *glamour.TermRenderer
	width    int
	cache    map[string]string
}

func newMarkdownRenderer() *markdownRenderer {
	return &markdownRenderer{cache: make(map[string]string)}
}

// render renders s (with LaTeX math stripped) at the given wrap width, rebuilding
// the underlying renderer and dropping the cache only when the width changes.
// Returns "" + false on renderer error so the caller can fall back to raw text.
func (r *markdownRenderer) render(s string, wrap int, useCache bool) (string, bool) {
	if useCache {
		if cached, ok := r.cache[s]; ok {
			return cached, true
		}
	}
	if r.renderer == nil || r.width != wrap {
		tr, err := glamour.NewTermRenderer(
			glamour.WithStyles(laylaMarkdownStyle()),
			glamour.WithWordWrap(wrap),
		)
		if err != nil {
			return "", false
		}
		r.renderer = tr
		r.width = wrap
		r.cache = make(map[string]string)
	}
	out, err := r.renderer.Render(stripLatexMath(s))
	if err != nil {
		return "", false
	}
	res := strings.TrimRight(out, "\n")
	if useCache {
		r.cache[s] = res
	}
	return res, true
}

// reset drops the renderer and cache, forcing a rebuild on next render (e.g. on
// a window resize, when the style/width baseline changes).
func (r *markdownRenderer) reset() {
	r.renderer = nil
	r.cache = make(map[string]string)
}

func (m *Model) renderMarkdown(s string, useCache bool) string {
	if strings.TrimSpace(s) == "" {
		return s
	}
	width := m.viewport.Width()
	if width <= 4 {
		width = 80
	}
	// styleCitations runs on the rendered output: printable text is unchanged
	// (still greppable/copyable `path:line`), only the ANSI styling differs.
	if out, ok := m.md.render(s, width-2, useCache); ok {
		return styleCitations(out)
	}
	return styleCitations(s)
}

func (m *Model) renderNotesMarkdown(s string, width int) string {
	if strings.TrimSpace(s) == "" {
		return s
	}
	if out, ok := m.notesMd.render(s, width-2, true); ok {
		return out
	}
	return s
}

// LaTeX math notation patterns. We rewrite $…$ / $$…$$ as inline code so
// the user sees a styled span instead of literal dollar signs (glamour has no
// math renderer). Currency like "$5" doesn't match because it has no closer.
var mathInlineRe = regexp.MustCompile(`\$([^\s$](?:[^$\n]*?[^\s$])?)\$`)
