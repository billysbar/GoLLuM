package main

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	tea "github.com/charmbracelet/bubbletea"
	"github.com/charmbracelet/x/ansi"
)

func TestNotes(t *testing.T) {
	dir := t.TempDir()
	t.Setenv("XDG_DATA_HOME", dir)
	file := filepath.Join(dir, "gollum", "notes.json")
	now := time.Date(2026, 1, 20, 12, 0, 0, 0, time.UTC)

	o := newOverviewer(context.Background(), "dark")
	o.now = func() time.Time { return now }
	o.Update(tea.WindowSizeMsg{Width: 120, Height: 30})
	rows := []liveSession{{id: "a", agent: claude, state: yourTurn, detail: "said"}, {id: "b", agent: claude, state: yourTurn, detail: "other"}}
	o.Update(looked{sessions: rows})
	write := func(text string) {
		t.Helper()
		press(o, "n", "ctrl+u", text)
		checkFrame(t, o.View(), 120, 30)
		press(o, "enter")
		if o.writing.id != "" {
			t.Fatalf("still writing: %s", o.note)
		}
	}
	press(o, "n", "q?") // keys are text while writing
	if v := ansi.Strip(o.View()); !strings.Contains(v, "Note: q?▏") {
		t.Fatal(v)
	}
	press(o, "esc")
	if _, err := os.Stat(file); err == nil || o.writing.id != "" {
		t.Fatal("esc must not save")
	}
	write("waiting on Sam")
	press(o, "j")
	write("mine")
	if v := ansi.Strip(o.View()); !strings.Contains(v, "✎ waiting on Sam") || strings.Contains(v, "said") || !strings.Contains(v, "✎ mine · just now") {
		t.Fatal(v)
	}
	if st, err := os.Stat(file); err != nil || st.Mode().Perm() != 0o600 {
		t.Fatal(st, err)
	}
	write("")
	if notes, err := loadNotes(); err != nil || len(notes) != 1 || notes["a"].Text != "waiting on Sam" {
		t.Fatalf("%v, %v", notes, err)
	}

	o.rows[0].state = needsYou // what it asks matters more
	if got := o.rows[0].doing(); got != "said" {
		t.Fatal(got)
	}
	press(o, "n", strings.Repeat("long ", 80))
	if n := len([]rune(o.writing.text)); n != maxNote {
		t.Fatalf("%d characters", n)
	}
	checkFrame(t, o.View(), 120, 30)

	if err := os.WriteFile(file, []byte("{damaged"), 0o600); err != nil {
		t.Fatal(err)
	}
	press(o, "enter")
	if b, _ := os.ReadFile(file); string(b) != "{damaged" || o.writing.text == "" || !strings.Contains(o.note, "not saved") {
		t.Fatalf("a damaged file was replaced or the text lost: %s, %q, %q", b, o.writing.text, o.note)
	}
	press(o, "backspace")
	if v := ansi.Strip(o.View()); !strings.Contains(v, "Note: …") {
		t.Fatal(v)
	}
}
