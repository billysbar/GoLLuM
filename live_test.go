package main

import (
	"context"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	tea "github.com/charmbracelet/bubbletea"
	"github.com/charmbracelet/x/ansi"
)

// liveWorld gives a test its own agents, archive folder and GoLLuM windows. The
// tmux it installs knows only sockets with a "tty" file beside them, and their panes
// from a "panes" file. Its ps knows only what copilotAlone adds.
func liveWorld(t *testing.T, listing string) (dir string) {
	t.Helper()
	dir = t.TempDir()
	bin := filepath.Join(dir, "bin")
	if err := os.MkdirAll(bin, 0o700); err != nil {
		t.Fatal(err)
	}
	t.Setenv("PATH", bin+":/bin:/usr/bin")
	t.Setenv("TMPDIR", dir)
	t.Setenv("TMUX_TMPDIR", dir) // the developer may have a tmux of their own
	t.Setenv("TMUX", "")
	t.Setenv("XDG_DATA_HOME", filepath.Join(dir, "data"))
	t.Setenv("CLAUDE_CONFIG_DIR", "")
	t.Setenv("HOME", dir)
	t.Setenv("COPILOT_HOME", filepath.Join(dir, "copilot"))
	script(t, "tmux", `case $3 in list-panes) f=panes;; *) f=tty;; esac; cat "$(dirname "$2")/$f"`)
	script(t, "ps", `cat "$HOME/ps"`)
	if listing != "" {
		appendTo(t, filepath.Join(dir, "listing"), listing)
		script(t, "claude", `echo asked >>"$HOME/asked"; cat "$HOME/listing"`)
	}
	return dir
}

func script(t *testing.T, name, body string) {
	t.Helper()
	path := filepath.Join(os.Getenv("HOME"), "bin", name)
	if err := os.WriteFile(path, []byte("#!/bin/sh\n"+body+"\n"), 0o700); err != nil {
		t.Fatal(err)
	}
}

// copilotWindow adds a GoLLuM window showing a Copilot session.
func copilotWindow(t *testing.T, dir, id, events string, alive bool) {
	t.Helper()
	path := filepath.Join(dir, "copilot", "session-state", id, "events.jsonl")
	run := filepath.Join(dir, "gollum-"+id)
	for _, d := range []string{filepath.Dir(path), run} {
		if err := os.MkdirAll(d, 0o700); err != nil {
			t.Fatal(err)
		}
	}
	appendTo(t, path, events)
	state := filepath.Join(run, "session")
	appendTo(t, state, path)
	old := time.Date(2026, 1, 1, 0, 0, 0, 0, time.UTC)
	if err := os.Chtimes(state, old, old); err != nil {
		t.Fatal(err)
	}
	if alive {
		appendTo(t, filepath.Join(run, "tty"), "/dev/ttys9\n")
	}
}

// copilotAlone adds a session that a Copilot started without GoLLuM has open. The pid
// must be one that is running.
func copilotAlone(t *testing.T, dir, id, events string, pid int, tty, command string) {
	t.Helper()
	folder := filepath.Join(dir, "copilot", "session-state", id)
	if err := os.MkdirAll(folder, 0o700); err != nil {
		t.Fatal(err)
	}
	if events != "" {
		appendTo(t, filepath.Join(folder, "events.jsonl"), events)
	}
	lock := filepath.Join(folder, fmt.Sprintf("inuse.%d.lock", pid))
	appendTo(t, lock, fmt.Sprintln(pid))
	old := time.Date(2026, 1, 1, 0, 0, 0, 0, time.UTC)
	if err := os.Chtimes(lock, old, old); err != nil {
		t.Fatal(err)
	}
	appendTo(t, filepath.Join(dir, "ps"), fmt.Sprintf("%5d %-8s %s\n", pid, tty, command))
}

