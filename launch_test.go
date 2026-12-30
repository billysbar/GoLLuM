package main

import (
	"encoding/json"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
)

func TestSettingsAreMerged(t *testing.T) {
	in, rest, err := takeSettings([]string{"--model", "x", "--settings", `{"n":12345678901234567890,"hooks":{"Stop":[1],"SessionStart":[{"a":1}]}}`, "--", "--settings", "prompt"})
	if err != nil {
		t.Fatal(err)
	}
	if got := strings.Join(rest, " "); got != "--model x -- --settings prompt" {
		t.Errorf("rest = %q", got)
	}
	out, err := addHook(in, "cmd")
	if err != nil {
		t.Fatal(err)
	}
	var got struct {
		N     json.Number
		Hooks struct{ Stop, SessionStart []any }
	}
	if err := json.Unmarshal(out, &got); err != nil {
		t.Fatal(err)
	}
	if got.N != "12345678901234567890" || len(got.Hooks.Stop) != 1 || len(got.Hooks.SessionStart) != 2 {
		t.Errorf("merged = %s", out)
	}
	for _, bad := range []string{`[]`, `{"hooks":1}`, `{"hooks":{"SessionStart":{}}}`} {
		if _, err := addHook([]byte(bad), "cmd"); err == nil {
			t.Errorf("%s should be refused", bad)
		}
	}
	if _, _, err := takeSettings([]string{"--settings"}); err == nil {
		t.Error("missing value should be refused")
	}
}

func TestConfig(t *testing.T) {
	dir := t.TempDir()
	t.Setenv("XDG_CONFIG_HOME", dir)
	if c, err := loadConfig(); err != nil || c.Keys.Zoom != "F3" || !c.Archive || c.Split {
		t.Fatalf("defaults = %+v, %v", c, err)
	}
	path := filepath.Join(dir, "gollum", "config.json")
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		t.Fatal(err)
	}
	for in, ok := range map[string]bool{
		`{"archive":false,"keys":{"zoom":"M-z"}}`: true,
		`{"split":"yes"}`:                         false,
		`{"keys":{"zoom":"z"}}`:                   false,
		`{"keys":{"zoom":"F2"}}`:                  false,
		`{"keys":{"zoom":"F3 ; run-shell x"}}`:    false,
		`{"zoom":"F3"}`:                           false,
	} {
		if err := os.WriteFile(path, []byte(in), 0o600); err != nil {
			t.Fatal(err)
		}
		c, err := loadConfig()
		if (err == nil) != ok {
			t.Errorf("%s: err = %v", in, err)
		}
		if ok && (c.Keys.Zoom != "M-z" || c.Keys.Switch != "F2" || c.Archive) {
			t.Errorf("%s: %+v", in, c)
		}
	}
}

func TestSwitchKeyFollowsLayout(t *testing.T) {
	var c config
	c.Keys.Switch, c.Keys.Zoom, c.Keys.Hide, c.Keys.Shrink, c.Keys.Grow, c.Keys.Live = "M-h", "F3", "M-x", "F5", "F6", "F9"
	for _, tc := range []struct {
		split bool
		want  []string
	}{
		{false, []string{
			`bind -n M-h if -F "#{pane_index}" "select-pane -t :.0" "select-pane -t :.1 ; resize-pane -Z"`,
			"#{?pane_index,M-h history · M-x #{?window_zoomed_flag,split view,full window · F5/F6 resize},M-h back to agent · F3 zoom · F5/F6 resize} · F9 sessions",
			"#{?#{&&:#{window_zoomed_flag},#{==:#{pane_index},0}}, (zoomed),}",
		}},
		{true, []string{
			"bind -n M-h select-pane -t :.+\n",
			"M-h switch · F3 zoom · M-x hide history · F5/F6 resize · F9 sessions",
			"#{?window_zoomed_flag, (zoomed),}",
		}},
	} {
		c.Split = tc.split
		got := tmuxConf(claude, c)
		for _, want := range tc.want {
			if !strings.Contains(got, want) {
				t.Errorf("split %v: no %q in:\n%s", tc.split, want, got)
			}
		}
		if strings.Contains(got, "%!") {
			t.Errorf("split %v: bad format:\n%s", tc.split, got)
		}
	}
}

func TestTmuxTooOld(t *testing.T) {
	for v, want := range map[string]bool{
		"tmux 3.4\n": true, "tmux 3.3a": true, "tmux 2.9": true, "tmux 1.8": true,
		"tmux 3.5\n": false, "tmux 3.5a": false, "tmux 3.10": false, "tmux 4.0": false,
		"tmux next-3.4": false, "tmux master": false, "tmux openbsd-7.4": false, "": false,
	} {
		if got := tmuxTooOld(v); got != want {
			t.Errorf("%q: too old = %v", v, got)
		}
	}
}

