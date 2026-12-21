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
	if c, err := loadConfig(); err != nil || c.Keys.Zoom != "F3" || !c.Archive {
		t.Fatalf("defaults = %+v, %v", c, err)
	}
	path := filepath.Join(dir, "gollum", "config.json")
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		t.Fatal(err)
	}
	for in, ok := range map[string]bool{
		`{"archive":false,"keys":{"zoom":"M-z"}}`: true,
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
