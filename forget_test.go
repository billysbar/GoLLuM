package main

import (
	"bytes"
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	tea "github.com/charmbracelet/bubbletea"
	"github.com/charmbracelet/x/ansi"
)

func forgetWorld(t *testing.T) (st *store, file string, sync func() syncStats) {
	t.Helper()
	dir := t.TempDir()
	t.Setenv("XDG_DATA_HOME", dir)
	t.Setenv("CLAUDE_CONFIG_DIR", dir)
	file = filepath.Join(dir, "projects", "p", "abc-1.jsonl")
	if err := os.MkdirAll(filepath.Dir(file), 0o700); err != nil {
		t.Fatal(err)
	}
	st, err := openStore(claude)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { st.Close() })
	return st, file, func() syncStats {
		t.Helper()
		got, err := st.sync(context.Background(), nil)
		if err != nil {
			t.Fatal(err)
		}
		return got
	}
}

func said(words ...string) string {
	out := ""
	for _, w := range words {
		out += `{"type":"user","cwd":"/w","timestamp":"2026-01-02T10:00:00Z","message":{"content":"` + w + `"}}` + "\n"
	}
	return out
}

func TestForget(t *testing.T) {
	st, file, sync := forgetWorld(t)
	write := func(path, s string) {
		t.Helper()
		if err := os.WriteFile(path, []byte(s), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	db, err := dataPath(claude.db)
	if err != nil {
		t.Fatal(err)
	}
	inFile := func(word string) bool {
		t.Helper()
		for _, f := range []string{db, db + "-wal"} {
			b, err := os.ReadFile(f)
			if err != nil {
				t.Fatal(err)
			}
			if bytes.Contains(bytes.ToLower(b), []byte(word)) {
				return true
			}
		}
		return false
	}
	other := filepath.Join(filepath.Dir(file), "abd-2.jsonl")
	write(other, said("harmless keepsake"))
	write(file, said("hunter2secret one"))
	sync()
	appendTo(t, file, said("hunter2secret two", strings.Repeat("filler ", 900)))
	sync() // indexes it a second time, which leaves the first words behind
	write(file, said("rewritten", "hunter2secret three", strings.Repeat("longer ", 1200)))
	sync()
	for id, text := range map[string]string{"abc-1": "about hunter2", "abd-2": "keep me"} {
		if _, err := saveNote(id, text, time.Now()); err != nil {
			t.Fatal(err)
		}
	}
	if !inFile("hunter2secret") {
		t.Fatal("the test looks in the wrong place")
	}

	for id, want := range map[string]string{"ab": "2 archived sessions", "zzz": "no archived session", "": "no archived session"} {
		if _, err := st.named(id); err == nil || !strings.Contains(err.Error(), want) {
			t.Errorf("named(%q): %v", id, err)
		}
	}
	run := func(id, answer string) string {
		t.Helper()
		var out bytes.Buffer
		if err := forgetSession(claude, id, strings.NewReader(answer), &out); err != nil {
			t.Fatal(err)
		}
		return out.String()
	}
	for _, no := range []string{"", "\n", "n\n", "yep\n"} {
		if out := run("abc", no); !strings.Contains(out, "Kept.") || !strings.Contains(out, "2 copies") {
			t.Fatalf("%q: %s", no, out)
		}
	}
	if got, _ := st.search("hunter2secret", scope{}); len(got) != 3 {
		t.Fatalf("%d hits before", len(got))
	}
	if out := run("abc", "y\n"); !strings.Contains(out, "Forgotten.") || !strings.Contains(out, "abc-1.jsonl") {
		t.Fatal(out)
	}

	check := func(when string) {
		t.Helper()
		if inFile("hunter2secret") {
			t.Errorf("%s: its words are still in the file", when)
		}
		all, err := st.sessions(scope{})
		if err != nil || len(all) != 1 || all[0].title != "harmless keepsake" {
			t.Errorf("%s: %+v, %v", when, all, err)
		}
		if got, err := st.search("keepsake", scope{}); err != nil || len(got) != 1 {
			t.Errorf("%s: the other session is damaged: %v, %v", when, got, err)
		}
		var chunks int
		if err := st.db.QueryRow("SELECT count(*) FROM chunks").Scan(&chunks); err != nil || chunks != 1 {
			t.Errorf("%s: %d chunks, %v", when, chunks, err)
		}
	}
	check("forgotten")
	appendTo(t, file, said("hunter2secret four"))
	if got := sync(); got.updated != 0 || got.shrunk != 0 {
		t.Errorf("synced again: %+v", got)
	}
	check("after it grew")
	if _, err := st.db.Exec("PRAGMA user_version = 0"); err != nil { // a new index version
		t.Fatal(err)
	}
	if err := st.migrate(); err != nil {
		t.Fatal(err)
	}
	sync()
	check("after indexing everything again")

	notes, err := loadNotes()
	if err != nil || len(notes) != 1 || notes["abd-2"].Text != "keep me" {
		t.Errorf("notes = %v, %v", notes, err)
	}
	if err := os.Remove(file); err != nil {
		t.Fatal(err)
	}
	if out := run("abc-1", ""); !strings.Contains(out, "forgotten before") || strings.Contains(out, "own copy") {
		t.Error(out)
	}
}

func TestForgetFromBrowser(t *testing.T) {
	st, file, sync := forgetWorld(t)
	appendTo(t, file, said("leaked"))
	appendTo(t, filepath.Join(filepath.Dir(file), "other.jsonl"), said("fine"))
	sync()
	b := &browser{st: st, agent: claude, ctx: context.Background(), style: "dark"}
	b.start()
	for _, w := range []int{120, 60} {
		b.Update(tea.WindowSizeMsg{Width: w, Height: 20})
		press(b, "/", "leaked", "enter", "D")
		if v := ansi.Strip(b.View()); b.forget != "abc-1" || !strings.Contains(v, "y yes") {
			t.Fatalf("%q\n%s", b.forget, v)
		}
		checkFrame(t, b.View(), w, 20)
		for _, no := range []string{"n", "enter", "esc", "q"} {
			b.askForget()
			if cmd := b.press(tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune(no)}); cmd != nil || b.forget != "" {
				t.Fatalf("%s should mean no", no)
			}
		}
		press(b, "esc")
	}
	b.askForget()
	b.Update(tea.MouseMsg{X: 5, Y: 6, Button: tea.MouseButtonWheelDown})
	if b.forget != "" {
		t.Fatal("choosing another session should drop the question")
	}
	b.syncing = true
	press(b, "D")
	if b.forget != "" || !strings.Contains(b.note, "wait") {
		t.Fatalf("while archiving: %q, %q", b.forget, b.note)
	}
	b.syncing = false

	press(b, "/", "leaked", "enter", "D")
	cmd := b.update(tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune("y")})
	if cmd == nil || !b.erasing {
		t.Fatal("y should forget it")
	}
	press(b, "q", "enter", "D")
	if b.open != nil || b.forget != "" {
		t.Fatal("keys should wait until it is done")
	}
	b.Update(cmd())
	if b.erasing || len(b.rows) != 0 || !strings.Contains(b.note, "Claude Code still has its own copy") {
		t.Fatalf("%d rows, %q", len(b.rows), b.note)
	}
	press(b, "esc")
	if len(b.rows) != 1 || b.rows[0].title != "fine" {
		t.Fatalf("%+v", b.rows)
	}
}
