package main

import (
	"os"
	"strings"
	"testing"
)

func TestDebugLog(t *testing.T) {
	t.Setenv("XDG_DATA_HOME", t.TempDir())
	t.Setenv("GOLLUM_DEBUG", "")
	path, err := dataPath("debug.log")
	if err != nil {
		t.Fatal(err)
	}
	debugf("not asked for")
	if _, err := os.Stat(path); err == nil {
		t.Fatal("wrote a log without being asked")
	}
	t.Setenv("GOLLUM_DEBUG", "1")
	debugf("one\n%s", "\x1b[31mtwo")
	if b, _ := os.ReadFile(path); !strings.HasSuffix(string(b), ": one two\n") {
		t.Errorf("%q", b)
	}
	if st, err := os.Stat(path); err != nil || st.Mode().Perm() != 0o600 {
		t.Errorf("mode %v, %v", st.Mode(), err)
	}
	appendTo(t, path, strings.Repeat("x", maxDebug))
	debugf("three")
	if st, err := os.Stat(path); err != nil || st.Size() > 100 {
		t.Errorf("it goes on growing: %d, %v", st.Size(), err)
	}
}
