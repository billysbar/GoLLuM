package main

import (
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	tea "github.com/charmbracelet/bubbletea"
	"github.com/charmbracelet/x/ansi"
)

func testModel(t *testing.T) *model {
	t.Helper()
	t.Setenv("XDG_DATA_HOME", t.TempDir())
	at := time.Date(2026, 1, 1, 10, 0, 0, 0, time.Local)
	tool := func(name string, failed bool) item {
		return item{kind: itemTool, tool: name, text: "cmd-" + name, result: "out-" + name, done: true, failed: failed}
	}
	tr := transcript{turns: []turn{
		{prompt: "first 日本語 " + strings.Repeat("wide ", 40), at: at, last: at, done: true, took: time.Minute, items: []item{
			{kind: itemText, text: "hello\n\n```go\nfmt.Println(\"" + strings.Repeat("x", 300) + "\")\n```"},
			tool("A", false), tool("B", true), tool("C", false),
			{kind: itemTool, tool: "Edit", text: "f.go", done: true, diff: []diffLine{{1, '-', "old"}, {1, '+', "new"}}},
		}},
		{prompt: "second needle", at: at.AddDate(0, 0, 1), last: at, items: []item{{kind: itemUser, text: "nested"}}},
	}}
	for i := range 40 {
		tr.turns = append(tr.turns, turn{prompt: fmt.Sprint("filler ", i), at: at.AddDate(0, 0, 2), done: true})
	}
	return newModel(tr, "dark")
}

func press(m tea.Model, keys ...string) {
	for _, k := range keys {
		msg := tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune(k)}
		for typ, name := range map[tea.KeyType]string{tea.KeyEnter: "enter", tea.KeyEsc: "esc", tea.KeyTab: "tab", tea.KeyUp: "up", tea.KeyBackspace: "backspace", tea.KeyCtrlU: "ctrl+u"} {
			if k == name {
				msg = tea.KeyMsg{Type: typ}
			}
		}
		m.Update(msg)
	}
}

func checkFrame(t *testing.T, view string, w, h int) {
	t.Helper()
	lines := strings.Split(view, "\n")
	if len(lines) != h {
		t.Errorf("%dx%d: %d lines", w, h, len(lines))
	}
	for i, l := range lines {
		if got := ansi.StringWidth(l); got != w {
			t.Errorf("%dx%d line %d is %d wide: %q", w, h, i, got, ansi.Strip(l))
			return
		}
	}
}

func TestFrameAlwaysFits(t *testing.T) {
	m := testModel(t)
	for _, size := range [][2]int{{54, 4}, {60, 8}, {100, 20}, {200, 60}} {
		m.Update(tea.WindowSizeMsg{Width: size[0], Height: size[1]})
		for _, keys := range [][]string{{"G"}, {"g"}, {"t"}, {"tab"}, {"t"}, {"/", "needle"}, {"esc"}, {"h"}} {
			press(m, keys...)
			checkFrame(t, m.View(), size[0], size[1])
		}
	}
	m.Update(tea.WindowSizeMsg{Width: 10, Height: 2})
	_ = m.View()
}

func TestSelectionStaysVisible(t *testing.T) {
	m := testModel(t)
	m.Update(tea.WindowSizeMsg{Width: 100, Height: 11})
	for range len(m.tr.turns) + 3 {
		press(m, "k")
		if v := ansi.Strip(strings.Join(m.listLines(40), "\n")); !strings.Contains(v, "▌") {
			t.Fatalf("selection %d not visible:\n%s", m.sel, v)
		}
	}
	if m.sel != 0 {
		t.Fatalf("sel = %d", m.sel)
	}
}

func TestFolding(t *testing.T) {
	m := testModel(t)
	m.Update(tea.WindowSizeMsg{Width: 120, Height: 60})
	press(m, "g", "t")
	v := ansi.Strip(m.View())
	if !strings.Contains(v, "3 tool calls") || !strings.Contains(v, "1 failed") || strings.Contains(v, "cmd-B") {
		t.Fatalf("run should be grouped:\n%s", v)
	}
	if !strings.Contains(v, "1 + new") {
		t.Fatalf("diff should be shown:\n%s", v)
	}
	press(m, "tab", "tab", "enter")
	if v = ansi.Strip(m.View()); !strings.Contains(v, "cmd-B") || strings.Contains(v, "out-B") {
		t.Fatalf("group should open, its tools stay closed:\n%s", v)
	}
	press(m, "tab", "enter")
	if v = ansi.Strip(m.View()); !strings.Contains(v, "out-A") || strings.Contains(v, "out-B") {
		t.Fatalf("one tool should open:\n%s", v)
	}
}

