package main

import (
	"io"
	"os"

	"github.com/atotto/clipboard"
	"github.com/charmbracelet/x/ansi"
)

// copyText puts text on the clipboard. Without a program for that, as on many Linux
// machines and over SSH, it asks the terminal to do so. Not every terminal does, and
// none says whether it did, so then sure is false.
func copyText(s string) (sure bool, err error) {
	if clipboard.WriteAll(s) == nil {
		return true, nil
	}
	if os.Getenv("TMUX") != "" { // which does not pass the request on from a popup
		return false, tmux(s, "load-buffer", "-w", "-b", "gollum", "-")
	}
	tty, err := os.OpenFile("/dev/tty", os.O_WRONLY, 0)
	if err != nil {
		return false, err
	}
	defer tty.Close()
	_, err = io.WriteString(tty, ansi.SetSystemClipboard(s))
	return false, err
}
