package main

import (
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"time"
)

const maxDebug = 1 << 20 // bytes, after which the log starts again

// debugf notes a problem that is otherwise passed over, if GOLLUM_DEBUG is set. The panes
// and the hook inherit that. Nothing from a transcript may go in, as people are asked to
// attach the file to a bug report.
func debugf(format string, args ...any) {
	if os.Getenv("GOLLUM_DEBUG") == "" {
		return
	}
	path, err := dataPath("debug.log")
	if err != nil || os.MkdirAll(filepath.Dir(path), 0o700) != nil {
		return
	}
	flags := os.O_CREATE | os.O_WRONLY | os.O_APPEND
	if st, err := os.Stat(path); err == nil && st.Size() > maxDebug {
		flags |= os.O_TRUNC
	}
	f, err := os.OpenFile(path, flags, 0o600)
	if err != nil {
		return
	}
	defer f.Close()
	part := ""
	if len(os.Args) > 1 && strings.HasPrefix(os.Args[1], "_") {
		part = " " + os.Args[1] // which of the internal commands this is
	}
	fmt.Fprintf(f, "%s%s: %s\n", time.Now().Format(time.DateTime), part, oneLine(clean(fmt.Sprintf(format, args...))))
}
