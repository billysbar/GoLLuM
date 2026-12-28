package main

import (
	"context"
	"fmt"
	"hash/fnv"
	"os/exec"
	"path/filepath"
	"strings"
	"sync"
	"time"

	"github.com/charmbracelet/lipgloss"
)

// place is where a session is working: a git checkout, or else just a folder.
type place struct {
	name    string // of the repo, which a worktree shares with its main checkout
	branch  string // empty outside git
	changed int    // files with uncommitted changes; -1 if that took too long
	top     string // folder that holds the checkout
}

const (
	placeEvery   = 5 * time.Second
	placeTimeout = 2 * time.Second
	placeRest    = 20 // a slow repo is left alone for this many times as long as it took
)

// repoColours can all be read on a light and a dark background, and none is one
// that already means something here.
var repoColours = []string{"33", "30", "99", "170", "64", "162", "130"}

// repoColour is the same for a name in every window, whichever case it is typed in,
// as macOS allows any. Two names can share one.
func repoColour(name string) string {
	h := fnv.New32a()
	_, _ = h.Write([]byte(strings.ToLower(name)))
	return repoColours[h.Sum32()%uint32(len(repoColours))]
}

func repoStyle(name string) lipgloss.Style {
	return lipgloss.NewStyle().Foreground(lipgloss.Color(repoColour(name))).Bold(true)
}

// marks is what follows the name: a star for uncommitted changes, then the branch,
// which may be cut off.
func (p place) marks() string {
	if p.changed > 0 {
		return "* " + p.branch
	}
	return " " + p.branch
}

// findPlace asks git about a folder. It is false if that is not in a checkout.
func findPlace(ctx context.Context, dir string) (place, bool) {
	ctx, cancel := context.WithTimeout(ctx, placeTimeout)
	defer cancel()
	git := func(args ...string) (string, error) {
		// Without optional locks, so that this never gets in the way of the agent's git.
		// A repo's own config can name an fsmonitor to run, and nobody may have said
		// yet that this folder is trusted.
		c := exec.CommandContext(ctx, "git", append([]string{"--no-optional-locks", "-c", "core.fsmonitor=false", "-C", dir}, args...)...)
		c.WaitDelay = time.Second
		out, err := c.Output()
		return strings.TrimRight(string(out), "\n"), err
	}
	out, err := git("rev-parse", "--path-format=absolute", "--show-toplevel", "--git-common-dir")
	top, common, ok := strings.Cut(out, "\n")
	if err != nil || !ok {
		return place{}, false
	}
	p := place{name: strings.TrimSuffix(filepath.Base(common), ".git"), top: top}
	if p.name == "" { // the usual .git folder inside the checkout
		p.name = filepath.Base(filepath.Dir(common))
	}
	p.name = oneLine(clean(p.name))
	if p.branch, err = git("symbolic-ref", "--quiet", "--short", "HEAD"); err != nil {
		p.branch = "detached"
		if at, err := git("rev-parse", "--short", "HEAD"); err == nil {
			p.branch = "detached at " + at
		}
	}
	p.branch = clean(p.branch)
	if out, err = git("status", "--porcelain"); err != nil {
		p.changed = -1
	} else if out != "" {
		p.changed = strings.Count(out, "\n") + 1
	}
	return p, true
}

// places remembers what git said for a while. It is safe for concurrent use.
type places struct {
	mu   sync.Mutex
	seen map[string]seenPlace
}

type seenPlace struct {
	place place
	repo  bool
	until time.Time
}

func (ps *places) find(ctx context.Context, dir string) (place, bool) {
	ps.mu.Lock()
	was, ok := ps.seen[dir]
	ps.mu.Unlock()
	start := time.Now()
	if ok && start.Before(was.until) {
		return was.place, was.repo
	}
	p, repo := findPlace(ctx, dir)
	took := time.Since(start)
	ps.mu.Lock()
	defer ps.mu.Unlock()
	if ps.seen == nil {
		ps.seen = map[string]seenPlace{}
	}
	ps.seen[dir] = seenPlace{p, repo, time.Now().Add(max(placeEvery, placeRest*took))}
	return p, repo
}

// of finds where a session works, given the folders it may be in, best first. The
// first one in a checkout wins, as agents wander off into temporary folders and
// delete worktrees they were in. Without any it is the last folder.
func (ps *places) of(ctx context.Context, dirs ...string) place {
	var p place
	for _, dir := range dirs {
		if dir == "" {
			continue
		}
		if found, ok := ps.find(ctx, dir); ok {
			return found
		}
		p = place{name: oneLine(clean(filepath.Base(tilde(dir)))), top: dir}
	}
	return p
}

// showPlace puts a session's repo in the status bar of the tmux this runs in.
func showPlace(p place) error {
	// Doubled so that tmux never reads a name as a style.
	text := func(s string, n int) string { return strings.ReplaceAll(ansiCut(s, n), "#", "##") }
	marks := ""
	if p.branch != "" {
		marks = " " + text(p.branch, 40)
	}
	if p.changed > 0 {
		marks += fmt.Sprintf(" · %d changed", p.changed)
	}
	for _, set := range [][2]string{
		{"@repo_colour", "colour" + repoColour(p.name)}, {"@repo", text(p.name, 30)}, {"@repo_marks", marks},
	} {
		if err := tmux("", "set-option", "-g", "--", set[0], set[1]); err != nil {
			return err
		}
	}
	return nil
}
