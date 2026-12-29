package main

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestCopyWithoutAProgram(t *testing.T) {
	bin := t.TempDir()
	t.Setenv("PATH", bin) // no pbcopy or xclip here
	t.Setenv("TMUX", "x")
	got := filepath.Join(bin, "got")
	script := "#!/bin/sh\necho \"$@\" >" + got + "\n/bin/cat >>" + got + "\n"
	if err := os.WriteFile(filepath.Join(bin, "tmux"), []byte(script), 0o700); err != nil {
		t.Fatal(err)
	}
	m := testModel(t)
	m.copy("two\nlines", "it")
	b, err := os.ReadFile(got)
	if err != nil || !strings.HasPrefix(string(b), "load-buffer -w ") || !strings.HasSuffix(string(b), "\ntwo\nlines") {
		t.Fatalf("%q, %v", b, err)
	}
	if !strings.Contains(m.flash, "if your terminal allows it") {
		t.Fatal(m.flash)
	}
	if err := os.Remove(filepath.Join(bin, "tmux")); err != nil {
		t.Fatal(err)
	}
	if m.copy("x", "it"); !strings.Contains(m.flash, "copy failed") {
		t.Fatal(m.flash)
	}
}
