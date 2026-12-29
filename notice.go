package main

import (
	"errors"
	"fmt"
	"io"
	"os"

	"github.com/charmbracelet/x/term"
)

const archiveNotice = `GoLLuM keeps a copy of your agents' sessions, so that you can still search them
after the agent has deleted its own.

  - It copies every session the agent still has, also those started without GoLLuM.
  - The copies hold everything in a session, including any secrets that appeared in it.
  - They are kept in %s, on this computer only. Other users cannot
    read them, but they are not encrypted.
  - To delete one for good, press D on it in "gollum browse".
  - To copy none while you work, put {"archive": false} in
    %s. "gollum browse" and "gollum sync" still do.
`

// noticeArchive says what the archive holds before there is one. In a terminal it
// waits for Enter, as the text would otherwise be gone at once.
func noticeArchive() error {
	for _, a := range []*agent{claude, copilot} {
		path, err := dataPath(a.db)
		if err != nil {
			return err
		}
		if _, err := os.Stat(path); err == nil {
			return nil // it has been said before
		}
	}
	dir, err := dataPath("")
	if err != nil {
		return err
	}
	conf, err := xdgPath("XDG_CONFIG_HOME", ".config", "config.json")
	if err != nil {
		return err
	}
	fmt.Fprintf(os.Stderr, archiveNotice, tilde(dir), tilde(conf))
	if !term.IsTerminal(os.Stdin.Fd()) {
		return nil
	}
	fmt.Fprint(os.Stderr, "\nPress Enter to go on, or Ctrl-C to stop. ")
	return waitForEnter(os.Stdin)
}

// waitForEnter reads no further than the end of the line, leaving anything typed
// after it for the agent.
func waitForEnter(r io.Reader) error {
	b := make([]byte, 1)
	for {
		n, err := r.Read(b)
		if n == 1 && b[0] == '\n' {
			return nil
		}
		if err != nil {
			return errors.New("stopped before anything was archived")
		}
	}
}
