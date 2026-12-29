package main

import (
	"encoding/json"
	"os"
	"path/filepath"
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
			"#{?pane_index,M-h history · M-x #{?window_zoomed_flag,split view,full window},M-h back to agent · F3 zoom · F5/F6 resize} · F9 sessions",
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
