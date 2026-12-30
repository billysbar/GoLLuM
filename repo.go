package main

import (
	"context"
	"errors"
	"fmt"
	"hash/fnv"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/charmbracelet/lipgloss"
)

// place is where a session is working: a git checkout, or else just a folder.
type place struct {
	name    string // of the repo, which a worktree shares with its main checkout
	branch  string // empty outside git
	changed int    // files with uncommitted changes; -1 if git could not say in time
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
//
// A repo's own config can name programs for git to run, and a folder that came from
// someone else may hold one. So changed files, which need more than reading names, are
// counted only in a trusted folder: one where an agent has started, as it asks first.
func findPlace(ctx context.Context, dir string, trusted bool) (place, bool) {
	ctx, cancel := context.WithTimeout(ctx, placeTimeout)
	defer cancel()
	var env []string
	git := func(args ...string) (string, error) {
		// Without optional locks, so that this never gets in the way of the agent's git.
		c := exec.CommandContext(ctx, "git", append([]string{"--no-optional-locks", "-c", "core.fsmonitor=false", "-C", dir}, args...)...)
		c.Env = append(append(os.Environ(), "GIT_NO_LAZY_FETCH=1"), env...)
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
	if !trusted {
		return p, true
	}
	// The agent may have gone on to a folder nobody was asked about, so be careful here too.
	// A submodule has a config of its own, and git would look for changes inside it.
	if env, err = withoutFilters(git); err == nil {
		out, err = git("status", "--porcelain", "--ignore-submodules=dirty")
	}
	if err != nil {
		debugf("count changed files: %v", err)
		p.changed = -1
	} else if out != "" {
		p.changed = strings.Count(out, "\n") + 1
	}
	return p, true
}

// withoutFilters is an environment in which git runs no filter that a repo's own config
// names. The user's own, such as Git LFS, are kept. The names go in the environment, as
// one with "=" in it would be misread after -c.
func withoutFilters(git func(...string) (string, error)) ([]string, error) {
	out, err := git("config", "--show-scope", "--includes", "-z", "--name-only", "--get-regexp", `^filter\.`)
	var exit *exec.ExitError
	if errors.As(err, &exit) && exit.ExitCode() == 1 {
		return nil, nil // there are none
	}
	if err != nil {
		return nil, err
	}
	n, _ := strconv.Atoi(os.Getenv("GIT_CONFIG_COUNT")) // the user may have set some
	var env []string
	seen := map[string]bool{}
	f := strings.Split(out, "\x00")
	for i := 0; i+1 < len(f); i += 2 {
		scope, key := f[i], f[i+1]
		name := key[:max(strings.LastIndexByte(key, '.'), 0)]
		if scope != "local" && scope != "worktree" || seen[name] {
			continue
		}
		seen[name] = true
		for _, off := range [][2]string{{".clean", ""}, {".process", ""}, {".required", "false"}} {
			env = append(env, fmt.Sprintf("GIT_CONFIG_KEY_%d=%s%s", n, name, off[0]), fmt.Sprintf("GIT_CONFIG_VALUE_%d=%s", n, off[1]))
			n++
		}
	}
	return append(env, fmt.Sprintf("GIT_CONFIG_COUNT=%d", n)), nil
}

// places remembers what git said for a while. It is safe for concurrent use.
type places struct {
	mu   sync.Mutex
	seen map[placeKey]seenPlace
}

type placeKey struct {
	dir     string
	trusted bool
}

type seenPlace struct {
	place place
	repo  bool
	until time.Time
}

func (ps *places) find(ctx context.Context, dir string, trusted bool) (place, bool) {
	key := placeKey{dir, trusted}
	ps.mu.Lock()
	was, ok := ps.seen[key]
	ps.mu.Unlock()
	start := time.Now()
	if ok && start.Before(was.until) {
		return was.place, was.repo
	}
	p, repo := findPlace(ctx, dir, trusted)
	took := time.Since(start)
	ps.mu.Lock()
	defer ps.mu.Unlock()
	if ps.seen == nil {
		ps.seen = map[placeKey]seenPlace{}
	}
	ps.seen[key] = seenPlace{p, repo, time.Now().Add(max(placeEvery, placeRest*took))}
	return p, repo
}

// of finds where a session works, given the folders it may be in, best first. The
// first one in a checkout wins, as agents wander off into temporary folders and
// delete worktrees they were in. Without any it is the last folder.
// See findPlace for trusted.
func (ps *places) of(ctx context.Context, trusted bool, dirs ...string) place {
	var p place
	for _, dir := range dirs {
		if dir == "" {
			continue
		}
		if found, ok := ps.find(ctx, dir, trusted); ok {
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
		marks += " · " + plural(p.changed, "file") + " changed"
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