func TestSteps(t *testing.T) {
	m := testModel(t)
	first := &m.tr.turns[0]
	first.items = append(first.items, item{kind: itemText, text: "all fixed"})
	m.Update(tea.WindowSizeMsg{Width: 140, Height: 60})
	press(m, "g")
	view := func() string { return ansi.Strip(m.View()) }
	reply := view()
	if !strings.Contains(reply, "▸ Steps 4 tools · 1 file edited  +1 -1  1 failed") ||
		strings.Contains(reply, "3 tool calls") || strings.Contains(reply, "+ new") {
		t.Fatalf("tools should be one line:\n%s", reply)
	}
	if a, b, c := strings.Index(reply, "hello"), strings.Index(reply, "── Answer"), strings.Index(reply, "all fixed"); a < 0 || b < a || c < b {
		t.Fatalf("the closing part should be marked:\n%s", reply)
	}
	press(m, "tab", "enter")
	if v := view(); !strings.Contains(v, "▾ Steps") || !strings.Contains(v, "3 tool calls") || strings.Contains(v, "out-B") {
		t.Fatalf("steps should open on their own:\n%s", v)
	}
	press(m, "t") // this turn already shows its steps
	if v := view(); !strings.Contains(v, "out-B") {
		t.Fatalf("t should open everything:\n%s", v)
	}
	press(m, "tab", "tab", "t")
	if v := view(); !strings.Contains(v, "▸ Steps") || strings.Contains(v, "3 tool calls") {
		t.Fatalf("t should return to the reply:\n%s", v)
	}
	if m.r.picked {
		t.Error("something folded away is still picked")
	}

	first.done, first.items[2].done = false, false
	m.render(false)
	if v := view(); !strings.Contains(v, "4 tools · B cmd-B  running") || strings.Contains(v, "Answer") {
		t.Fatalf("the current tool should show while working:\n%s", v)
	}
}

func TestFilterOpensTool(t *testing.T) {
	m := testModel(t)
	m.Update(tea.WindowSizeMsg{Width: 140, Height: 60})
	press(m, "/", "out-B")
	if v := ansi.Strip(m.View()); !strings.Contains(v, "│ out-B") || strings.Contains(v, "│ out-A") {
		t.Fatalf("only the match should open:\n%s", v)
	}
	press(m, "esc")
	if v := ansi.Strip(m.View()); !strings.Contains(v, "▸ Steps") {
		t.Fatalf("it should close again:\n%s", v)
	}
	press(m, "/", "cmd-B", "enter", "tab")
	m.r.toggle(stepsKey(0))
	m.render(false)
	if v := ansi.Strip(m.View()); !strings.Contains(v, "▸ Steps") {
		t.Fatalf("steps opened by a match should still close by hand:\n%s", v)
	}
}

func TestFilter(t *testing.T) {
	m := testModel(t)
	m.Update(tea.WindowSizeMsg{Width: 120, Height: 30})
	press(m, "/", "out-B", "enter")
	if len(m.match) != 1 || m.sel != 0 {
		t.Fatalf("match = %v sel = %d", m.match, m.sel)
	}
	press(m, "esc")
	if len(m.match) != len(m.tr.turns) || m.sel != 0 {
		t.Fatalf("after clearing: %d matches, sel %d", len(m.match), m.sel)
	}
	press(m, "/", "zzz")
	if v := ansi.Strip(m.View()); !strings.Contains(v, "No prompt or output") {
		t.Fatal(v)
	}
}

func TestRunning(t *testing.T) {
	m := testModel(t)
	last := len(m.tr.turns) - 1
	tn := &m.tr.turns[last]
	tn.done, tn.last = false, time.Now()
	if m.running(last) {
		t.Error("a saved session is never running")
	}
	m.state = "x"
	if !m.running(last) {
		t.Error("unfinished live prompt should be running")
	}
	m.started = time.Now().Add(time.Second)
	if m.running(last) {
		t.Error("a prompt left over from before a resume is not running")
	}
}

func TestCtrlC(t *testing.T) {
	m := testModel(t)
	now, left := time.Now(), 0
	m.now = func() time.Time { return now }
	m.leave = func() tea.Msg { left++; return nil }
	ctrlC := func() tea.Cmd { return m.key(tea.KeyMsg{Type: tea.KeyCtrlC}) }
	if cmd := ctrlC(); cmd == nil || cmd() != tea.Quit() {
		t.Fatal("a saved session should close at once")
	}
	m.state, m.typing = "x", true // works while filtering too
	if ctrlC() != nil || !strings.Contains(m.flash, "again") {
		t.Fatalf("first press should only warn, flash %q", m.flash)
	}
	now = now.Add(leaveWithin + time.Second)
	if ctrlC() != nil {
		t.Fatal("a late second press should warn again")
	}
	now = now.Add(time.Second)
	cmd := ctrlC()
	if cmd == nil {
		t.Fatal("second press should exit")
	}
	if cmd(); left != 1 {
		t.Fatal("exit was not called")
	}
}

