package main

import (
	"bytes"
	"compress/gzip"
	"context"
	"database/sql"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"time"

	_ "modernc.org/sqlite"
)

const (
	// indexVersion must be bumped when parsing changes, so that saved sessions
	// are indexed again from their raw copy.
	indexVersion  = 1
	maxIndexedLen = 20_000
	turnsPerRowID = 1_000_000
)

// store is the permanent archive. Raw transcript bytes are kept in compressed
// chunks; everything else is derived from them.
type store struct {
	db       *sql.DB
	root     string // the agent's session directory
	patterns []string
}

func openStore(a *agent) (*store, error) {
	path, err := dataPath(a.db)
	if err != nil {
		return nil, err
	}
	root, err := a.root()
	if err != nil {
		return nil, err
	}
	return openStoreAt(path, root, a.patterns)
}

func openStoreAt(path, root string, patterns []string) (*store, error) {
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		return nil, err
	}
	// Transcripts can contain secrets. SQLite gives its side files the same mode.
	f, err := os.OpenFile(path, os.O_CREATE|os.O_RDWR, 0o600)
	if err != nil {
		return nil, err
	}
	f.Close()
	dsn := (&url.URL{Scheme: "file", Path: path, RawQuery: "_txlock=immediate&_pragma=busy_timeout(10000)&_pragma=journal_mode(WAL)&_pragma=synchronous(NORMAL)"}).String()
	db, err := sql.Open("sqlite", dsn)
	if err != nil {
		return nil, err
	}
	s := &store{db: db, root: root, patterns: patterns}
	if err := s.migrate(); err != nil {
		db.Close()
		return nil, fmt.Errorf("history archive: %w", err)
	}
	return s, nil
}

func (s *store) Close() error { return s.db.Close() }

func (s *store) migrate() error {
	var version int
	if err := s.db.QueryRow("PRAGMA user_version").Scan(&version); err != nil {
		return err
	}
	if version == indexVersion {
		return nil
	}
	if version > indexVersion {
		return errors.New("created by a newer version of gollum")
	}
	tx, err := s.db.Begin()
	if err != nil {
		return err
	}
	defer tx.Rollback()
	_, err = tx.Exec(`
CREATE TABLE IF NOT EXISTS sessions(
  id INTEGER PRIMARY KEY, path TEXT NOT NULL UNIQUE, size INTEGER NOT NULL DEFAULT 0,
  indexed INTEGER NOT NULL DEFAULT 0, project TEXT NOT NULL DEFAULT '', title TEXT NOT NULL DEFAULT '',
  updated INTEGER NOT NULL DEFAULT 0, prompts INTEGER NOT NULL DEFAULT 0);
CREATE TABLE IF NOT EXISTS chunks(
  session INTEGER NOT NULL REFERENCES sessions(id), offset INTEGER NOT NULL, data BLOB NOT NULL,
  UNIQUE(session, offset));
CREATE VIRTUAL TABLE IF NOT EXISTS turns USING fts5(prompt, body, at UNINDEXED);
UPDATE sessions SET indexed = 0;
PRAGMA user_version = ` + fmt.Sprint(indexVersion))
	if err != nil {
		return err
	}
	return tx.Commit()
}

type syncStats struct {
	files, updated int
	shrunk         int // rewritten shorter by the agent; the archived copy is kept
}

// sync copies anything new into the archive. It is safe to repeat or interrupt.
func (s *store) sync(ctx context.Context, progress func(done, total int)) (syncStats, error) {
	var st syncStats
	var files []string
	for _, p := range s.patterns {
		found, err := filepath.Glob(filepath.Join(globEscape(s.root), p))
		if err != nil {
			return st, err
		}
		files = append(files, found...)
	}
	st.files = len(files)
	var errs []error
	for i, f := range files {
		if ctx.Err() != nil {
			break
		}
		updated, shrunk, err := s.syncFile(f)
		if err != nil && !errors.Is(err, fs.ErrNotExist) {
			errs = append(errs, fmt.Errorf("%s: %w", f, err))
		}
		if updated {
			st.updated++
		}
		if shrunk {
			st.shrunk++
		}
		if progress != nil {
			progress(i+1, len(files))
		}
	}
	n, err := s.reindex(ctx)
	st.updated += n
	return st, errors.Join(append(errs, err)...)
}