// Asks a real tmux which hints it shows beside what is on the left.
func TestHintsFitTheWindow(t *testing.T) {
	v, err := exec.Command("tmux", "-V").Output()
	if err != nil || tmuxTooOld(string(v)) {
		t.Skip("needs tmux 3.5")
	}
	dir, err := os.MkdirTemp("", "g") // t.TempDir is too long for a socket
	if err != nil {
		t.Fatal(err)
	}
	defer os.RemoveAll(dir)
	t.Setenv("XDG_CONFIG_HOME", dir)
	for _, split := range []bool{false, true} {
		c, err := loadConfig()
		if err != nil {
			t.Fatal(err)
		}
		c.Split = split
		conf, sock := filepath.Join(dir, "conf"), filepath.Join(dir, fmt.Sprint("sock", split))
		if err := os.WriteFile(conf, []byte(tmuxConf(claude, c)), 0o600); err != nil {
			t.Fatal(err)
		}
		run := func(args ...string) string {
			t.Helper()
			out, err := exec.Command("tmux", append([]string{"-S", sock, "-f", conf}, args...)...).CombinedOutput()
			if err != nil {
				t.Fatalf("tmux %q: %v: %s", args, err, out)
			}
			return strings.TrimSuffix(string(out), "\n")
		}
		run("new-session", "-d", "-s", "gollum", "sleep 60")
		defer run("kill-server")
		run("set-option", "-g", "@repo", "greeter")
		run("set-option", "-g", "@repo_marks", " main · 1 file changed")
		right := run("show-options", "-gv", "status-right")
		seen := map[string]bool{}
		for _, need := range []string{"", "1 other needs you"} {
			run("set-option", "-g", "@need", need)
			left := run("display-message", "-p", "-t", "gollum", "#{w:#{E:status-left}}")
			var used int
			if _, err := fmt.Sscan(left, &used); err != nil || used < 40 {
				t.Fatalf("left is %q wide", left)
			}
			for w := used + 4; w <= 200; w += 3 { // there is no client here to have a width
				got := run("display-message", "-p", "-t", "gollum", strings.ReplaceAll(right, "#{client_width}", fmt.Sprint(w)))
				seen[got] = true
				if !strings.HasSuffix(got, "F7 sessions ") && got != "F7 " {
					t.Fatalf("%d wide: %q", w, got)
				}
				if used+len([]rune(got)) > w {
					t.Errorf("%d wide with %d used: %q does not fit", w, used, got)
				}
			}
		}
		run("set-option", "-g", "@way_back", wayBack)
		if got := run("display-message", "-p", "-t", "gollum", strings.ReplaceAll(right, "#{client_width}", "200")); got != wayBack+" " {
			t.Errorf("in a background session: %q", got)
		}
		if len(seen) != 4 {
			t.Errorf("split %v: want all, two, one and only its key, got %v", split, seen)
		}
	}
}

func TestHistoryOpen(t *testing.T) {
	for _, tc := range []struct {
		split, closed bool
		width, height int
		want          bool
	}{
		{false, false, 80, 50, true}, {false, true, 80, 50, false},
		{false, false, 80, minBoth - 1, false}, {false, false, minListW + minOutW - 1, 50, false},
		{false, false, 0, 0, false}, {true, true, 40, 10, true},
	} {
		if got := historyOpen(config{Split: tc.split}, layout{HistoryClosed: tc.closed}, tc.width, tc.height); got != tc.want {
			t.Errorf("%+v: open = %v", tc, got)
		}
	}
}

// Asks a real tmux how it shares out the lines of a window that changes size.
func TestKeepShare(t *testing.T) {
	v, err := exec.Command("tmux", "-V").Output()
	if err != nil || tmuxTooOld(string(v)) {
		t.Skip("needs tmux 3.5")
	}
	dir, err := os.MkdirTemp("", "g") // t.TempDir is too long for a socket
	if err != nil {
		t.Fatal(err)
	}
	defer os.RemoveAll(dir)
	conf := filepath.Join(dir, "conf")
	if err := os.WriteFile(conf, []byte(keepShare), 0o600); err != nil {
		t.Fatal(err)
	}
	run := func(args ...string) string {
		t.Helper()
		out, err := exec.Command("tmux", append([]string{"-S", filepath.Join(dir, "sock"), "-f", conf}, args...)...).CombinedOutput()
		if err != nil {
			t.Fatalf("tmux %q: %v: %s", args, err, out)
		}
		return strings.TrimSpace(string(out))
	}
	run("new-session", "-d", "-s", "gollum", "-y", "50", "sleep 60")
	defer run("kill-server")
	run(setShare(65)...)
	run("resize-window", "-t", "gollum", "-y", "51") // with one pane there is nothing to do
	run("split-window", "-t", "gollum", "-l", "65%", "sleep 60")
	for _, tc := range []struct {
		name, zoom string
		from, to   int
		want       string
	}{
		{"both open", "", 52, 100, "0 0 34,0 1 65"},
		{"history closed", agentPane, 99, 60, "1 0 20,1 1 60"},
		{"history opened", agentPane, 60, 60, "0 0 20,0 1 39"},
		{"history zoomed", "gollum:.0", 61, 100, "1 0 100,1 1 65"},
	} {
		if tc.zoom != "" {
			run("select-pane", "-t", tc.zoom, ";", "resize-pane", "-Z", "-t", tc.zoom)
		}
		for h := tc.from; h != tc.to; { // a line at a time, as when a corner is dragged
			h += max(min(tc.to-h, 1), -1)
			run("resize-window", "-t", "gollum", "-y", strconv.Itoa(h))
		}
		got := strings.ReplaceAll(run("list-panes", "-t", "gollum", "-F", "#{window_zoomed_flag} #{pane_index} #{pane_height}"), "\n", ",")
		if got != tc.want {
			t.Errorf("%s: %q, want %q", tc.name, got, tc.want)
		}
	}
}

