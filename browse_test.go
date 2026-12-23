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

type session struct {
	cwd, prompt, reply string
	at                 time.Time
}

func testBrowser(t *testing.T, sessions ...session) *browser {
	t.Helper()
	dir := t.TempDir()
	t.Setenv("XDG_DATA_HOME", dir)
	root := filepath.Join(dir, "agent")
	if err := os.MkdirAll(filepath.Join(root, "p"), 0o700); err != nil {
		t.Fatal(err)
	}
	for i, s := range sessions {
		at := s.at.Format(time.RFC3339)
		appendTo(t, filepath.Join(root, "p", fmt.Sprintf("s%03d.jsonl", i)), fmt.Sprintf(
			`{"type":"user","cwd":%q,"timestamp":%q,"message":{"content":%q}}`+"\n"+
				`{"type":"assistant","timestamp":%q,"message":{"content":[{"type":"text","text":%q}]}}`+"\n",
			s.cwd, at, s.prompt, at, s.reply))
	}
	st, err := openStoreAt(filepath.Join(dir, "h.db"), root, claude.patterns)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { st.Close() })
	if _, err := st.sync(context.Background(), nil); err != nil {
		t.Fatal(err)
	}
	return &browser{st: st, agent: claude, ctx: context.Background(), style: "dark"}
}

func prompt(b *browser) string {
	if b.sel >= len(b.rows) {
		return ""
	}
	return b.rows[b.sel].title
}

// settle does what the program would once the choice has stopped changing.
func settle(b *browser) {
	b.preview()
	if cmd := b.loadPreview(b.wanted); cmd != nil {
		b.Update(cmd())
	}
}

func TestBrowseScope(t *testing.T) {
	now := time.Now()
	list := []session{
		{"/w", "mine needle", "r", now.Add(-time.Hour)},
		{"/w/sub", "below needle", "r", now.Add(-2 * time.Hour)},
		{"/w-other", "neighbour needle", "r", now},
	}
	for i := range maxHits + 5 {
		list = append(list, session{"/elsewhere", fmt.Sprint("needle ", i), "r", now})
	}
	b := testBrowser(t, list...)
	b.folder = folderScope("/w")
	b.start()
	if b.all || len(b.rows) != 2 || prompt(b) != "mine needle" {
		t.Fatalf("all=%v, %d rows, chose %q", b.all, len(b.rows), prompt(b))
	}
	b.Update(tea.WindowSizeMsg{Width: 120, Height: 20})
	press(b, "/", "needle", "enter")
	if len(b.rows) != 2 {
		t.Fatalf("newer matches elsewhere crowded out this folder: %d rows", len(b.rows))
	}
	press(b, "a")
	if len(b.rows) != maxHits {
		t.Fatalf("a should search everywhere: %d rows", len(b.rows))
	}
	press(b, "esc", "a", "/", "zzz")
	if v := ansi.Strip(b.View()); !strings.Contains(v, "Nothing in this folder") {
		t.Fatal(v)
	}
	press(b, "esc", "down")
	b.sel = 1
	press(b, "a")
	if prompt(b) != "below needle" {
		t.Fatalf("widening should keep the choice, got %q", prompt(b))
	}

	b.folder = folderScope("/nothing")
	b.start()
	if !b.all || len(b.rows) != len(list) {
		t.Fatalf("an unknown folder should show everything: all=%v, %d rows", b.all, len(b.rows))
	}
}

func TestFolderScopeNames(t *testing.T) {
	home := t.TempDir()
	t.Setenv("HOME", home)
	link := filepath.Join(t.TempDir(), "link")
	if err := os.Symlink(home, link); err != nil {
		t.Fatal(err)
	}
	real, err := filepath.EvalSymlinks(home)
	if err != nil {
		t.Fatal(err)
	}
	b := testBrowser(t, session{home + "/x", "in home", "r", time.Now()}, session{real + "/y", "resolved", "r", time.Now()})
	for dir, want := range map[string]int{home: 2, filepath.Dir(home): 2, "/": 2, home + "/x": 1, link: 1, home + "/x/deeper": 0} {
		if home == real && dir == link {
			want = 2
		}
		got, err := b.st.sessions(folderScope(dir))
		if err != nil || len(got) != want {
			t.Errorf("%s: %d sessions, %v; want %d", dir, len(got), err, want)
		}
	}
}

