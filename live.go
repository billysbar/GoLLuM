package main

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"sync"
	"syscall"
	"time"
)

// liveState says who has to act next, most urgent first.
type liveState int

const (
	needsYou liveState = iota // it cannot go on without an answer
	working
	yourTurn // it has finished
	closed   // it is not open any more
)

var liveGroups = []string{"Needs you", "Working", "Your turn", "Recently closed"}

// liveSession is a session open right now, in any window or in the background.
type liveSession struct {
	id     string
	name   string
	where  place
	agent  *agent
	state  liveState
	since  time.Time
	detail string   // what it waits for, is doing or said last
	turn   *turn    // the latest; nil before the first prompt
	begun  bool     // it has a transcript, so its agent has been let into its folder
	recap  string   // Claude Code's note of where it had got to, if any
	noted  string   // when that was
	note   note     // the user's own
	dirs   []string // it may be working in, best first
	pid    int
	job    string // set for a background session, which has no window
	home   string // folder to resume it in, set for a closed one
	tty    string // terminal it is shown in, if that is known already
}

// listing is one entry of "claude agents --json".
type listing struct {
	PID        int    `json:"pid"`
	ID         string `json:"id"`
	SessionID  string `json:"sessionId"`
	CWD        string `json:"cwd"`
	Kind       string `json:"kind"`
	Name       string `json:"name"`
	Status     string `json:"status"` // of the process: idle, busy or waiting
	State      string `json:"state"`  // of a background session's task
	WaitingFor string `json:"waitingFor"`
	StartedAt  int64  `json:"startedAt"`
}

func (l listing) state() liveState {
	switch {
	case l.Status == "waiting":
		return needsYou
	case l.State == "blocked":
		// Claude Code also says this of one that only waits for its first prompt.
		if claudeTranscript(l.SessionID) == "" {
			return yourTurn
		}
		return needsYou
	case l.State == "working" || l.Status == "busy":
		return working
	}
	return yourTurn
}

// listClaude asks Claude Code for its open sessions. Every GoLLuM window does so,
// so they share an answer that is no older than maxAge.
func listClaude(ctx context.Context, maxAge time.Duration) ([]listing, error) {
	cache := ""
	if os.Getenv(claude.homeEnv) == "" { // another home has other sessions
		cache, _ = dataPath("live.json")
	}
	if st, err := os.Stat(cache); err == nil && time.Since(st.ModTime()) < maxAge {
		if b, err := os.ReadFile(cache); err == nil {
			if out, err := parseListing(b); err == nil {
				return out, nil
			}
		}
	}
	ctx, cancel := context.WithTimeout(ctx, 10*time.Second)
	defer cancel()
	b, err := exec.CommandContext(ctx, claude.bin, "agents", "--json").Output()
	if errors.Is(err, exec.ErrNotFound) {
		return nil, nil // only Copilot is installed
	}
	if err != nil {
		debugf("list sessions: %v", err)
		return nil, listingFailed(err)
	}
	out, err := parseListing(b)
	if err != nil {
		debugf("list sessions: %v", err)
	}
	if err == nil && cache != "" && os.MkdirAll(filepath.Dir(cache), 0o700) == nil {
		_ = writeAtomic(cache, b) // without it the next window asks for itself
	}
	return out, err
}

func parseListing(b []byte) ([]listing, error) {
	var out []listing
	if err := json.Unmarshal(b, &out); err != nil {
		return nil, listingFailed(err)
	}
	return out, nil
}

// listingFailed begins with what to do, as the end may be cut off. Versions without
// this command fail in different ways.
func listingFailed(err error) error {
	return fmt.Errorf("if this does not go away, update %s: %s agents --json: %w", claude.name, claude.bin, err)
}

// window is a running GoLLuM, found through the folder it keeps while it runs.
type window struct {
	sock    string
	path    string    // transcript of the session it shows
	started time.Time // when that session last (re)started
}

func openWindows() []window {
	files, _ := filepath.Glob(filepath.Join(globEscape(os.TempDir()), "gollum-*", "session"))
	var out []window
	for _, f := range files {
		if !ownFolder(filepath.Dir(f), os.Getuid()) {
			continue
		}
		b, err := os.ReadFile(f)
		if err != nil {
			continue
		}
		st, err := os.Stat(f)
		if err != nil {
			continue
		}
		out = append(out, window{filepath.Join(filepath.Dir(f), "tmux.sock"), string(b), st.ModTime()})
	}
	return out
}

// ownFolder reports whether a user made a folder themselves. On Linux everyone shares
// the temporary folder, so another user could leave a made-up window there.
func ownFolder(dir string, uid int) bool {
	fi, err := os.Lstat(dir)
	if err != nil || !fi.IsDir() {
		return false
	}
	st, ok := fi.Sys().(*syscall.Stat_t)
	return ok && int(st.Uid) == uid
}

