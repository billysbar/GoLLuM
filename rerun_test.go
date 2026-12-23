package main

import (
	"strings"
	"testing"
	"time"

	tea "github.com/charmbracelet/bubbletea"
	"github.com/charmbracelet/x/ansi"
)

func TestRunAgain(t *testing.T) {
	m := testModel(t)
	now := time.Now()
	var sent []string
	m.now = func() time.Time { return now }
	m.send = func(p string) error { sent = append(sent, p); return nil }
	m.Update(tea.WindowSizeMsg{Width: 120, Height: 20})
	press(m, "g")
	row := 0
	for i, e := range m.list {
		if e.turn == 1 && e.first {
			row = i - m.top + 1
		}
	}
	click := func(x, y int) {
		_, cmd := m.Update(tea.MouseMsg{X: x, Y: y, Button: tea.MouseButtonLeft, Action: tea.MouseActionPress})
		if cmd != nil {
			m.Update(cmd())
		}
	}
	double := func() {
		click(5, row)
		now = now.Add(100 * time.Millisecond)
		click(5, row)
		now = now.Add(time.Second)
	}

	double()
	if m.ask != "" || !strings.Contains(m.flash, "live") {
		t.Fatalf("a saved session cannot run prompts: ask %q flash %q", m.ask, m.flash)
	}
	m.state = "x"
	click(5, row)
	now = now.Add(time.Second)
	click(5, row)
	now = now.Add(time.Second)
	if m.ask != "" {
		t.Fatal("two slow clicks are not a double click")
	}
	double()
	if m.ask != "second needle" {
		t.Fatalf("ask = %q", m.ask)
	}
	v := m.View()
	checkFrame(t, v, 120, 20)
	line := strings.Split(ansi.Strip(v), "\n")[askButtons+1]
	at := func(s string) int { return ansi.StringWidth(line[:strings.Index(line, s)]) }

	click(at(noButton), askButtons+1)
	if m.ask != "" || len(sent) != 0 {
		t.Fatalf("No should send nothing: %q", sent)
	}
	double()
	click(at(yesButton), askButtons+1)
	if len(sent) != 1 || sent[0] != "second needle" {
		t.Fatalf("sent = %q", sent)
	}

	for _, c := range []struct {
		keys []tea.KeyType
		runs bool
	}{
		{[]tea.KeyType{tea.KeyEnter}, false},
		{[]tea.KeyType{tea.KeyLeft, tea.KeyEnter}, true},
		{[]tea.KeyType{tea.KeyEnter}, false}, // opens on No again after Yes
		{[]tea.KeyType{tea.KeyLeft, tea.KeyRight, tea.KeyEnter}, false},
		{[]tea.KeyType{tea.KeyTab, tea.KeyEnter}, true},
		{[]tea.KeyType{tea.KeyRunes}, true}, // y, whatever is highlighted
	} {
		sent = nil
		double()
		for _, k := range c.keys {
			msg := tea.KeyMsg{Type: k}
			if k == tea.KeyRunes {
				msg.Runes = []rune("y")
			}
			if _, cmd := m.Update(msg); cmd != nil {
				m.Update(cmd())
			}
		}
		if m.ask != "" || (len(sent) == 1) != c.runs {
			t.Fatalf("%v: ask = %q, sent = %q", c.keys, m.ask, sent)
		}
	}

	sent = nil
	double()
	click(5, row-2) // the prompt above
	if m.ask != "" || m.sel != 0 || len(sent) != 0 {
		t.Fatalf("clicking a prompt should close the question and choose it: ask %q sel %d sent %q", m.ask, m.sel, sent)
	}
	now = now.Add(time.Second)

	last := &m.tr.turns[len(m.tr.turns)-1]
	double()
	last.done, last.last = false, time.Now() // starts working while the question is open
	if cmd := m.key(tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune("y")}); cmd != nil || len(sent) != 0 {
		t.Fatal("must not type into a working agent")
	}
	double()
	if m.ask != "" {
		t.Fatal("must not ask while the agent is working")
	}
}