const (
	copilotAsked = `{"type":"session.start","data":{"context":{"cwd":"/shop"}}}
{"type":"user.message","timestamp":"2026-01-02T10:00:00Z","data":{"content":"publish it"}}
{"type":"assistant.message","timestamp":"2026-01-02T10:00:01Z","data":{"content":"","toolRequests":[{}]}}
{"type":"tool.execution_start","timestamp":"2026-01-02T10:00:02Z","data":{"toolCallId":"a","toolName":"bash","arguments":{"command":"npm publish"}}}
{"type":"permission.requested","agentId":"sub","timestamp":"2026-01-02T10:00:02Z","data":{"requestId":"q","permissionRequest":{"kind":"shell","fullCommandText":"npm publish","intention":"Publish"}}}
`
	copilotAnswered = `{"type":"permission.completed","timestamp":"2026-01-02T10:00:05Z","data":{"requestId":"q"}}
`
	copilotFinished = `{"type":"tool.execution_complete","timestamp":"2026-01-02T10:00:06Z","data":{"toolCallId":"a","success":true}}
{"type":"assistant.message","timestamp":"2026-01-02T10:00:07Z","data":{"content":"It is out.","toolRequests":[]}}
`
)

const claudeListing = `[
{"pid":1,"cwd":"/a","kind":"interactive","startedAt":1767348000000,"sessionId":"idle","name":"finished one","status":"idle"},
{"pid":2,"cwd":"/b","kind":"interactive","startedAt":1767348000000,"sessionId":"busy","name":"busy one","status":"busy"},
{"pid":3,"cwd":"/c","kind":"interactive","startedAt":1767348000000,"sessionId":"asks","name":"asking one","status":"waiting","waitingFor":"permission prompt"},
{"pid":4,"cwd":"/c","kind":"interactive","startedAt":1767347500000,"sessionId":"behind","name":"behind one","status":"waiting","waitingFor":"permission prompt"},
{"id":"j1","cwd":"/d","kind":"background","startedAt":1767347000000,"sessionId":"job","name":"job one","state":"blocked"},
{"id":"j3","cwd":"/d","kind":"background","startedAt":1767346000000,"sessionId":"fresh","name":"fresh one","state":"blocked","status":"idle"},
{"id":"j2","cwd":"/d","kind":"background","startedAt":1767347000000,"sessionId":"loop","name":"loop one","state":"working","status":"idle"}]`

func names(rows []liveSession) string {
	var out []string
	for _, s := range rows {
		out = append(out, fmt.Sprintf("%d %s: %s", s.state, s.name, s.detail))
	}
	return strings.Join(out, "\n")
}

func TestLook(t *testing.T) {
	dir := liveWorld(t, claudeListing)
	project := filepath.Join(dir, ".claude", "projects", "c")
	if err := os.MkdirAll(project, 0o700); err != nil {
		t.Fatal(err)
	}
	appendTo(t, filepath.Join(project, "asks.jsonl"),
		`{"type":"user","cwd":"/c","timestamp":"2026-01-02T12:00:00Z","message":{"content":"clean up"}}
{"type":"assistant","timestamp":"2026-01-02T12:00:01Z","message":{"content":[{"type":"tool_use","id":"x","name":"Bash","input":{"command":"rm old"}}]}}
`)
	appendTo(t, filepath.Join(project, "behind.jsonl"),
		`{"type":"user","cwd":"/c","timestamp":"2026-01-02T09:00:00Z","message":{"content":"tidy"}}`+"\n")
	appendTo(t, filepath.Join(project, "job.jsonl"),
		`{"type":"user","cwd":"/d","timestamp":"2026-01-02T09:43:20Z","message":{"content":"deploy"}}`+"\n")
	copilotWindow(t, dir, "live", copilotAsked, true)
	copilotWindow(t, dir, "crashed", copilotAsked, false)

	var w watcher
	rows, err := w.look(context.Background(), 0)
	if err != nil {
		t.Fatal(err)
	}
	want := `0 asking one: Allow Bash: rm old
0 publish it: Allow: npm publish
0 job one: deploy
0 behind one: Waiting for: permission prompt
1 busy one: 
1 loop one: 
2 finished one: 
2 fresh one: `
	if got := names(rows); got != want {
		t.Fatalf("got:\n%s", got)
	}
	if rows[1].tty != "/dev/ttys9" || rows[1].where.name != "shop" || rows[2].job != "j1" || rows[0].job != "" {
		t.Fatalf("%+v", rows[:4])
	}
	if n, err := w.othersNeedYou(context.Background(), "live"); n != 3 || err != nil {
		t.Fatalf("others = %d, %v", n, err)
	}

	log := filepath.Join(dir, "copilot", "session-state", "live", "events.jsonl")
	for _, step := range []struct {
		add  string
		want liveState
	}{{copilotAnswered, working}, {copilotFinished, yourTurn}} {
		appendTo(t, log, step.add)
		if got := w.copilots(context.Background()); len(got) != 1 || got[0].state != step.want {
			t.Fatalf("after %s: %+v", step.add, got)
		}
	}
	if got := w.copilots(context.Background())[0].detail; got != "It is out." {
		t.Fatalf("detail = %q", got)
	}
}