// tty is the terminal a window is shown in. It is empty for a folder left behind
// by a crash.
func (w window) tty(ctx context.Context) string {
	ctx, cancel := context.WithTimeout(ctx, 5*time.Second)
	defer cancel()
	out, err := exec.CommandContext(ctx, "tmux", "-S", w.sock, "list-clients", "-F", "#{client_tty}").Output()
	if err != nil {
		return ""
	}
	first, _, _ := strings.Cut(string(out), "\n")
	return strings.TrimSpace(first)
}

// watcher follows the transcripts of open sessions from one look to the next. It
// must not be used by two goroutines at once.
type watcher struct {
	seen   map[string]*transcript
	places places
}

func (w *watcher) read(path string) *transcript {
	tr := w.seen[path]
	if tr == nil {
		tr = &transcript{path: path}
		if w.seen == nil {
			w.seen = map[string]*transcript{}
		}
		w.seen[path] = tr
	}
	if _, err := tr.poll(); err != nil { // what was read before is still worth showing
		debugf("read session: %v", err)
	}
	return tr
}

// look finds the open sessions. An error still comes with what could be found.
func (w *watcher) look(ctx context.Context, maxAge time.Duration) ([]liveSession, error) {
	listed, err := listClaude(ctx, maxAge)
	used := map[string]bool{}
	var out []liveSession
	for _, l := range listed {
		s := liveSession{
			id: l.SessionID, name: clean(l.Name), agent: claude,
			state: l.state(), since: time.UnixMilli(l.StartedAt), pid: l.PID, dirs: []string{l.CWD},
		}
		if l.Kind == "background" {
			s.job = l.ID
		}
		if path := claudeTranscript(l.SessionID); path != "" {
			used[path] = true
			s.describe(w.read(path))
		}
		// The transcript can be behind, and then does not show the call in question.
		if s.state == needsYou && l.WaitingFor != "" && (l.WaitingFor != "permission prompt" || !s.asking()) {
			s.detail = "Waiting for: " + clean(l.WaitingFor)
		}
		out = append(out, s)
	}
	for _, s := range w.copilots(ctx) {
		used[s.path] = true
		out = append(out, s.liveSession)
	}
	for path := range w.seen {
		if !used[path] {
			delete(w.seen, path)
		}
	}
	w.locate(ctx, out)
	notes, noteErr := loadNotes()
	for i := range out {
		out[i].note = notes[out[i].id]
	}
	if err == nil {
		err = noteErr
	}
	slices.SortStableFunc(out, func(a, b liveSession) int {
		if a.state != b.state {
			return int(a.state - b.state)
		}
		return b.since.Compare(a.since)
	})
	return out, err
}

// locate finds the repo each session works in, all at once as one can be slow.
func (w *watcher) locate(ctx context.Context, rows []liveSession) {
	var wg sync.WaitGroup
	for i := range rows {
		wg.Go(func() { rows[i].where = w.places.of(ctx, rows[i].begun, rows[i].dirs...) })
	}
	wg.Wait()
}

type copilotSession struct {
	liveSession
	path string
}

// copilots finds Copilot sessions: those in GoLLuM's own windows, then any others.
func (w *watcher) copilots(ctx context.Context) []copilotSession {
	var out []copilotSession
	found := map[string]bool{}
	add := func(path string, started time.Time, tty string) {
		tr := w.read(path)
		s := liveSession{
			id: sessionID(path), agent: copilot,
			state: copilotState(tr, started), since: started, tty: tty,
		}
		if len(tr.turns) > 0 {
			s.name = oneLine(tr.turns[0].prompt)
		}
		s.describe(tr)
		if len(tr.asks) > 0 {
			s.detail = "Allow: " + oneLine(tr.asks[0].what)
		}
		found[s.id] = true
		out = append(out, copilotSession{s, path})
	}
	for _, win := range openWindows() {
		if filepath.Base(win.path) != "events.jsonl" {
			continue
		}
		if tty := win.tty(ctx); tty != "" {
			add(win.path, win.started, tty)
		}
	}
	others := slices.DeleteFunc(openCopilots(ctx), func(p copilotProcess) bool { return found[sessionID(p.path)] })
	if len(others) == 0 {
		return out
	}
	// A window learns at the next prompt that its session was changed with /resume, but
	// the lock moves at once. Do not list the window a second time until then.
	ours := paneWindows(ctx)
	for _, p := range others {
		if _, ok := ours[p.tty]; !ok {
			add(p.path, p.started, p.tty)
		}
	}
	return out
}

// copilotProcess is a running Copilot and a session it has open.
type copilotProcess struct {
	path    string // transcript of the session
	pid     int
	started time.Time // when it opened the session
	tty     string
}