func TestBrowseList(t *testing.T) {
	now := time.Now()
	b := testBrowser(t,
		session{"/w", "newest", "r", now},
		session{"/w", "older", "r", now.AddDate(0, 0, -1)},
		session{"", "oldest", "r", now.AddDate(0, 0, -9)})
	b.start()
	b.Update(tea.WindowSizeMsg{Width: 120, Height: 20})
	v := ansi.Strip(b.View())
	if a, c, d := strings.Index(v, "── Today"), strings.Index(v, "── Yesterday"), strings.Index(v, "── "+dayName(now.AddDate(0, 0, -9))); a < 0 || c < a || d < c {
		t.Fatalf("days should be headed:\n%s", v)
	}
	click := func(x, y int) {
		b.Update(tea.MouseMsg{X: x, Y: y, Button: tea.MouseButtonLeft, Action: tea.MouseActionPress})
	}
	click(5, 4) // the heading for yesterday
	if b.sel != 0 || b.open != nil {
		t.Fatal("a heading is not a session")
	}
	click(5, 6)
	if prompt(b) != "older" || b.open != nil {
		t.Fatalf("clicked %q, open %v", prompt(b), b.open != nil)
	}

	// A session archived meanwhile must not move the choice.
	appendTo(t, filepath.Join(b.st.root, "p", "new.jsonl"),
		`{"type":"user","timestamp":"`+now.Add(time.Minute).Format(time.RFC3339)+`","message":{"content":"arrived"}}`+"\n")
	stats, err := b.st.sync(context.Background(), nil)
	b.Update(syncDone{stats, err})
	if len(b.rows) != 4 || prompt(b) != "older" {
		t.Fatalf("%d rows, chose %q", len(b.rows), prompt(b))
	}
	click(5, 8)
	if b.open == nil {
		t.Fatal("clicking the chosen session should open it")
	}
}

func TestPreview(t *testing.T) {
	now := time.Now()
	long := strings.Repeat("padding\n\n", 60) + "the zebra crossing\n\n" + strings.Repeat("padding\n\n", 60)
	b := testBrowser(t, session{"/w", "first", "reply one", now}, session{"/w", "second", long, now.Add(-time.Minute)})
	b.start()
	b.Update(tea.WindowSizeMsg{Width: 120, Height: 20})
	if v := ansi.Strip(b.View()); !strings.Contains(v, "Loading") {
		t.Fatal(v)
	}
	first := b.loadPreview(b.wanted)
	press(b, "j")
	b.Update(first()) // arrives after moving on
	if v := ansi.Strip(b.View()); strings.Contains(v, "reply one") {
		t.Fatalf("preview of the wrong session:\n%s", v)
	}
	press(b, "k")
	if v := ansi.Strip(b.View()); !strings.Contains(v, "Last reply") || !strings.Contains(v, "reply one") {
		t.Fatalf("a session read before should show at once:\n%s", v)
	}

	press(b, "/", "crossing zebra", "enter")
	settle(b)
	if v := ansi.Strip(b.View()); strings.Count(v, "the zebra crossing") != 2 { // list and preview
		t.Fatalf("preview should be at the match:\n%s", v)
	}
	press(b, "enter")
	if v := ansi.Strip(b.View()); b.open == nil || !strings.Contains(v, "the zebra crossing") {
		t.Fatalf("a result should open at the match:\n%s", v)
	}
}

func TestBrowserFits(t *testing.T) {
	b := testBrowser(t,
		session{"/w", "wide 日本語 " + strings.Repeat("wide ", 60), strings.Repeat("needle 日本語 ", 90), time.Now()},
		session{"", "two", "needle", time.Now()})
	b.folder = folderScope("/w")
	b.start()
	for _, size := range [][2]int{{30, 5}, {80, 24}, {89, 10}, {90, 10}, {200, 60}} {
		b.Update(tea.WindowSizeMsg{Width: size[0], Height: size[1]})
		for _, keys := range [][]string{{"a"}, {"j"}, {"/", "needle"}, {"enter", " ", "b"}, {"esc"}, {"a"}} {
			press(b, keys...)
			settle(b)
			checkFrame(t, b.View(), size[0], size[1])
		}
		b.note = strings.Repeat("problem ", 40)
		checkFrame(t, b.View(), size[0], size[1])
		b.note = ""
	}
}