func TestCopilotWithoutGoLLuM(t *testing.T) {
	const command = "/opt/copilot-darwin-arm64/copilot --resume"
	me := os.Getpid()
	ended := exec.Command("true")
	if err := ended.Run(); err != nil {
		t.Fatal(err)
	}
	for _, tc := range []struct {
		name         string
		events       string
		pid          int
		tty, command string
		want         bool
	}{
		{"open", copilotAsked, me, "ttys004", command, true},
		{"on Linux", copilotAsked, me, "pts/4", command, true},
		{"nothing typed yet", "", me, "ttys004", command, false},
		{"killed", copilotAsked, ended.Process.Pid, "ttys004", command, false},
		{"killed, and its number used again", copilotAsked, me, "ttys004", "vim notes", false},
		{"no terminal on macOS", copilotAsked, me, "??", command, false},
		{"no terminal on Linux", copilotAsked, me, "?", command, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			dir := liveWorld(t, "")
			copilotAlone(t, dir, "alone", tc.events, tc.pid, tc.tty, tc.command)
			var w watcher
			rows, err := w.look(context.Background(), 0)
			if err != nil || len(rows) == 1 != tc.want {
				t.Fatalf("%+v, %v", rows, err)
			}
			s, open := openSession(context.Background(), copilot, "alone")
			if open != tc.want {
				t.Fatalf("open = %v", open)
			}
			if !tc.want {
				return
			}
			if got := names(rows); got != "0 publish it: Allow: npm publish" || rows[0].tty != "/dev/"+tc.tty || s.tty != rows[0].tty {
				t.Fatalf("%s on %s, %s", got, rows[0].tty, s.tty)
			}
			if n, _ := w.othersNeedYou(context.Background(), ""); n != 1 {
				t.Fatalf("others = %d", n)
			}
		})
	}
}

// A window's own Copilot has locks as well, which must not list it twice.
func TestCopilotLocksInWindows(t *testing.T) {
	const command = "copilot --plugin-dir x"
	dir := liveWorld(t, "")
	run := filepath.Join(dir, "gollum-first")
	copilotWindow(t, dir, "first", copilotAsked, true)
	appendTo(t, filepath.Join(run, "panes"), "/dev/ttys020\n/dev/ttys021\n")
	appendTo(t, filepath.Join(run, "tmux.sock"), "")
	copilotAlone(t, dir, "first", "", os.Getpid(), "ttys021", command)
	look := func() string {
		t.Helper()
		var out []string
		var w watcher
		for _, s := range w.copilots(context.Background()) {
			out = append(out, s.id+" "+s.tty)
		}
		return strings.Join(out, ", ")
	}
	if got := look(); got != "first /dev/ttys9" {
		t.Fatal(got)
	}

	// After /resume the lock has moved, and the window does not know yet.
	if err := os.Remove(filepath.Join(dir, "copilot", "session-state", "first", fmt.Sprintf("inuse.%d.lock", os.Getpid()))); err != nil {
		t.Fatal(err)
	}
	copilotAlone(t, dir, "second", copilotAsked, os.Getpid(), "ttys021", command)
	if got := look(); got != "first /dev/ttys9" {
		t.Fatal(got)
	}
	// It must still not be opened a second time, and going to it needs the outer terminal.
	if s, open := openSession(context.Background(), copilot, "second"); !open || s.tty != "/dev/ttys9" {
		t.Fatalf("%v, %q", open, s.tty)
	}
}

func TestLookSharesAnswers(t *testing.T) {
	dir := liveWorld(t, claudeListing)
	asked := func() int {
		b, _ := os.ReadFile(filepath.Join(dir, "asked"))
		return strings.Count(string(b), "\n")
	}
	for range 3 {
		if rows, err := listClaude(context.Background(), time.Minute); err != nil || len(rows) != 7 {
			t.Fatal(len(rows), err)
		}
	}
	if asked() != 1 {
		t.Fatalf("asked %d times", asked())
	}
	st, err := os.Stat(filepath.Join(dir, "data", "gollum", "live.json"))
	if err != nil || st.Mode().Perm() != 0o600 {
		t.Fatal(st, err)
	}
	t.Setenv("CLAUDE_CONFIG_DIR", dir)
	if _, err := listClaude(context.Background(), time.Minute); err != nil || asked() != 2 {
		t.Fatalf("another home must not share the answer: asked %d times, %v", asked(), err)
	}
}