// reindex brings the sessions up to date that a new indexVersion has marked and whose
// file the agent no longer has, so that syncFile never comes to them.
func (s *store) reindex(ctx context.Context) (n int, err error) {
	rows, err := s.db.Query("SELECT id FROM sessions WHERE indexed = 0 AND size != ?", int64(forgottenSize))
	if err != nil {
		return 0, err
	}
	defer rows.Close()
	var ids []int64
	for rows.Next() {
		var id int64
		if err := rows.Scan(&id); err != nil {
			return 0, err
		}
		ids = append(ids, id)
	}
	if err := rows.Err(); err != nil {
		return 0, err
	}
	for _, id := range ids {
		if ctx.Err() != nil {
			break
		}
		if err := s.reindexOne(id); err != nil {
			return n, err
		}
		n++
	}
	return n, nil
}

func (s *store) reindexOne(id int64) error {
	tx, err := s.db.Begin()
	if err != nil {
		return err
	}
	defer tx.Rollback()
	// Ask again under the write lock, as it may have been done or forgotten meanwhile.
	var due bool
	if err := tx.QueryRow("SELECT count(*) FROM sessions WHERE id = ? AND indexed = 0 AND size != ?", id, int64(forgottenSize)).Scan(&due); err != nil || !due {
		return err
	}
	raw, err := loadRaw(tx, id)
	if err != nil {
		return err
	}
	if err := index(tx, id, raw); err != nil {
		return err
	}
	return tx.Commit()
}

