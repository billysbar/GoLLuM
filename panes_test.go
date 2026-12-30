package main

import (
	"context"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
	"time"
)

// Goes to panes of a real tmux, which stands in for the user's own.
func TestGoToPane(t *testing.T) {
	needTmux(t)
	dir, err := os.MkdirTemp("", "g") // t.TempDir is too long for a socket
	if err != nil {
		t.Fatal(err)
	}
	defer os.RemoveAll(dir)
	socks := filepath.Join(dir, "tmux-"+strconv.Itoa(os.Getuid()))
	private := filepath.Join(dir, "gollum-1", "tmux.sock")
	for _, d := range []string{socks, filepath.Dir(private), filepath.Join(dir, "bin")} {
		if err := os.MkdirAll(d, 0o700); err != nil {
			t.Fatal(err)
		}
	}
	for k, v := range map[string]string{"TMUX_TMPDIR": dir, "TMPDIR": dir, "TMUX": "", "TMUX_PANE": "", "HOME": dir,
		"PATH": filepath.Join(dir, "bin") + ":" + os.Getenv("PATH")} {
		t.Setenv(k, v)
	}
	script(t, "osascript", `echo "$3" >"$HOME/front"; echo ok`)

	users, terminals := filepath.Join(socks, "default"), filepath.Join(dir, "terminals")
	run := func(sock string, args ...string) string {
		t.Helper()
		out, err := exec.Command("tmux", append([]string{"-S", sock, "-f", "/dev/null"}, tmuxArgs(args...)...)...).CombinedOutput()
		if err != nil {
			t.Fatalf("tmux %q: %v: %s", args, err, out)
		}
		return strings.TrimSpace(string(out))
	}
	pane := func(args ...string) userPane {
		t.Helper()
		f := strings.Fields(run(users, append(args, "-P", "-F", "#{pane_tty} #{pane_id}", "sleep 60")...))
		return userPane{sock: users, tty: f[0], id: f[1]}
	}
	first := pane("new-session", "-d", "-s", "one")
	defer run(users, "kill-server")
	second := pane("new-window", "-d", "-t", "one:")
	split := pane("split-window", "-d", "-t", second.id)
	other := pane("new-session", "-d", "-s", "two words;")
	alone := pane("new-session", "-d", "-s", "alone")

	// Two terminals, showing a session each.
	attach := func(session string) string {
		return "TMUX= exec tmux -S " + shellQuote(users) + " attach -t " + shellQuote(tmuxArgs("=" + session)[0])
	}
	left := run(terminals, "new-session", "-d", "-P", "-F", "#{pane_tty}", attach("one"))
	defer run(terminals, "kill-server")
	right := run(terminals, "new-window", "-d", "-P", "-F", "#{pane_tty}", attach("two words;"))
	shows := func(client string) string {
		for _, line := range strings.Split(run(users, "list-clients", "-F", "#{client_tty} #{pane_id}"), "\n") {
			if tty, id, _ := strings.Cut(line, " "); tty == client {
				return id
			}
		}
		return "nothing"
	}
	for end := time.Now().Add(10 * time.Second); strings.Count(run(users, "list-clients"), "\n") != 1; time.Sleep(20 * time.Millisecond) {
		if time.Now().After(end) {
			t.Fatal("the terminals did not attach")
		}
	}
	goTo := func(p userPane) error { return liveSession{tty: p.tty}.goThere(context.Background()) }
	inPane := func(sock, id string) { t.Setenv("TMUX", sock+",1,0"); t.Setenv("TMUX_PANE", id) }

	// From a pane, as "gollum live" does.
	inPane(users, first.id)
	if err := goTo(split); err != nil || shows(left) != split.id {
		t.Errorf("same session: %v, shows %s, want %s", err, shows(left), split.id)
	}
	if err := goTo(alone); err != nil || shows(left) != alone.id || shows(right) != other.id {
		t.Errorf("other session: %v, shows %s and %s", err, shows(left), shows(right))
	}
	// An agent started without GoLLuM is known by its process.
	pid, err := strconv.Atoi(run(users, "display-message", "-p", "-t", second.id, "#{pane_pid}"))
	if err != nil {
		t.Fatal(err)
	}
	run(users, "switch-client", "-c", left, "-t", first.id)
	if err := (liveSession{pid: pid}).goThere(context.Background()); err != nil || shows(left) != second.id {
		t.Errorf("by process: %v, shows %s, want %s", err, shows(left), second.id)
	}

	// From a window of GoLLuM's in a pane, as F7 does.
	run(users, "switch-client", "-c", left, "-t", first.id)
	run(users, "respawn-pane", "-k", "-t", first.id, "TMUX= exec tmux -S "+shellQuote(private)+" -f /dev/null new-session 'sleep 60'")
	first.tty = run(users, "display-message", "-p", "-t", first.id, "#{pane_tty}") // it gets a new one
	for end := time.Now().Add(10 * time.Second); (window{sock: private}).tty(context.Background()) != first.tty; time.Sleep(20 * time.Millisecond) {
		if time.Now().After(end) {
			t.Fatal("GoLLuM's window did not start")
		}
	}
	defer run(private, "kill-server")
	inPane(private, "%0")
	if err := goTo(second); err != nil || shows(left) != second.id {
		t.Errorf("from a popup: %v, shows %s, want %s", err, shows(left), second.id)
	}
	if _, err := os.Stat(filepath.Join(dir, "front")); err == nil {
		t.Error("asked iTerm2, though tmux was enough")
	}

	// From a terminal that is not in that tmux.
	inPane("", "")
	if err := goTo(first); err != nil || shows(left) != first.id {
		t.Errorf("from outside: %v, shows %s, want %s", err, shows(left), first.id)
	}
	if b, _ := os.ReadFile(filepath.Join(dir, "front")); strings.TrimSpace(string(b)) != left {
		t.Errorf("brought %q to the front, want %s", b, left)
	}
	if err := goTo(alone); err == nil || !strings.Contains(err.Error(), "tmux attach -t 'alone'") {
		t.Errorf("shown nowhere: %v", err)
	}
	if err := goTo(userPane{tty: "/dev/nowhere"}); err != nil {
		t.Errorf("not in tmux: %v", err)
	}
	if b, _ := os.ReadFile(filepath.Join(dir, "front")); strings.TrimSpace(string(b)) != "/dev/nowhere" {
		t.Errorf("asked iTerm2 for %q", b)
	}
}