// openCopilots finds the sessions open in any Copilot with a terminal, from the
// inuse.<pid>.lock it keeps in a session's folder. That is not documented, so a new
// version may stop doing it. A lock is left behind if Copilot is killed.
func openCopilots(ctx context.Context) []copilotProcess {
	root, err := copilot.root()
	if err != nil {
		return nil
	}
	locks, _ := filepath.Glob(filepath.Join(globEscape(root), "*", "inuse.*.lock"))
	var found []copilotProcess
	var pids []string
	for _, lock := range locks {
		id := strings.TrimSuffix(strings.TrimPrefix(filepath.Base(lock), "inuse."), ".lock")
		pid, err := strconv.Atoi(id)
		if err != nil || pid <= 1 || syscall.Kill(pid, 0) != nil {
			continue
		}
		path := filepath.Join(filepath.Dir(lock), "events.jsonl")
		if _, err := os.Stat(path); err != nil {
			continue // nothing typed yet
		}
		st, err := os.Stat(lock)
		if err != nil {
			continue
		}
		found = append(found, copilotProcess{path: path, pid: pid, started: st.ModTime()})
		pids = append(pids, strconv.Itoa(pid))
	}
	if len(found) == 0 {
		return nil
	}
	ctx, cancel := context.WithTimeout(ctx, 5*time.Second)
	defer cancel()
	// It fails if any of them has just ended, but still prints the others.
	out, _ := exec.CommandContext(ctx, "ps", "-o", "pid=,tty=,command=", "-p", strings.Join(pids, ",")).Output()
	ttys := map[int]string{}
	for line := range strings.Lines(string(out)) {
		f := strings.Fields(line)
		// Another program may have been given the number of one that was killed.
		if len(f) < 3 || strings.HasPrefix(f[1], "?") || !strings.Contains(strings.Join(f[2:], " "), copilot.bin) {
			continue
		}
		if pid, err := strconv.Atoi(f[0]); err == nil {
			ttys[pid] = "/dev/" + f[1]
		}
	}
	for i := range found {
		found[i].tty = ttys[found[i].pid]
	}
	return slices.DeleteFunc(found, func(p copilotProcess) bool { return p.tty == "" })
}

// paneWindows finds GoLLuM's windows by the terminals of the panes inside them. Unlike
// openWindows, it includes those that do not know their session yet.
func paneWindows(ctx context.Context) map[string]window {
	ctx, cancel := context.WithTimeout(ctx, 5*time.Second)
	defer cancel()
	socks, _ := filepath.Glob(filepath.Join(globEscape(os.TempDir()), "gollum-*", "tmux.sock"))
	out := map[string]window{}
	for _, sock := range socks {
		if !ownFolder(filepath.Dir(sock), os.Getuid()) {
			continue
		}
		ttys, err := exec.CommandContext(ctx, "tmux", "-S", sock, "list-panes", "-a", "-F", "#{pane_tty}").Output()
		if err != nil {
			continue // left behind by a crash
		}
		for _, tty := range strings.Fields(string(ttys)) {
			out[tty] = window{sock: sock}
		}
	}
	return out
}

func copilotState(tr *transcript, started time.Time) liveState {
	if len(tr.turns) == 0 {
		return yourTurn
	}
	t := tr.current()
	switch pending := t.pending(); {
	case t.done || !t.last.After(started): // the second is left over from before a resume
		return yourTurn
	case len(tr.asks) > 0 || pending != nil && pending.tool == "ask_user":
		return needsYou
	}
	return working
}

// pending is the first tool call without a result.
func (t *turn) pending() *item {
	for i := range t.items {
		if t.items[i].kind == itemTool && !t.items[i].done {
			return &t.items[i]
		}
	}
	return nil
}

// describe fills in what the transcript knows. It copies the turn, because the
// transcript goes on changing in the background.
func (s *liveSession) describe(tr *transcript) {
	s.begun = true
	s.dirs = append([]string{tr.dir, tr.cwd}, s.dirs...)
	s.recap, s.noted = tr.recap.text, tr.recapHeading(time.Now())
	if len(tr.turns) == 0 {
		return
	}
	t := *tr.current()
	t.items = slices.Clone(t.items)
	s.turn = &t
	if !t.last.IsZero() {
		s.since = t.last
	}
	switch s.state {
	case needsYou:
		if s.asking() {
			it := t.pending()
			s.detail = "Allow " + it.tool + ": " + it.text
			if it.tool == "ask_user" {
				s.detail = it.text
			}
			return
		}
	case working:
		s.since, s.detail = t.busyFrom, t.prompt
		return
	}
	s.detail = t.prompt
	if said := closing(&t); len(said) > 0 {
		s.detail = said[len(said)-1]
	}
}