func globEscape(s string) string {
	return strings.NewReplacer(`\`, `\\`, `*`, `\*`, `?`, `\?`, `[`, `\[`).Replace(s)
}

func (s *store) syncFile(path string) (updated, shrunk bool, err error) {
	key, err := filepath.Rel(s.root, path)
	if err != nil {
		return false, false, err
	}
	f, err := os.Open(path)
	if err != nil {
		return false, false, err
	}
	defer f.Close()
	fi, err := f.Stat()
	if err != nil {
		return false, false, err
	}
	const state = "SELECT id, size, indexed FROM sessions WHERE path = ?"
	var id, size int64
	var indexed bool
	err = s.db.QueryRow(state, key).Scan(&id, &size, &indexed)
	if err != nil && !errors.Is(err, sql.ErrNoRows) {
		return false, false, err
	}
	if size == forgottenSize {
		return false, false, nil
	}
	if err == nil && indexed && fi.Size() <= size {
		return false, fi.Size() < size, nil
	}

	tx, err := s.db.Begin()
	if err != nil {
		return false, false, err
	}
	defer tx.Rollback()
	if _, err := tx.Exec("INSERT INTO sessions(path) VALUES(?) ON CONFLICT DO NOTHING", key); err != nil {
		return false, false, err
	}
	// Read again under the write lock: another gollum may have got here first.
	if err := tx.QueryRow(state, key).Scan(&id, &size, &indexed); err != nil {
		return false, false, err
	}
	if size == forgottenSize {
		return false, false, nil
	}
	raw, err := loadRaw(tx, id)
	if err != nil {
		return false, false, err
	}
	shrunk = fi.Size() < size
	if fi.Size() > size {
		whole, err := io.ReadAll(io.NewSectionReader(f, 0, fi.Size()))
		if err != nil {
			return false, false, err
		}
		if !bytes.HasPrefix(whole, raw) {
			if id, err = setAside(tx, id, key); err != nil {
				return false, false, err
			}
			size, indexed, raw = 0, false, nil
		}
		fresh := whole[size:]
		fresh = fresh[:bytes.LastIndexByte(fresh, '\n')+1]
		if len(fresh) > 0 {
			var z bytes.Buffer
			w := gzip.NewWriter(&z)
			if _, err := w.Write(fresh); err != nil {
				return false, false, err
			}
			if err := w.Close(); err != nil {
				return false, false, err
			}
			if _, err := tx.Exec("INSERT INTO chunks(session, offset, data) VALUES(?,?,?)", id, size, z.Bytes()); err != nil {
				return false, false, err
			}
			raw = append(raw, fresh...)
		} else if indexed {
			return false, false, nil // only half a line so far
		}
	}
	if err := index(tx, id, raw); err != nil {
		return false, false, err
	}
	return true, shrunk, tx.Commit()
}

// replaced is the folder that old copies are filed under. No agent uses it.
const replaced = "replaced"

// setAside keeps the archived copy of a session whose file the agent has rewritten,
// and returns a new, empty one for what the file holds now. The old copy gets a path
// that no session file has, but which still ends in the session's id.
func setAside(tx *sql.Tx, id int64, key string) (int64, error) {
	if _, err := tx.Exec("UPDATE sessions SET path = ? WHERE id = ?", filepath.Join(replaced, fmt.Sprint(id), key), id); err != nil {
		return 0, err
	}
	res, err := tx.Exec("INSERT INTO sessions(path) VALUES(?)", key)
	if err != nil {
		return 0, err
	}
	return res.LastInsertId()
}

type querier interface {
	Query(string, ...any) (*sql.Rows, error)
}

func loadRaw(q querier, id int64) ([]byte, error) {
	rows, err := q.Query("SELECT data FROM chunks WHERE session = ? ORDER BY offset", id)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out bytes.Buffer
	for rows.Next() {
		var z []byte
		if err := rows.Scan(&z); err != nil {
			return nil, err
		}
		r, err := gzip.NewReader(bytes.NewReader(z))
		if err != nil {
			return nil, err
		}
		if _, err := io.Copy(&out, r); err != nil {
			return nil, err
		}
	}
	return out.Bytes(), rows.Err()
}

func dropTurns(tx *sql.Tx, id int64) error {
	first := id * turnsPerRowID
	_, err := tx.Exec("DELETE FROM turns WHERE rowid >= ? AND rowid < ?", first, first+turnsPerRowID)
	return err
}

func index(tx *sql.Tx, id int64, raw []byte) error {
	var tr transcript
	tr.addAll(raw)
	if err := dropTurns(tx, id); err != nil {
		return err
	}
	first := id * turnsPerRowID
	ins, err := tx.Prepare("INSERT INTO turns(rowid, prompt, body, at) VALUES(?,?,?,?)")
	if err != nil {
		return err
	}
	defer ins.Close()
	title, updated := tr.title, time.Time{}
	for i := range tr.turns {
		t := &tr.turns[i]
		if title == "" && !t.command {
			title = ansiCut(oneLine(t.prompt), 200)
		}
		if t.last.After(updated) {
			updated = t.last
		}
		if _, err := ins.Exec(first+int64(i), t.prompt, t.text(maxIndexedLen), t.at.Unix()); err != nil {
			return err
		}
	}
	_, err = tx.Exec("UPDATE sessions SET size=?, indexed=1, project=?, title=?, updated=?, prompts=? WHERE id=?",
		len(raw), tilde(tr.cwd), title, updated.Unix(), len(tr.turns), id)
	return err
}

// entry is a row in the browser: a session, or a matching prompt within one.
type entry struct {
	session int64
	id      string // the agent's own name for the session
	turn    int
	title   string
	project string
	at      time.Time
	prompts int
	snippet string // matches are wrapped in \x02 and \x03
}

// scope limits results to sessions from one folder and those below it. Empty
// means every session.
type scope struct{ exact, below []string }

// folderScope covers dir under each of its names, as agents may record it with
// symlinks resolved or not.
func folderScope(dir string) scope {
	var sc scope
	add := func(d string) {
		under := strings.TrimSuffix(d, "/") + "/"
		sc.exact = append(sc.exact, tilde(d))
		sc.below = append(sc.below, tilde(under))
		// Projects are stored with ~ for home, which hides the folders above it.
		if home, err := os.UserHomeDir(); err == nil && strings.HasPrefix(home, under) {
			sc.below = append(sc.below, "~/")
		}
	}
	add(dir)
	if real, err := filepath.EvalSymlinks(dir); err == nil && real != dir {
		add(real)
	}
	return sc
}

// where is an SQL condition on sessions, with its arguments.
func (sc scope) where() (string, []any) {
	if len(sc.exact) == 0 {
		return "1", nil
	}
	var parts []string
	var args []any
	for _, p := range sc.exact {
		parts, args = append(parts, "project = ?"), append(args, p)
	}
	for _, p := range sc.below {
		parts, args = append(parts, "substr(project, 1, length(?)) = ?"), append(args, p, p)
	}
	return "(" + strings.Join(parts, " OR ") + ")", args
}

func (s *store) sessions(in scope) ([]entry, error) {
	cond, args := in.where()
	rows, err := s.db.Query("SELECT id, path, title, project, updated, prompts FROM sessions WHERE prompts > 0 AND "+cond+" ORDER BY updated DESC", args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []entry
	for rows.Next() {
		var e entry
		var at int64
		if err := rows.Scan(&e.session, &e.id, &e.title, &e.project, &at, &e.prompts); err != nil {
			return nil, err
		}
		e.id, e.at, e.turn = sessionID(e.id), time.Unix(at, 0), -1
		out = append(out, e)
	}
	return out, rows.Err()
}

const maxHits = 200

// search finds prompts containing every word, newest first.
func (s *store) search(query string, in scope) ([]entry, error) {
	match := ftsQuery(query)
	if match == "" {
		return nil, nil
	}
	cond, inArgs := in.where()
	args := append([]any{turnsPerRowID, match, turnsPerRowID}, inArgs...)
	rows, err := s.db.Query(`
SELECT s.id, h.rowid % ?, h.prompt, s.project, h.at, h.snip
FROM (SELECT rowid, prompt, at, snippet(turns, -1, char(2), char(3), '…', 24) AS snip
      FROM turns WHERE turns MATCH ?
      AND rowid / ? IN (SELECT id FROM sessions WHERE `+cond+`)
      ORDER BY at DESC LIMIT ?) h
JOIN sessions s ON s.id = h.rowid / ? ORDER BY h.at DESC`, append(args, maxHits, turnsPerRowID)...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []entry
	for rows.Next() {
		var e entry
		var at int64
		if err := rows.Scan(&e.session, &e.turn, &e.title, &e.project, &at, &e.snippet); err != nil {
			return nil, err
		}
		e.at = time.Unix(at, 0)
		out = append(out, e)
	}
	return out, rows.Err()
}

// ftsQuery quotes each word, so typed punctuation is never query syntax.
func ftsQuery(q string) string {
	var terms []string
	for _, w := range strings.Fields(q) {
		terms = append(terms, `"`+strings.ReplaceAll(w, `"`, `""`)+`"*`)
	}
	return strings.Join(terms, " ")
}

func (s *store) load(session int64) (transcript, error) {
	raw, err := loadRaw(s.db, session)
	if err != nil {
		return transcript{}, err
	}
	var tr transcript
	tr.addAll(raw)
	return tr, nil
}

// resumable finds the agent's own copy of an archived session. The archive alone
// is not enough to continue one.
func (s *store) resumable(session int64) (resumable, error) {
	var path string
	if err := s.db.QueryRow("SELECT path FROM sessions WHERE id = ?", session).Scan(&path); err != nil {
		return resumable{}, err
	}
	if _, err := os.Stat(filepath.Join(s.root, path)); err != nil {
		return resumable{}, errors.New("the agent no longer has this session")
	}
	tr, err := s.load(session)
	if err != nil {
		return resumable{}, err
	}
	if tr.cwd == "" {
		return resumable{}, errors.New("its folder was not recorded")
	}
	if fi, err := os.Stat(tr.cwd); err != nil || !fi.IsDir() {
		return resumable{}, errors.New("its folder is gone: " + tilde(tr.cwd))
	}
	return resumable{sessionID(path), tr.cwd}, nil
}

// sessionID reads the id from a session file's path, which is <id>.jsonl or, for
// Copilot, <id>/events.jsonl.
func sessionID(path string) string {
	if filepath.Base(path) == "events.jsonl" {
		return filepath.Base(filepath.Dir(path))
	}
	return strings.TrimSuffix(filepath.Base(path), ".jsonl")
}
