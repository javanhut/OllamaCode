package tui

import (
	"encoding/json"
	"fmt"
	"strings"
	"testing"

	tea "charm.land/bubbletea/v2"
	"charm.land/lipgloss/v2"
	"github.com/charmbracelet/x/ansi"
	"github.com/javanhut/ollama_code/api"
	"github.com/javanhut/ollama_code/tools"
)

func sized(t *testing.T, w, h int) *Model {
	t.Helper()
	mm, _ := New().Update(tea.WindowSizeMsg{Width: w, Height: h})
	m := mm.(*Model)
	m.state = stateChat
	return m
}

func call(name, args string) tools.ToolCall {
	return tools.ToolCall{Function: tools.ToolCallFunction{Name: name, Arguments: json.RawMessage(args)}}
}

// flat drops all whitespace, so a check for content doesn't depend on where
// it wrapped.
func flat(s string) string { return strings.Join(strings.Fields(ansi.Strip(s)), "") }

// assertFits checks a box against the terminal it is drawn on.
func assertFits(t *testing.T, name, box string, w, h int) {
	t.Helper()
	if bw, bh := lipgloss.Width(box), lipgloss.Height(box); bw > w || bh > h {
		t.Errorf("%s at %dx%d: box is %dx%d\n%s", name, w, h, bw, bh, ansi.Strip(box))
	}
}

// Every modal fits the screen and keeps its way out visible. They used to be
// clipped from the bottom, where the key hints are.
func TestModalsFitAndKeepTheirKeys(t *testing.T) {
	scenes := []struct {
		name, key string
		draw      func(m *Model) string
	}{
		{"settings", "save & test", func(m *Model) string {
			m.statusMsg, m.statusErr = strings.Repeat("connection refused ", 6), true
			return m.settingsModal()
		}},
		{"picker", "chat", func(m *Model) string {
			for i := range 20 {
				m.models = append(m.models, fmt.Sprintf("model-%d:30b", i))
			}
			m.picker = 13
			return m.pickerModal()
		}},
		{"question", "own answer", func(m *Model) string {
			m.question = tools.AskUserQuestion{Question: strings.Repeat("a long question ", 40), Options: []string{"first", "second"}}
			m.questionCursor = 1
			return m.questionModal()
		}},
		{"permission", "deny", func(m *Model) string {
			m.pending = &pendingBatch{calls: []tools.ToolCall{call("run_shell", `{"command":"`+strings.Repeat("echo hello && ", 40)+`true"}`)}}
			return m.permissionModal()
		}},
		{"loop guard", "stop turn", (*Model).loopGuardModal},
		{"route", "stay local", (*Model).routeConfirmModal},
		{"notes", "close", func(m *Model) string {
			m.notes.set(strings.Repeat("a note\n", 60))
			return m.notesModal()
		}},
		{"jobs", "close", (*Model).jobsModal},
		{"stats", "close", func(m *Model) string {
			m.turnRecords = map[int]turnRecord{0: {total: 1e9}}
			return m.statsModal()
		}},
	}
	for _, size := range [][2]int{{30, 12}, {44, 12}, {80, 12}, {44, 20}, {80, 24}, {160, 50}} {
		for _, s := range scenes {
			box := s.draw(sized(t, size[0], size[1]))
			assertFits(t, s.name, box, size[0], size[1])
			if !strings.Contains(flat(box), flat(s.key)) {
				t.Errorf("%s at %v lost its %q key:\n%s", s.name, size, s.key, ansi.Strip(box))
			}
		}
	}
}

// The highlighted row stays in view however far down a squeezed list it is.
func TestModalKeepsTheCursorInView(t *testing.T) {
	m := sized(t, 44, 12)
	m.question = tools.AskUserQuestion{Question: strings.Repeat("why ", 60), Options: []string{"alpha", "bravo", "charlie", "delta", "echo"}}
	for i, want := range append(m.question.Options, "Type a different") {
		m.questionCursor = i
		if box := ansi.Strip(m.questionModal()); !strings.Contains(box, want) {
			t.Errorf("cursor %d: %q scrolled out of view:\n%s", i, want, box)
		}
	}
}

