package main

import (
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"strings"
	"time"

	tea "github.com/charmbracelet/bubbletea"
)

const (
	noteMark = "✎ "
	maxNote  = 200 // characters
)

// note is a reminder the user wrote for one session.
type note struct {
	Text string    `json:"text"`
	At   time.Time `json:"at"`
}

// loadNotes returns every note by session.
func loadNotes() (map[string]note, error) {
	notes := map[string]note{}
	path, err := dataPath("notes.json")
	if err != nil {
		return notes, err
	}
	b, err := os.ReadFile(path)
	if errors.Is(err, fs.ErrNotExist) {
		return notes, nil
	}
	if err != nil {
		return notes, err
	}
	if err := json.Unmarshal(b, &notes); err != nil {
		return map[string]note{}, fmt.Errorf("%s: %w", tilde(path), err)
	}
	for id, n := range notes { // it may have been edited by hand
		n.Text = oneLine(clean(n.Text))
		notes[id] = n
	}
	return notes, nil
}

// saveNote replaces a session's note, or removes it if there is no text. A file
// that cannot be read is left alone, as writing it would lose the other notes.
func saveNote(id, text string, now time.Time) (note, error) {
	notes, err := loadNotes()
	if err != nil {
		return note{}, err
	}
	n := note{oneLine(clean(text)), now}
	if n.Text == "" {
		n = note{}
		delete(notes, id)
	} else {
		notes[id] = n
	}
	b, err := json.MarshalIndent(notes, "", "  ")
	if err != nil {
		return note{}, err
	}
	path, err := dataPath("notes.json")
	if err != nil {
		return note{}, err
	}
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		return note{}, err
	}
	return n, writeAtomic(path, b)
}

// noteEditor is a note being written.
type noteEditor struct {
	id   string // session it is for; empty when nothing is being written
	text string
}

// key handles a key, and reports whether the note is to be saved.
func (e *noteEditor) key(msg tea.KeyMsg) (save bool) {
	switch msg.Type {
	case tea.KeyEsc:
		e.id = ""
	case tea.KeyEnter:
		return true
	default:
		if s, ok := editLine(e.text, msg); ok {
			r := []rune(s)
			e.text = string(r[:min(len(r), maxNote)])
		}
	}
	return false
}

// line shows the end of the text, where the typing happens.
func (e *noteEditor) line(w int) string {
	const keys = " · enter save · esc cancel"
	r, room := []rune(e.text), max(w-len("Note: ")-len(keys)-2, 8)
	if len(r) > room {
		r = append([]rune("…"), r[len(r)-room+1:]...)
	}
	return title.Render("Note: ") + string(r) + "▏" + dim.Render(keys)
}

// showNote puts a session's note in the status bar of the tmux this runs in.
func showNote(text string) error {
	return tmux("", "set-option", "-g", "--", "@note", strings.ReplaceAll(ansiCut(text, 40), "#", "##"))
}