func TestHintWithoutFocus(t *testing.T) {
	m := testModel(t)
	m.Update(tea.WindowSizeMsg{Width: 120, Height: 30})
	m.Update(tea.BlurMsg{})
	if v := ansi.Strip(m.View()); strings.Contains(v, "y copy") {
		t.Fatalf("a saved session has no switch key to offer:\n%s", v)
	}
	m.switchKey = "M-h"
	if v := ansi.Strip(m.View()); !strings.Contains(v, "M-h or click here · then y copy prompt + reply · c copy code block") {
		t.Fatalf("unfocused live pane should say how to reach the copy keys:\n%s", v)
	}
	m.Update(tea.FocusMsg{})
	if v := ansi.Strip(m.View()); strings.Contains(v, "click here") || !strings.Contains(v, "y copy prompt + reply · c copy code block") {
		t.Fatalf("focused pane should show its own keys:\n%s", v)
	}
	m.Update(tea.WindowSizeMsg{Width: minListW + minOutW, Height: 30})
	if v := ansi.Strip(m.View()); !strings.Contains(v, "y copy") {
		t.Fatalf("copy keys should survive a narrow pane:\n%s", v)
	}
}

func TestWelcome(t *testing.T) {
	var c config
	c.Keys.Switch, c.Keys.Hide, c.Keys.Shrink, c.Keys.Grow, c.Keys.Live = "M-h", "F4", "M-j", "M-k", "F7"
	if s := ansi.Strip(welcome(c, true)); !strings.Contains(s, "M-h  come here") || !strings.Contains(s, "M-j M-k  shrink or grow") || !strings.Contains(s, "Hold Fn") {
		t.Fatal(s)
	}
	if s := welcome(c, false); strings.Contains(s, "Hold Fn") {
		t.Fatal("only a Mac needs Fn")
	}
	c.Keys.Hide, c.Keys.Live = "M-x", "M-l"
	if s := welcome(c, true); strings.Contains(s, "Hold Fn") {
		t.Fatal("no function keys are used")
	}
	m := newModel(transcript{}, "dark")
	// All of it fits in the smallest window that starts with the history open: without its
	// status bar, the agent's share and the line between them.
	c.Keys.Shrink, c.Keys.Grow, c.Keys.Switch, c.Keys.Live = "F5", "F6", "F2", "F7"
	m.state, m.welcome = "x", welcome(c, true)
	h := minBoth - 1
	h -= h*m.size.AgentPct/100 + 1
	for _, w := range []int{80, 120} {
		m.Update(tea.WindowSizeMsg{Width: w, Height: h})
		if v := ansi.Strip(m.View()); !strings.Contains(v, "Your prompts and") || !strings.Contains(v, "Hold Fn") {
			t.Fatalf("cut off at %d by %d:\n%s", w, h, v)
		}
	}
	m.welcome = welcome(c, false)
	for _, size := range [][2]int{{120, 14}, {minListW + minOutW, 6}} {
		m.Update(tea.WindowSizeMsg{Width: size[0], Height: size[1]})
		checkFrame(t, m.View(), size[0], size[1])
		if v := ansi.Strip(m.View()); !strings.Contains(v, "Your prompts and") {
			t.Fatalf("%v:\n%s", size, v)
		}
	}
	m.tr.addAll([]byte(`{"type":"user","timestamp":"2026-01-02T10:00:00Z","message":{"content":"fix it"}}`))
	m.render(true)
	if v := ansi.Strip(m.View()); strings.Contains(v, "Your prompts and") || !strings.Contains(v, "fix it") {
		t.Fatalf("it should go away at the first prompt:\n%s", v)
	}
}

