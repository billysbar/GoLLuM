package main

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"

	tea "github.com/charmbracelet/bubbletea"
)

func TestArchive(t *testing.T) {
	dir := t.TempDir()
	root := filepath.Join(dir, "pro[jects")
	file := filepath.Join(root, "p", "s.jsonl")
	if err := os.MkdirAll(filepath.Dir(file), 0o700); err != nil {
		t.Fatal(err)
	}
	db := filepath.Join(dir, "data", "history.db")
	st, err := openStoreAt(db, root, claude.patterns)
	if err != nil {
		t.Fatal(err)
	}
	defer st.Close()
	sync := func(want int) syncStats {
		t.Helper()
		got, err := st.sync(context.Background(), nil)
		if err != nil || got.updated != want {
			t.Fatalf("sync = %+v, %v; want %d updated", got, err, want)
		}
		return got
	}
	appendTo(t, file, `{"type":"user","cwd":"/w","message":{"content":"fix the parser"}}`+"\n"+`{"type":"assistant","message":{"content":[{"type":"text","text":"foo-bar`)
	sync(1)
	sync(0)
	appendTo(t, file, ` done"}]}}`+"\n"+`{"type":"user","message":{"content":"next"}}`+"\n")
	sync(1)

	for q, want := range map[string]int{"parser foo-bar": 1, "pars": 1, `"AND ( * :`: 0, "next": 1, "  ": 0, "nothere": 0} {
		got, err := st.search(q, scope{})
		if err != nil || len(got) != want {
			t.Errorf("search(%q) = %d hits, %v; want %d", q, len(got), err, want)
		}
	}

	// Claude Code cleaning up or rewriting its file must not lose history.
	if err := os.WriteFile(file, []byte("{}\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	if got := sync(0); got.shrunk != 1 {
		t.Errorf("shrunk = %d", got.shrunk)
	}
	if err := os.Remove(file); err != nil {
		t.Fatal(err)
	}
	sync(0)
	all, err := st.sessions(scope{})
	if err != nil || len(all) != 1 || all[0].prompts != 2 || all[0].project != "/w" || all[0].title != "fix the parser" {
		t.Fatalf("sessions = %+v, %v", all, err)
	}
	tr, err := st.load(all[0].session)
	if err != nil || prompts(&tr) != "fix the parser|next" || tr.turns[0].items[0].text != "foo-bar done" {
		t.Fatalf("loaded %q, %v", prompts(&tr), err)
	}

	for path, want := range map[string]os.FileMode{db: 0o600, db + "-wal": 0o600, filepath.Dir(db): 0o700} {
		fi, err := os.Stat(path)
		if err != nil {
			t.Fatal(err)
		}
		if fi.Mode().Perm() != want {
			t.Errorf("%s is %v, want %v", path, fi.Mode().Perm(), want)
		}
	}
}

// A rewritten file that has outgrown the archived copy must not be added to it.
func TestArchiveKeepsBothAfterRewrite(t *testing.T) {
	dir := t.TempDir()
	root := filepath.Join(dir, "sessions")
	st, err := openStoreAt(filepath.Join(dir, "history.db"), root, copilot.patterns)
	if err != nil {
		t.Fatal(err)
	}
	defer st.Close()
	file := filepath.Join(root, "abc", "events.jsonl")
	if err := os.MkdirAll(filepath.Dir(file), 0o700); err != nil {
		t.Fatal(err)
	}
	said := func(words ...string) (out string) {
		for _, w := range words {
			out += `{"type":"user.message","data":{"content":"` + w + `"}}` + "\n"
		}
		return out
	}
	sync := func(want int) {
		t.Helper()
		if got, err := st.sync(context.Background(), nil); err != nil || got.updated != want {
			t.Fatalf("sync = %+v, %v; want %d updated", got, err, want)
		}
	}
	write := func(s string) {
		t.Helper()
		if err := os.WriteFile(file, []byte(s), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	check := func(want map[string]int) {
		t.Helper()
		for q, n := range want {
			if got, err := st.search(q, scope{}); err != nil || len(got) != n {
				t.Errorf("search(%q) = %d hits, %v; want %d", q, len(got), err, n)
			}
		}
	}
	write(said("apple", "banana"))
	sync(1)
	write(said("cherry", "damson", "elder"))
	sync(1)
	sync(0)
	check(map[string]int{"apple": 1, "banana": 1, "cherry": 1, "damson": 1, "elder": 1})
	appendTo(t, file, said("fig"))
	sync(1)
	write(said("grape", "hazel", "iris", "juniper", "kiwi"))
	sync(1)
	check(map[string]int{"apple": 1, "cherry": 1, "fig": 1, "grape": 1, "kiwi": 1})

	all, err := st.sessions(scope{})
	if err != nil || len(all) != 3 {
		t.Fatalf("sessions = %+v, %v", all, err)
	}
	for _, e := range all {
		if e.id != "abc" {
			t.Errorf("id = %q", e.id)
		}
		_, err := st.resumable(e.session)
		if gone := err != nil && strings.Contains(err.Error(), "no longer has"); gone != (e.prompts != 5) {
			t.Errorf("%d prompts: %v", e.prompts, err)
		}
	}
}

// pressResume presses o and waits for what it finds out.
func pressResume(b *browser) {
	if cmd := b.update(tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune("o")}); cmd != nil {
		b.update(cmd())
	}
}

func TestResumeFromBrowser(t *testing.T) {
	dir := liveWorld(t, "")
	script(t, "ps", "echo ttys9")
	root, work := filepath.Join(dir, "sessions"), filepath.Join(dir, "work")
	if err := os.Mkdir(work, 0o700); err != nil {
		t.Fatal(err)
	}
	for _, tc := range []struct{ agent, path, line string }{
		{"claude", "p/abc-1.jsonl", `{"type":"user","cwd":"` + work + `","message":{"content":"go"}}`},
		{"copilot", "abc-1/events.jsonl", `{"type":"session.start","data":{"context":{"cwd":"` + work + `"}}}` + "\n" + `{"type":"user.message","data":{"content":"go"}}`},
	} {
		a, err := agentByBin(tc.agent)
		if err != nil {
			t.Fatal(err)
		}
		file := filepath.Join(root, a.bin, tc.path)
		if err := os.MkdirAll(filepath.Dir(file), 0o700); err != nil {
			t.Fatal(err)
		}
		appendTo(t, file, tc.line+"\n")
		st, err := openStoreAt(filepath.Join(dir, a.db), filepath.Join(root, a.bin), a.patterns)
		if err != nil {
			t.Fatal(err)
		}
		defer st.Close()
		if _, err := st.sync(context.Background(), nil); err != nil {
			t.Fatal(err)
		}
		b := &browser{st: st, agent: a, ctx: context.Background(), style: "dark"}
		b.reload()
		b.Update(tea.WindowSizeMsg{Width: 120, Height: 30})
		press(b, "/", "o")
		if b.resume != nil || b.query != "o" {
			t.Fatalf("%s: o should be typed into a search", a.bin)
		}
		press(b, "esc")
		pressResume(b)
		if b.resume == nil || *b.resume != (resumable{"abc-1", work}) {
			t.Fatalf("%s: resume = %+v, note %q", a.bin, b.resume, b.note)
		}
		b.resume = nil
		press(b, "enter")
		pressResume(b)
		if b.open == nil || b.resume == nil {
			t.Fatalf("%s: could not resume from inside the session", a.bin)
		}
		b.resume = nil

		// The same session, open in a window.
		run := filepath.Join(dir, "gollum-"+a.bin)
		if a == claude {
			script(t, "claude", `echo '[{"pid":7,"kind":"interactive","sessionId":"abc-1","status":"idle"}]'`)
		} else {
			if err := os.Mkdir(run, 0o700); err != nil {
				t.Fatal(err)
			}
			appendTo(t, filepath.Join(run, "session"), file)
			appendTo(t, filepath.Join(run, "tty"), "/dev/ttys9\n")
		}
		for answer, want := range map[string]string{
			`[ "$3" = /dev/ttys9 ] && echo ok`: "went to its window",
			"echo none":                        "already open in another window: it is not in a window of iTerm2 or your own tmux",
		} {
			script(t, "osascript", answer)
			pressResume(b)
			if b.resume != nil || !strings.Contains(b.open.flash, want) {
				t.Fatalf("%s: started a second copy of an open session: %+v, %q", a.bin, b.resume, b.open.flash)
			}
		}
		if a == claude {
			_ = os.Remove(filepath.Join(dir, "data", "gollum", "live.json"))
			script(t, "claude", `echo '[{"id":"j","kind":"background","sessionId":"abc-1","state":"working"}]'`)
			pressResume(b)
			if b.resume != nil || !strings.Contains(b.open.flash, "in the background") {
				t.Fatalf("background: %+v, %q", b.resume, b.open.flash)
			}
			// An agent that cannot list its sessions must not stop one being resumed.
			_ = os.Remove(filepath.Join(dir, "data", "gollum", "live.json"))
			script(t, "claude", "exit 1")
			pressResume(b)
			if b.resume == nil {
				t.Fatalf("not resumed: %q", b.open.flash)
			}
			b.resume = nil
		}
		if err := os.Remove(file); err != nil {
			t.Fatal(err)
		}
		press(b, "o")
		if b.resume != nil || !strings.Contains(b.open.flash, "no longer has") {
			t.Fatalf("%s: a deleted session was offered: %+v, %q", a.bin, b.resume, b.open.flash)
		}
	}
}

// A new indexVersion marks every session, also those the agent has deleted since.
func TestReindexWithoutTheFile(t *testing.T) {
	dir := t.TempDir()
	root, db := filepath.Join(dir, "sessions"), filepath.Join(dir, "history.db")
	if err := os.MkdirAll(filepath.Join(root, "p"), 0o700); err != nil {
		t.Fatal(err)
	}
	for _, name := range []string{"kept", "gone", "secret"} {
		appendTo(t, filepath.Join(root, "p", name+".jsonl"), `{"type":"user","cwd":"/x","timestamp":"2026-01-02T10:00:00Z","message":{"content":"about `+name+`"}}`+"\n")
	}
	open := func() *store {
		t.Helper()
		st, err := openStoreAt(db, root, []string{"*/*.jsonl"})
		if err != nil {
			t.Fatal(err)
		}
		if _, err := st.sync(context.Background(), nil); err != nil {
			t.Fatal(err)
		}
		return st
	}
	t.Setenv("XDG_DATA_HOME", dir)
	st := open()
	if _, err := st.forget("secret"); err != nil {
		t.Fatal(err)
	}
	for _, name := range []string{"gone", "secret"} {
		if err := os.Remove(filepath.Join(root, "p", name+".jsonl")); err != nil {
			t.Fatal(err)
		}
	}
	// As an older version would have left it.
	if _, err := st.db.Exec("UPDATE sessions SET title = 'old'; UPDATE turns SET prompt = 'old'; PRAGMA user_version = 0"); err != nil {
		t.Fatal(err)
	}
	st.Close()
	st = open()
	defer st.Close()
	if found, err := st.search("gone", scope{}); err != nil || len(found) != 1 || found[0].title != "about gone" {
		t.Errorf("found %+v, %v", found, err)
	}
	rows, err := st.sessions(scope{})
	if err != nil || len(rows) != 2 {
		t.Fatalf("%+v, %v", rows, err)
	}
	for _, e := range rows {
		if e.title == "old" {
			t.Errorf("not indexed again: %+v", e)
		}
	}
	if s, err := st.named("secret"); err != nil || !s.forgotten {
		t.Errorf("no longer forgotten: %+v, %v", s, err)
	}
}