func TestWindowRows(t *testing.T) {
	rows := strings.Split("a b c d e f g h i j k l", " ")
	for size := 1; size <= len(rows); size++ {
		for from := range rows {
			got := windowRows(rows, from, from+1, size)
			if len(got) != size {
				t.Fatalf("size %d, focus %d: got %d rows", size, from, len(got))
			}
			if !strings.Contains(ansi.Strip(strings.Join(got, "|")+"|"), rows[from]+"|") {
				t.Fatalf("size %d: focus %q missing from %q", size, rows[from], got)
			}
		}
	}
}

// Nothing about a call may be approved unseen: the whole command is either on
// screen or reachable by scrolling, without answering the prompt.
func TestPermissionShowsTheWholeCommand(t *testing.T) {
	m := sized(t, 80, 14)
	cmd := strings.Repeat("echo step && ", 60) + "rm -rf build_output_tail"
	m.pending = &pendingBatch{calls: []tools.ToolCall{call("run_shell", `{"command":"`+cmd+`"}`)}}
	m.promptState(statePermission)
	if strings.Contains(ansi.Strip(m.permissionModal()), "build_output_tail") {
		t.Fatal("command was meant to overflow the first screen")
	}
	before := m.permissionModal()
	m = press(t, m, tea.KeyDown, 0)
	if m.permissionModal() == before {
		t.Error("the first ↓ did not scroll")
	}
	for range 60 {
		m = press(t, m, tea.KeyDown, 0)
		m.permissionModal()
	}
	if m.state != statePermission || !strings.Contains(ansi.Strip(m.permissionModal()), "build_output_tail") {
		t.Errorf("end of the command unreachable:\n%s", ansi.Strip(m.permissionModal()))
	}
	atEnd := m.modalTop
	m = press(t, m, tea.KeyUp, 0)
	if m.permissionModal(); m.modalTop != atEnd-1 {
		t.Errorf("offset ran past the end: %d, then %d after ↑", atEnd, m.modalTop)
	}
	m.state = stateChat
	if m.promptState(statePermission); m.modalTop != 0 {
		t.Error("the next prompt opened already scrolled")
	}
}

// Arguments come from the model, so they must not be able to repaint the prompt.
func TestPermissionStripsControlSequences(t *testing.T) {
	m := sized(t, 80, 24)
	m.pending = &pendingBatch{
		calls:   []tools.ToolCall{call("run_shell", `{"command":"visible\u001b[2K\u001b[1A\u009b2Khidden\r"}`)},
		preview: "pre\x1b[2Kview",
	}
	box := m.permissionModal()
	for _, bad := range []string{"\x1b[2K", "\x1b[1A", "\u009b", "\r"} {
		if strings.Contains(box, bad) {
			t.Errorf("control sequence %q reached the prompt", bad)
		}
	}
	if !strings.Contains(ansi.Strip(box), "preview") {
		t.Error("preview text lost")
	}
}

// Tabs measure as zero columns but draw as several, so a tabbed line has to be
// expanded before it is fitted — and then wrapped, not cut.
func TestDiffWrapsTabbedLines(t *testing.T) {
	diff := "--- a.go\n+++ a.go\n@@ -1,1 +1,1 @@\n-\t\told := compute(firstArgument, secondArgument) // trailing words\n+\t\tshort()"
	for _, width := range []int{24, 40, 80} {
		out := ansi.Strip(colorizeDiff(diff, width))
		if strings.Contains(out, "\t") {
			t.Errorf("width %d: tab survived", width)
		}
		for line := range strings.SplitSeq(out, "\n") {
			if w := lipgloss.Width(line); w > width {
				t.Errorf("width %d: row is %d wide: %q", width, w, line)
			}
		}
		if !strings.Contains(flat(out), "secondArgument)//trailingwords") {
			t.Errorf("width %d: text lost:\n%s", width, out)
		}
	}
	long := colorizeDiff("+"+strings.Repeat("x", 5000), 40)
	if rows := lipgloss.Height(long); rows > 12 || !strings.Contains(long, "…") {
		t.Errorf("minified line took %d rows, want at most 12 ending in …", rows)
	}
}