func TestLookWithoutClaude(t *testing.T) {
	dir := liveWorld(t, "")
	copilotWindow(t, dir, "live", copilotAsked, true)
	var w watcher
	if rows, err := w.look(context.Background(), 0); err != nil || len(rows) != 1 {
		t.Fatalf("not installed: %d rows, %v", len(rows), err)
	}
	for _, body := range []string{"echo Unknown command", "exit 1"} {
		script(t, "claude", body)
		if rows, err := w.look(context.Background(), 0); err == nil || len(rows) != 1 || !strings.Contains(err.Error(), "update Claude Code") {
			t.Fatalf("%s: %d rows, %v", body, len(rows), err)
		}
	}
}

func TestCopilotState(t *testing.T) {
	var tr transcript
	if s := copilotState(&tr, time.Time{}); s != yourTurn {
		t.Fatalf("nothing asked: %d", s)
	}
	tr.addAll([]byte(copilotAsked))
	if s := copilotState(&tr, time.Date(2026, 1, 3, 0, 0, 0, 0, time.UTC)); s != yourTurn {
		t.Fatalf("left over from before a resume: %d", s)
	}
	tr.addAll([]byte(`{"type":"session.shutdown","data":{}}`))
	if len(tr.asks) != 0 {
		t.Fatal("a question does not outlive the session")
	}
	tr.addAll([]byte(`{"type":"tool.execution_complete","timestamp":"2026-01-02T10:00:06Z","data":{"toolCallId":"a","success":true}}
{"type":"tool.execution_start","timestamp":"2026-01-02T10:00:07Z","data":{"toolCallId":"b","toolName":"ask_user","arguments":{"question":"which one?"}}}`))
	if s := copilotState(&tr, time.Time{}); s != needsYou {
		t.Fatalf("a question: %d", s)
	}
}

func TestLiveScreen(t *testing.T) {
	now := time.Date(2026, 1, 20, 12, 0, 0, 0, time.UTC)
	o := newOverviewer(context.Background(), "dark")
	o.now = func() time.Time { return now }
	row := func(id string, state liveState, ago time.Duration) liveSession {
		return liveSession{id: id, name: id + " 日本語 " + strings.Repeat("long ", 20), where: place{name: "repo-" + id, branch: strings.Repeat("deep/", 20), changed: 2, top: "/" + id},
			recap: strings.Repeat("The goal was "+id+". ", 30), noted: "Recap · 5m ago", agent: claude, state: state, since: now.Add(-ago), detail: strings.Repeat("detail ", 40),
			turn: &turn{prompt: "p", items: []item{{kind: itemText, text: "reply of " + id}}}}
	}
	rows := []liveSession{row("ask", needsYou, 14*24*time.Hour), row("work", working, time.Second), row("done", yourTurn, 3*time.Hour)}
	o.Update(tea.WindowSizeMsg{Width: 120, Height: 30})
	checkFrame(t, o.View(), 120, 30)
	o.Update(looked{sessions: rows})
	v := ansi.Strip(o.View())
	for _, want := range []string{"Needs you (1)", "Working (1)", "Your turn (1)", "14d", "3h", "reply of ask", "Needs you · detail",
		"repo-ask* deep/", "2 uncommitted files", "Recap · 5m ago", "The goal was ask."} {
		if !strings.Contains(v, want) {
			t.Errorf("no %q in\n%s", want, v)
		}
	}

	if strings.Contains(v, "Also open") {
		t.Fatal("no other session is in this folder")
	}
	shared := slices.Clone(rows)
	shared[1].where = shared[0].where
	o.Update(looked{sessions: shared})
	if v := ansi.Strip(o.View()); !strings.Contains(v, "Also open in this folder: work") {
		t.Fatal(v)
	}
	o.Update(looked{sessions: rows})

	press(o, "j", "j")
	o.Update(looked{sessions: []liveSession{rows[2], rows[1]}}) // answered elsewhere
	if o.chosen().id != "done" {
		t.Fatalf("the choice moved to %s", o.chosen().id)
	}
	o.Update(looked{sessions: rows[:1]})
	if o.chosen().id != "ask" {
		t.Fatal("a closed session should leave another chosen")
	}
	o.Update(looked{})
	press(o, "enter", "j")
	if v := ansi.Strip(o.View()); !strings.Contains(v, "No sessions are open") {
		t.Fatal(v)
	}

	for range 20 {
		rows = append(rows, row(fmt.Sprint("more", len(rows)), yourTurn, time.Hour))
	}
	o.Update(looked{sessions: rows})
	for _, size := range [][2]int{{40, 5}, {60, 12}, {90, 16}, {200, 60}} {
		o.Update(tea.WindowSizeMsg{Width: size[0], Height: size[1]})
		for _, k := range []string{"G", "?", "q", " ", "g"} {
			press(o, k)
			checkFrame(t, o.View(), size[0], size[1])
			if v := ansi.Strip(o.View()); !o.help && !strings.Contains(v, "▌") {
				t.Fatalf("%v after %q: the choice is not visible\n%s", size, k, v)
			}
		}
		o.problem = strings.Repeat("problem ", 40)
		checkFrame(t, o.View(), size[0], size[1])
		o.problem = ""
	}
}