func TestLoadLayout(t *testing.T) {
	t.Setenv("XDG_DATA_HOME", t.TempDir())
	path, err := dataPath("layout.json")
	if err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte(`{"agent_pct":39,"list_pct":40,"history_closed":true}`), 0o600); err != nil {
		t.Fatal(err)
	}
	if got, want := loadLayout(), (layout{65, 40, true}); got != want {
		t.Errorf("from an earlier version: %+v, want %+v", got, want)
	}
	want := layout{45, 40, false}
	if err := want.save(); err != nil {
		t.Fatal(err)
	}
	if got := loadLayout(); got != want {
		t.Errorf("saved: %+v, want %+v", got, want)
	}
}

// Asks a real tmux whether the history is open, after the keys that change it.
func TestRememberHistory(t *testing.T) {
	v, err := exec.Command("tmux", "-V").Output()
	if err != nil || tmuxTooOld(string(v)) {
		t.Skip("needs tmux 3.5")
	}
	dir, err := os.MkdirTemp("", "g") // t.TempDir is too long for a socket
	if err != nil {
		t.Fatal(err)
	}
	defer os.RemoveAll(dir)
	t.Setenv("XDG_DATA_HOME", dir)
	run := func(args ...string) string {
		t.Helper()
		out, err := exec.Command("tmux", append([]string{"-S", filepath.Join(dir, "sock"), "-f", "/dev/null"}, args...)...).CombinedOutput()
		if err != nil {
			t.Fatalf("tmux %q: %v: %s", args, err, out)
		}
		return string(out)
	}
	run("new-session", "-d", "-s", "gollum", "-y", "40", "sleep 60")
	defer run("kill-server")
	run("split-window", "-t", "gollum", "sleep 60")
	if err := (layout{AgentPct: 60, ListPct: 40}).save(); err != nil {
		t.Fatal(err)
	}
	for _, tc := range []struct {
		name, began string
		do          []string
		closed      bool
	}{
		{"left open", "open", nil, false},
		{"closed", "open", []string{"resize-pane", "-Z", "-t", agentPane}, true},
		{"began closed, as in a small window", "closed", nil, true},
		{"history zoomed", "closed", []string{"select-pane", "-t", "gollum:.0", ";", "resize-pane", "-Z", "-t", "gollum:.0"}, false},
		{"history open", "closed", []string{"resize-pane", "-Z", "-t", "gollum:.0"}, false},
	} {
		run("set-option", "-g", "@history_began", tc.began)
		if tc.do != nil {
			run(tc.do...)
		}
		rememberHistory(run("display-message", "-p", "-t", agentPane, historyState))
		if got, want := loadLayout(), (layout{60, 40, tc.closed}); got != want {
			t.Errorf("%s: %+v, want %+v", tc.name, got, want)
		}
	}
	// The agent's window without a history says nothing about it.
	run("set-option", "-g", "@history_began", "open")
	run("select-pane", "-t", agentPane)
	run("kill-pane", "-t", "gollum:.0")
	rememberHistory(run("display-message", "-p", "-t", "gollum", historyState))
	rememberHistory("")
	if loadLayout().HistoryClosed {
		t.Error("remembered without a history")
	}
}

func TestMissingAgent(t *testing.T) {
	bin := t.TempDir()
	t.Setenv("PATH", bin)
	if err := claude.installed(); err == nil || !strings.Contains(err.Error(), "install Claude Code") {
		t.Error(err)
	}
	if err := os.WriteFile(filepath.Join(bin, "copilot"), nil, 0o700); err != nil {
		t.Fatal(err)
	}
	if err := claude.installed(); err == nil || !strings.Contains(err.Error(), `run "gollum copilot"`) {
		t.Error(err)
	}
	if err := copilot.installed(); err != nil {
		t.Error(err)
	}
}