func failedBatchHistory() []api.Message {
	return []api.Message{
		{Role: "assistant", ToolCalls: []tools.ToolCall{
			call("read_file", `{"path":"tui/view.go"}`), call("run_shell", `{"command":"go test ./tui"}`)}},
		{Role: "tool", ToolName: "read_file", Content: "package tui"},
		{Role: "tool", ToolName: "run_shell", Content: `{"ok":false,"summary":"exit status 1"}`},
	}
}

// Collapsed calls still say what each one touched and which failed, and why.
func TestCollapsedToolsShowSubjectAndFailure(t *testing.T) {
	m := sized(t, 100, 30)
	m.history = failedBatchHistory()
	m.refreshTranscript()
	out := ansi.Strip(m.transcript.String())
	for _, want := range []string{"2 tool calls · 1 failed", "✔ read_file  tui/view.go", "✗ run_shell  go test ./tui", "exit status 1"} {
		if !strings.Contains(out, want) {
			t.Errorf("missing %q:\n%s", want, out)
		}
	}
}

// A long run folds its early successes, never a failure or a change.
func TestCollapsedToolsFoldLongRuns(t *testing.T) {
	m := sized(t, 100, 40)
	var calls []tools.ToolCall
	var results []api.Message
	for i := range 20 {
		calls = append(calls, call("read_file", fmt.Sprintf(`{"path":"f%02d.go"}`, i)))
		content := "ok"
		if i == 3 {
			content = "error: no such file"
		}
		results = append(results, api.Message{Role: "tool", ToolName: "read_file", Content: content})
	}
	m.history = append([]api.Message{{Role: "assistant", ToolCalls: calls}}, results...)
	m.refreshTranscript()
	out := ansi.Strip(m.transcript.String())
	for _, want := range []string{"3 more completed", "f03.go", "no such file", "8 more completed", "f12.go", "f19.go"} {
		if !strings.Contains(out, want) {
			t.Errorf("missing %q:\n%s", want, out)
		}
	}
	if strings.Contains(out, "f05.go") {
		t.Error("early success was not folded")
	}
}

// Each call reports as it finishes, not when the slowest one in its batch does.
func TestToolRowsUpdateDuringABatch(t *testing.T) {
	m := sized(t, 100, 30)
	m.history = failedBatchHistory()[:1]
	calls := m.history[0].ToolCalls
	m.pending = &pendingBatch{calls: calls, results: make([]api.Message, 2), started: make([]bool, 2)}
	m.streaming = true
	m.refreshTranscript()
	if out := ansi.Strip(m.transcript.String()); !strings.Contains(out, "○ read_file") {
		t.Fatalf("call not shown as pending:\n%s", out)
	}
	m.pending.results[0] = api.Message{Role: "tool", ToolName: "read_file", Content: "package tui"}
	m.pending.done = 1
	m.refreshTranscript()
	out := ansi.Strip(m.transcript.String())
	if !strings.Contains(out, "✔ read_file") || !strings.Contains(out, "○ run_shell") {
		t.Fatalf("finished call not marked while the batch runs:\n%s", out)
	}
}

// The harness can put an advisory between a batch and its results. The calls
// used to read "(pending)" from then on.
func TestToolResultFoundBehindAnAdvisory(t *testing.T) {
	m := sized(t, 100, 30)
	h := failedBatchHistory()
	m.history = []api.Message{h[0], advisory("[REPEATING YOURSELF]")}
	m.refreshTranscript() // caches the turn while its calls have no results
	m.history = append(m.history, h[1], h[2])
	m.refreshTranscript()
	out := ansi.Strip(m.transcript.String())
	if strings.Contains(out, "○") || !strings.Contains(out, "✔ read_file") || !strings.Contains(out, "✗ run_shell") {
		t.Errorf("results not matched to their calls:\n%s", out)
	}
}

// A call that was interrupted must not claim a later reply's result.
func TestInterruptedToolStaysPending(t *testing.T) {
	m := sized(t, 100, 30)
	h := failedBatchHistory()
	m.history = append([]api.Message{h[0], {Role: "user", Content: "again"}}, h...)
	turn, _ := m.collectAssistantTurn(0)
	for _, seg := range turn.segments {
		if seg.tool != nil && seg.tool.hasResult {
			t.Errorf("%s took a result from the next turn", seg.tool.call.Function.Name)
		}
	}
}

