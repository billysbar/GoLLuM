package main

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	tea "github.com/charmbracelet/bubbletea"
	"github.com/charmbracelet/x/ansi"
)

func TestPast(t *testing.T) {
	dir := liveWorld(t, "")
	now := time.Date(2026, 1, 20, 12, 0, 0, 0, time.UTC)
	project := filepath.Join(dir, ".claude", "projects", "p")
	if err := os.MkdirAll(project, 0o700); err != nil {
		t.Fatal(err)
	}
	add := func(path, text string, touched time.Duration) {
		t.Helper()
		if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
			t.Fatal(err)
		}
		appendTo(t, path, text)
		if err := os.Chtimes(path, now.Add(-touched), now.Add(-touched)); err != nil {
			t.Fatal(err)
		}
	}
	asked := func(id, entry, prompt string, ago time.Duration) {
		add(filepath.Join(project, id+".jsonl"), fmt.Sprintf(
			`{"type":"user","cwd":"/shop","entrypoint":%q,"timestamp":%q,"message":{"content":%q}}`+"\n", entry, now.Add(-ago).Format(time.RFC3339), prompt), ago)
	}
	asked("open", "cli", "still open", time.Hour)
	asked("script", "sdk-cli", "from a program", time.Hour)
	asked("empty", "cli", "<command-name>/exit</command-name>", time.Hour)
	asked("old", "cli", "long ago", 8*24*time.Hour)
	add(filepath.Join(project, "touched.jsonl"), `{"type":"user","cwd":"/shop","timestamp":"2026-01-03T10:00:00Z","message":{"content":"long ago too"}}`+"\n", time.Hour)
	asked("mine", "cli", "fix it", 3*time.Hour)
	pilot := filepath.Join(dir, "copilot", "session-state", "pilot", "events.jsonl")
	add(pilot, strings.ReplaceAll(copilotAsked+copilotAnswered+copilotFinished, "2026-01-02T10", "2026-01-20T10"), 0)
	if _, err := saveNote("mine", "ask Sam", now); err != nil {
		t.Fatal(err)
	}

	var f pastFinder
	open := map[string]bool{"open": true}
	got := names(f.find(context.Background(), open, now))
	if want := "3 publish it: It is out.\n3 fix it: fix it"; got != want {
		t.Fatalf("got:\n%s", got)
	}
	asked("mine", "cli", "and this", time.Minute)
	rows := f.find(context.Background(), open, now)
	if rows[0].id != "mine" || rows[0].turn.prompt != "and this" || rows[0].note.Text != "ask Sam" || rows[0].where.name != "shop" || rows[1].agent != copilot {
		t.Fatalf("%+v", rows)
	}
	for i := range maxPast + 3 {
		asked(fmt.Sprint("more", i), "cli", "x", time.Hour)
	}
	if n := len(f.find(context.Background(), open, now)); n != maxPast {
		t.Fatalf("%d sessions", n)
	}
	s := liveSession{id: "a'b", home: "/it's", agent: claude}
	if got, want := s.resumeCommand("gollum"), `cd '/it'\''s' && gollum claude --resume='a'\''b'`; got != want {
		t.Fatal(got)
	}
}

func TestPastScreen(t *testing.T) {
	t.Setenv("XDG_DATA_HOME", t.TempDir())
	o := newOverviewer(context.Background(), "dark")
	o.Update(tea.WindowSizeMsg{Width: 120, Height: 30})
	here := place{name: "api", branch: "main", top: "/api"}
	live := liveSession{id: "live", name: "live one", agent: claude, state: yourTurn, where: here}
	gone := liveSession{id: "gone", name: "closed one", agent: copilot, state: closed, where: here, home: "/nowhere/at/all"}
	_, cmd := o.Update(looked{sessions: []liveSession{live}})
	if cmd == nil || o.findPast() != nil {
		t.Fatal("it should look for closed sessions once at the start")
	}
	o.Update(foundPast{[]liveSession{gone, live}}) // the second has been opened since
	v := ansi.Strip(o.View())
	if !strings.Contains(v, "Open sessions (1)") || !strings.Contains(v, "Recently closed (1)") || strings.Contains(v, "Also open") {
		t.Fatal(v)
	}
	if _, cmd := o.Update(looked{sessions: []liveSession{live}}); cmd != nil {
		t.Fatal("nothing has been opened or closed")
	}
	press(o, "j", "n", "later", "enter")
	o.Update(looked{sessions: []liveSession{live}})
	if v := ansi.Strip(o.View()); !strings.Contains(v, "✎ later") || !strings.Contains(v, "enter resume it here") {
		t.Fatal(v)
	}
	if cmd := o.enter(); cmd != nil || !strings.Contains(o.note, "its folder is gone") {
		t.Fatalf("%q", o.note)
	}
	checkFrame(t, o.View(), 120, 30)
	if _, cmd := o.Update(looked{}); cmd == nil {
		t.Fatal("a session was closed, so it should look again")
	}
}
