package main

import (
	"bufio"
	"database/sql"
	"errors"
	"fmt"
	"io"
	"math"
	"os"
	"path/filepath"
	"strings"
	"time"
)

// forgottenSize is the archived size of a session the user has had deleted. Its row
// stays, with nothing else in it, so that it is never archived again. Being larger than
// any file, it also keeps an older GoLLuM that is still running from doing so.
const forgottenSize = math.MaxInt64

// archived is what the archive has under one session id.
type archived struct {
	id        string
	newest    entry
	copies    int // more than one if the agent has rewritten its file
	forgotten bool
}

// named finds a session by its id, or by the start of one if only one begins that way.
func (s *store) named(id string) (archived, error) {
	rows, err := s.db.Query("SELECT path, title, project, updated, prompts, size FROM sessions ORDER BY updated")
	if err != nil {
		return archived{}, err
	}
	defer rows.Close()
	found := map[string]archived{}
	for rows.Next() {
		var e entry
		var at, size int64
		if err := rows.Scan(&e.id, &e.title, &e.project, &at, &e.prompts, &size); err != nil {
			return archived{}, err
		}
		e.id, e.at = sessionID(e.id), time.Unix(at, 0)
		if id != "" && strings.HasPrefix(e.id, id) {
			found[e.id] = archived{e.id, e, found[e.id].copies + 1, size == forgottenSize}
		}
	}
	if err := rows.Err(); err != nil {
		return archived{}, err
	}
	if a, ok := found[id]; ok {
		return a, nil
	}
	if len(found) > 1 {
		return archived{}, fmt.Errorf("%d archived sessions begin with %q", len(found), id)
	}
	for _, a := range found {
		return a, nil
	}
	return archived{}, fmt.Errorf("no archived session is called %q", id)
}

// idOf is the agent's own name for an archived session.
func (s *store) idOf(session int64) (string, error) {
	var path string
	err := s.db.QueryRow("SELECT path FROM sessions WHERE id = ?", session).Scan(&path)
	return sessionID(path), err
}

// forget deletes every copy of a session from the archive, with the user's note on it,
// and keeps it from being archived again. It returns the agent's own files, which are
// left alone. Doing it again is harmless, and finishes one that was interrupted.
func (s *store) forget(id string) (left []string, err error) {
	tx, err := s.db.Begin()
	if err != nil {
		return nil, err
	}
	defer tx.Rollback()
	paths, err := sessionPaths(tx, id)
	if err != nil {
		return nil, err
	}
	for session, path := range paths {
		if _, err := tx.Exec("DELETE FROM chunks WHERE session = ?", session); err != nil {
			return nil, err
		}
		if err := dropTurns(tx, session); err != nil {
			return nil, err
		}
		if strings.HasPrefix(path, replaced+string(filepath.Separator)) {
			_, err = tx.Exec("DELETE FROM sessions WHERE id = ?", session)
		} else {
			_, err = tx.Exec("UPDATE sessions SET size=?, indexed=1, project='', title='', updated=0, prompts=0 WHERE id=?", int64(forgottenSize), session)
		}
		if err != nil {
			return nil, err
		}
		if file := filepath.Join(s.root, path); exists(file) {
			left = append(left, file)
		}
	}
	if err := tx.Commit(); err != nil {
		return nil, err
	}
	if err := s.scrub(); err != nil {
		return left, fmt.Errorf("it is out of the archive, but its text may still be in the file, so run \"forget %s\" again: %w", id, err)
	}
	notes, err := loadNotes()
	if err == nil && notes[id].Text != "" {
		_, err = saveNote(id, "", time.Now())
	}
	if err != nil {
		return left, fmt.Errorf("it is forgotten, but your note on it could not be deleted: %w", err)
	}
	return left, nil
}

func sessionPaths(tx *sql.Tx, id string) (map[int64]string, error) {
	rows, err := tx.Query("SELECT id, path FROM sessions")
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := map[int64]string{}
	for rows.Next() {
		var session int64
		var path string
		if err := rows.Scan(&session, &path); err != nil {
			return nil, err
		}
		if sessionID(path) == id {
			out[session] = path
		}
	}
	return out, rows.Err()
}

func exists(path string) bool {
	_, err := os.Stat(path)
	return err == nil
}

// scrub removes what SQLite leaves in the file after a delete: the words in the search
// index, the unused pages and the log.
func (s *store) scrub() error {
	for _, q := range []string{"INSERT INTO turns(turns) VALUES('optimize')", "VACUUM"} {
		if _, err := s.db.Exec(q); err != nil {
			return err
		}
	}
	var busy, pages, moved int
	if err := s.db.QueryRow("PRAGMA wal_checkpoint(TRUNCATE)").Scan(&busy, &pages, &moved); err != nil {
		return err
	}
	if busy != 0 {
		return errors.New("another window is using the archive")
	}
	return nil
}

func forgetSession(a *agent, id string, in io.Reader, out io.Writer) error {
	st, err := openStore(a)
	if err != nil {
		return err
	}
	defer st.Close()
	s, err := st.named(id)
	if err != nil {
		return err
	}
	if s.forgotten {
		fmt.Fprintf(out, "%s was forgotten before. Making sure that nothing is left of it.\n", s.id)
	} else {
		name := oneLine(s.newest.title)
		if name == "" {
			name = "(untitled)"
		}
		fmt.Fprintf(out, "%s\n%s · %s · %s · %s\n", name, a.name, s.newest.project, plural(s.newest.prompts, "prompt"), s.newest.at.Local().Format("2 Jan 2006 15:04"))
		if s.copies > 1 {
			fmt.Fprintf(out, "%d copies, as the agent has rewritten it\n", s.copies)
		}
		fmt.Fprint(out, "\nDelete it from the archive for good? It will not be archived again. [y/N] ")
		answer, _ := bufio.NewReader(in).ReadString('\n')
		if answer = strings.ToLower(strings.TrimSpace(answer)); answer != "y" && answer != "yes" {
			fmt.Fprintln(out, "Kept.")
			return nil
		}
	}
	left, err := st.forget(s.id)
	if err != nil {
		return err
	}
	fmt.Fprintln(out, "Forgotten.")
	if len(left) > 0 {
		fmt.Fprintf(out, "%s still has its own copy, which GoLLuM never changes:\n", a.name)
		for _, f := range left {
			fmt.Fprintln(out, "  "+tilde(f))
		}
	}
	return nil
}