// ctrl+o and /verbose lift the cap on expanded results.
func TestVerboseShowsFullToolResults(t *testing.T) {
	m := sized(t, 100, 30)
	m.cfg.Verbose, m.expandTools = false, true
	m.history = []api.Message{
		{Role: "assistant", ToolCalls: []tools.ToolCall{call("run_shell", `{"command":"seq"}`)}},
		{Role: "tool", ToolName: "run_shell", Content: strings.Repeat("row\n", 30) + "last line"},
	}
	m.refreshTranscript()
	if out := ansi.Strip(m.transcript.String()); strings.Contains(out, "last line") || !strings.Contains(out, "19 more lines · ctrl+o") {
		t.Fatalf("capped result should say how much is hidden:\n%s", out)
	}
	m = press(t, m, 'o', tea.ModCtrl)
	if out := ansi.Strip(m.transcript.String()); !strings.Contains(out, "last line") {
		t.Fatalf("ctrl+o did not show the full result:\n%s", out)
	}
}

func TestErrorWrapsWords(t *testing.T) {
	m := sized(t, 44, 20)
	m.lastError = "ollama: connection refused at http://localhost:11434/api/chat; is the daemon running?"
	m.refreshTranscript()
	out := ansi.Strip(m.transcript.String())
	for _, word := range []string{"connection", "http://localhost:11434/api/chat;", "running?"} {
		if !strings.Contains(out, word) {
			t.Errorf("%q was split:\n%s", word, out)
		}
	}
}

// The welcome panel fits the transcript pane, whether or not the sidebar has
// taken its share of the terminal.
func TestWelcomePanelFitsItsPane(t *testing.T) {
	for _, size := range [][2]int{{30, 20}, {44, 20}, {59, 24}, {80, 24}, {120, 34}, {200, 60}} {
		m := sized(t, size[0], size[1])
		on := true
		m.cfg.Welcome = &on
		panel := m.welcomePanel()
		if w := lipgloss.Width(panel); w > m.viewport.Width() {
			t.Errorf("%v: panel is %d wide in a %d pane", size, w, m.viewport.Width())
		}
		if size[0] >= 80 && !strings.Contains(ansi.Strip(panel), "keeping.") {
			t.Errorf("%v: greeting lost", size)
		}
	}
}

// Whatever sits above or in the input, the frame is never taller than the
// terminal: the overflow used to push the input itself off the screen.
func TestInputAlwaysOnScreen(t *testing.T) {
	for _, size := range [][2]int{{24, 8}, {40, 12}, {59, 12}, {80, 8}, {80, 24}} {
		m := typeKeys(t, sized(t, size[0], size[1]), "/")
		assertFits(t, "slash menu", m.viewChat(), size[0], size[1])
		if !strings.Contains(ansi.Strip(m.slashSuggestionsView()), "/quit") {
			t.Errorf("%v: menu shows no commands", size)
		}

		m = sized(t, size[0], size[1])
		m.Update(tea.PasteMsg{Content: strings.Repeat("line\n", 40) + "end"})
		assertFits(t, "long draft", m.viewChat(), size[0], size[1])
		if got := strings.Count(m.input.Value(), "\n"); got != 40 {
			t.Errorf("%v: draft kept %d of 40 newlines", size, got)
		}
	}
}

func TestSidebarGauges(t *testing.T) {
	m := sized(t, 120, 34)
	m.totalTokens, m.contextLimit = 8000, 32000
	m.todos.set([]todoItem{
		{Content: "done", Status: todoCompleted},
		{Content: "a step whose text is too long for one row of it", Status: todoInProgress},
	})
	out := ansi.Strip(m.sidebarView(30))
	for _, want := range []string{"25%", "50%", "row of it"} {
		if !strings.Contains(out, want) {
			t.Errorf("sidebar missing %q:\n%s", want, out)
		}
	}
	m.contextLimit = 0 // unknown limit: no gauge, and no division by zero
	if strings.Contains(ansi.Strip(m.sidebarView(30)), "NaN") {
		t.Error("gauge drawn without a limit")
	}
}
