package main

import (
	"io"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestNoticeArchive(t *testing.T) {
	dir := t.TempDir()
	t.Setenv("HOME", dir)
	t.Setenv("XDG_DATA_HOME", "")
	t.Setenv("XDG_CONFIG_HOME", "")
	said := func() string {
		t.Helper()
		out, err := os.CreateTemp(dir, "err")
		if err != nil {
			t.Fatal(err)
		}
		in, err := os.Open(os.DevNull) // not a terminal, so it must not wait
		if err != nil {
			t.Fatal(err)
		}
		oldIn, oldErr := os.Stdin, os.Stderr
		os.Stdin, os.Stderr = in, out
		err = noticeArchive()
		os.Stdin, os.Stderr = oldIn, oldErr
		if err != nil {
			t.Fatal(err)
		}
		b, _ := os.ReadFile(out.Name())
		return string(b)
	}
	if got := said(); !strings.Contains(got, "including any secrets") || !strings.Contains(got, "in ~/.local/share/gollum,") ||
		!strings.Contains(got, "~/.config/gollum/config.json.") {
		t.Fatal(got)
	}
	db := filepath.Join(dir, ".local", "share", "gollum", copilot.db)
	if err := os.MkdirAll(filepath.Dir(db), 0o700); err != nil {
		t.Fatal(err)
	}
	appendTo(t, db, "")
	if got := said(); got != "" {
		t.Fatalf("said again: %s", got)
	}

	r := strings.NewReader("\r\nfor the agent")
	if err := waitForEnter(r); err != nil {
		t.Fatal(err)
	}
	if rest, _ := io.ReadAll(r); string(rest) != "for the agent" {
		t.Fatalf("left %q", rest)
	}
	if waitForEnter(strings.NewReader("no line")) == nil {
		t.Fatal("the end of input is not Enter")
	}
}
