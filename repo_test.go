package main

import (
	"context"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func TestPlaces(t *testing.T) {
	root, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	for _, kv := range []string{"GIT_CONFIG_GLOBAL=/dev/null", "GIT_CONFIG_SYSTEM=/dev/null", "GIT_CEILING_DIRECTORIES=" + root,
		"GIT_AUTHOR_NAME=a", "GIT_AUTHOR_EMAIL=a@b.c", "GIT_COMMITTER_NAME=a", "GIT_COMMITTER_EMAIL=a@b.c"} {
		k, v, _ := strings.Cut(kv, "=")
		t.Setenv(k, v)
	}
	api, tree, plain := filepath.Join(root, "api"), filepath.Join(root, "tree"), filepath.Join(root, "plain")
	git := func(args ...string) {
		t.Helper()
		if out, err := exec.Command("git", append([]string{"-C", api}, args...)...).CombinedOutput(); err != nil {
			t.Fatalf("git %v: %v\n%s", args, err, out)
		}
	}
	for _, d := range []string{filepath.Join(api, "sub"), plain} {
		if err := os.MkdirAll(d, 0o700); err != nil {
			t.Fatal(err)
		}
	}
	at := func(want place, dirs ...string) {
		t.Helper()
		var ps places // with nothing remembered
		if got := ps.of(context.Background(), dirs...); got != want {
			t.Errorf("%v: got %+v, want %+v", dirs, got, want)
		}
	}
	git("init", "-q", "-b", "main")
	at(place{name: "api", branch: "main", top: api}, api) // no commits yet
	git("commit", "-q", "--allow-empty", "-m", "x")
	git("worktree", "add", "-q", "-b", "fix/a#1", tree)
	appendTo(t, filepath.Join(api, "one"), "1")
	appendTo(t, filepath.Join(api, "sub", "two"), "2")
	at(place{name: "api", branch: "main", changed: 2, top: api}, filepath.Join(api, "sub"))
	at(place{name: "api", branch: "fix/a#1", top: tree}, tree)
	at(place{name: "api", branch: "fix/a#1", top: tree}, "", plain, filepath.Join(root, "deleted"), tree, api)
	at(place{name: "plain", top: plain}, filepath.Join(root, "deleted"), plain)
	at(place{})
	ran := filepath.Join(root, "ran")
	hook := filepath.Join(root, "hook")
	if err := os.WriteFile(hook, []byte("#!/bin/sh\necho >"+ran+"\n"), 0o700); err != nil {
		t.Fatal(err)
	}
	git("config", "core.fsmonitor", hook)
	at(place{name: "api", branch: "main", changed: 2, top: api}, api)
	if _, err := os.Stat(ran); err == nil {
		t.Error("ran a program named by the repo")
	}
	git("checkout", "-q", "--detach")
	if p, _ := findPlace(context.Background(), api); !strings.HasPrefix(p.branch, "detached at ") {
		t.Errorf("detached: %+v", p)
	}

	var ps places
	first := ps.of(context.Background(), tree)
	appendTo(t, filepath.Join(tree, "new"), "1")
	if again := ps.of(context.Background(), tree); again != first {
		t.Errorf("asked git again at once: %+v", again)
	}
	seen := ps.seen[tree]
	seen.until = time.Time{}
	ps.seen[tree] = seen
	if later := ps.of(context.Background(), tree); later.changed != 1 {
		t.Errorf("never asked git again: %+v", later)
	}
}

// Options hold text that tmux would otherwise act on.
func TestShowPlace(t *testing.T) {
	dir := liveWorld(t, "")
	script(t, "tmux", `printf '%s|' "$@" >>"$HOME/sent"; echo >>"$HOME/sent"`)
	if err := showPlace(place{name: "#[fg=red]x", branch: "a#1;", changed: 3}); err != nil {
		t.Fatal(err)
	}
	if err := showPlace(place{name: "x", branch: "main", changed: 1}); err != nil {
		t.Fatal(err)
	}
	b, _ := os.ReadFile(filepath.Join(dir, "sent"))
	for _, want := range []string{"|@repo|##[fg=red]x|", "|@repo_marks| a##1; · 3 files changed|", "|@repo_marks| main · 1 file changed|"} {
		if !strings.Contains(string(b), want) {
			t.Errorf("no %q in\n%s", want, b)
		}
	}
}