// asking reports whether the transcript shows what a session wants to do.
func (s *liveSession) asking() bool {
	if s.turn == nil {
		return false
	}
	it := s.turn.pending()
	return it != nil && it.text != ""
}

func claudeTranscript(id string) string {
	root, err := claude.root()
	if err != nil || id == "" || strings.ContainsAny(id, `/\`) {
		return ""
	}
	found, _ := filepath.Glob(filepath.Join(globEscape(root), "*", globEscape(id)+".jsonl"))
	if len(found) == 0 {
		return "" // nothing typed yet
	}
	return found[0]
}

// othersNeedYou counts the sessions waiting for an answer, leaving out one. It
// reads no Claude Code transcripts, as it runs all the time.
func (w *watcher) othersNeedYou(ctx context.Context, except string) (int, error) {
	listed, err := listClaude(ctx, liveCountEvery)
	n := 0
	for _, l := range listed {
		if l.state() == needsYou && l.SessionID != except {
			n++
		}
	}
	for _, s := range w.copilots(ctx) {
		if s.state == needsYou && s.id != except {
			n++
		}
	}
	return n, err
}

// liveCountEvery is how often a window counts the others that need you.
const liveCountEvery = 5 * time.Second

// showNeed puts the count in the status bar of the tmux this runs in.
func showNeed(n int) error {
	text := ""
	switch {
	case n == 1:
		text = "1 other needs you"
	case n > 1:
		text = fmt.Sprintf("%d others need you", n)
	}
	return exec.Command("tmux", "set-option", "-g", "@need", text).Run()
}

// focusScript brings the iTerm2 tab showing a terminal to the front. Asking
// whether it is running keeps the script from starting it.
const focusScript = `on run argv
	if application id "com.googlecode.iterm2" is not running then return "none"
	tell application id "com.googlecode.iterm2"
		repeat with w in windows
			repeat with t in tabs of w
				repeat with s in sessions of t
					if tty of s is item 1 of argv then
						select s
						select t
						select w
						activate
						return "ok"
					end if
				end repeat
			end repeat
		end repeat
	end tell
	return "none"
end run`

// openSession finds a session if it is open right now. If the agent cannot say, it
// counts as not open.
func openSession(ctx context.Context, a *agent, id string) (liveSession, bool) {
	s := liveSession{id: id, agent: a}
	if a == claude {
		listed, _ := listClaude(ctx, time.Second)
		for _, l := range listed {
			if l.SessionID == id {
				s.pid = l.PID
				if l.Kind == "background" {
					s.job = l.ID
				}
				return s, true
			}
		}
		return s, false
	}
	for _, w := range openWindows() {
		if sessionID(w.path) == id {
			if s.tty = w.tty(ctx); s.tty != "" {
				return s, true
			}
		}
	}
	for _, p := range openCopilots(ctx) {
		if sessionID(p.path) != id {
			continue
		}
		s.tty = p.tty
		if w, ok := paneWindows(ctx)[p.tty]; ok {
			s.tty = w.tty(ctx) // the terminal around the pane
		}
		return s, true
	}
	return s, false
}

// goThere shows the window a session is open in.
func (s liveSession) goThere(ctx context.Context) error {
	tty := s.tty
	for _, w := range openWindows() {
		if tty == "" && sessionID(w.path) == s.id {
			tty = w.tty(ctx)
		}
	}
	if tty == "" && s.pid > 0 {
		out, err := exec.CommandContext(ctx, "ps", "-o", "tty=", "-p", strconv.Itoa(s.pid)).Output()
		if name := strings.TrimSpace(string(out)); err == nil && name != "" && !strings.HasPrefix(name, "?") {
			tty = "/dev/" + name
		}
	}
	if tty == "" {
		return errors.New("its window was not found")
	}
	front, done, err := goToPane(ctx, tty)
	if done || err != nil {
		return err
	}
	// Long enough to answer when macOS asks whether this is allowed.
	ctx, cancel := context.WithTimeout(ctx, time.Minute)
	defer cancel()
	var problem bytes.Buffer
	c := exec.CommandContext(ctx, "osascript", "-e", focusScript, front)
	c.Stderr = &problem
	out, err := c.Output()
	switch {
	case errors.Is(err, exec.ErrNotFound) && front != tty:
		return errors.New("your other tmux window shows it now, but only iTerm2 windows can be brought to the front")
	case errors.Is(err, exec.ErrNotFound):
		return errors.New("only windows of iTerm2 or your own tmux can be switched to")
	case err != nil:
		return errors.New(oneLine(problem.String() + " " + err.Error()))
	case strings.TrimSpace(string(out)) != "ok":
		return errors.New("it is not in a window of iTerm2 or your own tmux")
	}
	return nil
}