func TestSavesOnlyDraggedHeights(t *testing.T) {
	t.Setenv("XDG_DATA_HOME", t.TempDir())
	m := newModel(transcript{}, "dark")
	for _, tc := range []struct {
		name, state string // zoomed, active, panes, this pane's height, the window's
		want        int
	}{
		{"started", "0 0 2 17 50", 65},
		{"window grew", "0 0 2 42 100", 65},
		{"told of it again", "0 0 2 42 100", 65},
		{"dragged", "0 0 2 59 100", 40},
		{"history closed", "1 0 2 59 100", 40},
		{"window shrank meanwhile", "1 0 2 34 50", 40},
		{"history opened", "0 0 2 34 50", 40},
		{"history zoomed", "1 1 2 50 50", 40},
		{"and back", "0 0 2 34 50", 40},
		{"dragged again", "0 0 2 19 50", 60},
		{"agent gone", "0 0 1 50 50", 60},
		{"no answer", "", 60},
	} {
		before := m.size.AgentPct
		if moved := m.sawHeight(tc.state); moved != (tc.want != before) {
			t.Errorf("%s: moved = %v", tc.name, moved)
		}
		if got := loadLayout().AgentPct; got != tc.want {
			t.Errorf("%s: saved %d, want %d", tc.name, got, tc.want)
		}
	}
	// Another window's size is left alone when this one only gets its own share back.
	if err := (layout{AgentPct: 30, ListPct: 33}).save(); err != nil {
		t.Fatal(err)
	}
	m.sawHeight("0 0 2 40 100")
	m.sawHeight("0 0 2 39 100")
	if got := loadLayout().AgentPct; got != 30 {
		t.Errorf("another window's size became %d", got)
	}
}

func TestCopyIncludesPrompt(t *testing.T) {
	reply := []item{{kind: itemText, text: "one"}, {kind: itemTool, text: "ls"}, {kind: itemText, text: "two"}}
	for _, c := range []struct {
		turn turn
		want string
	}{
		{turn{prompt: "why?\nsay", items: reply}, "> why?\n> say\n\none\n\ntwo"},
		{turn{prompt: noPrompt, items: reply}, "one\n\ntwo"},
		{turn{prompt: "why?", items: reply[1:2]}, ""},
	} {
		if got := exchange(&c.turn); got != c.want {
			t.Errorf("got %q, want %q", got, c.want)
		}
	}
}

func TestHelp(t *testing.T) {
	m := testModel(t)
	m.Update(tea.WindowSizeMsg{Width: 100, Height: 20})
	press(m, "?")
	if v := ansi.Strip(m.View()); !strings.Contains(v, "copy the prompt and its reply") {
		t.Fatal(v)
	}
	checkFrame(t, m.View(), 100, 20)
	was := m.sel
	press(m, "up")
	if m.help || m.sel != was {
		t.Fatal("a key should only close the list")
	}
	press(m, "/", "?")
	if m.help || m.filter != "?" {
		t.Fatal("? should be typed into the filter")
	}
}

func TestBrowseHelp(t *testing.T) {
	b := testBrowser(t, session{"/w", "one", "r", time.Now()})
	b.start()
	b.Update(tea.WindowSizeMsg{Width: 100, Height: 20})
	press(b, "?")
	checkFrame(t, b.View(), 100, 20)
	press(b, "q") // closes the list, not the browser
	if b.help {
		t.Fatal("still open")
	}
	press(b, "enter", "?", "esc")
	if b.open == nil || b.open.help {
		t.Fatal("esc should close the list and stay in the session")
	}
}

// An agent may rewrite its file while it is on screen, which starts the session over.
func TestFileRewrittenWhileOpen(t *testing.T) {
	const before = `{"type":"user","message":{"content":"one"}}
{"type":"user","message":{"content":"two"}}
{"type":"user","message":{"content":"three"}}
`
	for _, after := range []string{"", "{}\n", `{"type":`, `{"type":"user","message":{"content":"new"}}` + "\n"} {
		m := testModel(t)
		path := filepath.Join(t.TempDir(), "s.jsonl")
		appendTo(t, path, before)
		m.tr, m.state = transcript{path: path}, filepath.Join(t.TempDir(), "session")
		appendTo(t, m.state, path)
		m.send = func(string) error { t.Fatal("ran a prompt that is gone"); return nil }
		m.Update(tea.WindowSizeMsg{Width: 120, Height: 20})
		m.refresh()
		press(m, "r")
		if len(m.tr.turns) != 3 || m.ask != "three" {
			t.Fatalf("%d prompts, ask %q, flash %q", len(m.tr.turns), m.ask, m.flash)
		}
		if err := os.WriteFile(path, []byte(after), 0o600); err != nil {
			t.Fatal(err)
		}
		m.refresh()
		if v := ansi.Strip(m.View()); m.ask != "" || strings.Contains(v, "three") {
			t.Fatalf("%q: ask %q\n%s", after, m.ask, v)
		}
		press(m, "r", "y", "c", "k", "enter")
		checkFrame(t, m.View(), 120, 20)
		m.ask = "three"
		if cmd := m.answerRerun(true); cmd != nil && len(m.tr.turns) == 0 {
			t.Fatalf("%q: ran a prompt that is gone", after)
		}
	}
}
