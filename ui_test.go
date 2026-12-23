package main

import (
	"fmt"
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
		for typ, name := range map[tea.KeyType]string{tea.KeyEnter: "enter", tea.KeyEsc: "esc", tea.KeyTab: "tab", tea.KeyUp: "up", tea.KeyBackspace: "backspace"} {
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
	press(m, "g")
	v := ansi.Strip(m.View())
	if !strings.Contains(v, "3 tool calls") || !strings.Contains(v, "1 failed") || strings.Contains(v, "cmd-B") {
		t.Fatalf("run should be grouped:\n%s", v)
	}
	if !strings.Contains(v, "1 + new") {
		t.Fatalf("diff should be shown:\n%s", v)
	}
	press(m, "tab", "enter")
	if v = ansi.Strip(m.View()); !strings.Contains(v, "cmd-B") || strings.Contains(v, "out-B") {
		t.Fatalf("group should open, its tools stay closed:\n%s", v)
	}
	press(m, "tab", "enter")
	if v = ansi.Strip(m.View()); !strings.Contains(v, "out-A") || strings.Contains(v, "out-B") {
		t.Fatalf("one tool should open:\n%s", v)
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