func TestLivePopup(t *testing.T) {
	quits := func(cmd tea.Cmd) bool {
		if cmd == nil {
			return false
		}
		_, ok := cmd().(tea.QuitMsg)
		return ok
	}
	open := func(rows ...liveSession) *overviewer {
		o := newOverviewer(context.Background(), "dark")
		o.popup, o.toggle, o.own = true, teaKey("F7"), "own"
		o.Update(tea.WindowSizeMsg{Width: 100, Height: 30})
		o.Update(looked{sessions: rows})
		return o
	}
	own, busy := liveSession{id: "own", agent: claude, state: yourTurn}, liveSession{id: "busy", agent: claude, state: working}
	asks := liveSession{id: "asks", agent: claude, state: needsYou}
	for _, tc := range []struct {
		want string
		rows []liveSession
	}{{"own", []liveSession{busy, own}}, {"asks", []liveSession{asks, busy, own}}, {"busy", []liveSession{busy}}} {
		if got := open(tc.rows...).chosen().id; got != tc.want {
			t.Errorf("began at %s, want %s", got, tc.want)
		}
	}
	o := open(busy, own)
	o.Update(looked{sessions: []liveSession{asks, busy, own}})
	if o.chosen().id != "own" {
		t.Error("the choice must not jump once it is shown")
	}
	if !quits(o.key(tea.KeyMsg{Type: tea.KeyEnter})) || !quits(o.key(tea.KeyMsg{Type: tea.KeyEsc})) || !quits(o.key(tea.KeyMsg{Type: tea.KeyF7})) {
		t.Error("its own session, Esc and the key that opened it should all close it")
	}
	for _, tc := range []struct {
		msg   wentThere
		popup bool
		want  bool
	}{{wentThere{name: "x"}, true, true}, {wentThere{name: "x"}, false, false}, {wentThere{name: "x", here: true}, true, false},
		{wentThere{name: "x", err: context.Canceled}, true, false}} {
		o.popup = tc.popup
		if _, cmd := o.Update(tc.msg); quits(cmd) != tc.want {
			t.Errorf("%+v over a window %v: closed %v", tc.msg, tc.popup, !tc.want)
		}
	}
	if got := teaKey("C-M-x"); got != "ctrl+alt+x" {
		t.Error(got)
	}
}

func TestOnlyOwnWindows(t *testing.T) {
	dir := liveWorld(t, "")
	copilotWindow(t, dir, "live", copilotAsked, true)
	if err := os.Symlink(filepath.Join(dir, "gollum-live"), filepath.Join(dir, "gollum-link")); err != nil {
		t.Fatal(err)
	}
	if got := openWindows(); len(got) != 1 || filepath.Base(filepath.Dir(got[0].sock)) != "gollum-live" {
		t.Fatalf("%+v", got)
	}
	run := filepath.Join(dir, "gollum-live")
	if !ownFolder(run, os.Getuid()) || ownFolder(run, os.Getuid()+1) || ownFolder(filepath.Join(run, "session"), os.Getuid()) {
		t.Fatal("only a folder of the user's own counts")
	}
}
