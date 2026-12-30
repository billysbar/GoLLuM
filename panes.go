package main

import (
	"context"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"time"
)

// userPane is a pane of a tmux that the user runs themselves, not one of GoLLuM's own.
type userPane struct{ sock, tty, id, session string }

func (p userPane) tmux(ctx context.Context, args ...string) (string, error) {
	ctx, cancel := context.WithTimeout(ctx, 2*time.Second)
	defer cancel()
	out, err := exec.CommandContext(ctx, "tmux", append([]string{"-S", p.sock}, tmuxArgs(args...)...)...).Output()
	return strings.TrimSpace(string(out)), err
}

// client is the terminal that shows the pane's session, the one last used if there are
// more. It is empty if none does.
func (p userPane) client(ctx context.Context) string {
	out, err := p.tmux(ctx, "list-clients", "-t", "="+p.session, "-F", "#{client_activity} #{client_tty}")
	if err != nil {
		return ""
	}
	_, tty, _ := strings.Cut(slices.Max(strings.Split(out, "\n")), " ") // the times are equally long
	return tty
}

// userPanes lists the panes of every tmux the user has, looking where tmux keeps its
// sockets. A pane in a group of sessions is listed once for each.
func userPanes(ctx context.Context) []userPane {
	tmp := os.Getenv("TMUX_TMPDIR")
	if tmp == "" {
		tmp = "/tmp"
	}
	var socks []string
	if dir := filepath.Join(tmp, "tmux-"+strconv.Itoa(os.Getuid())); ownFolder(dir, os.Getuid()) {
		socks, _ = filepath.Glob(filepath.Join(globEscape(dir), "*"))
	}
	if own, _ := around(); own != "" && !isOurs(own) && !slices.Contains(socks, own) {
		socks = append(socks, own) // started with -S
	}
	var out []userPane
	for _, sock := range socks {
		list, err := userPane{sock: sock}.tmux(ctx, "list-panes", "-a", "-F", "#{pane_tty} #{pane_id} #{session_name}")
		if err != nil {
			continue // left behind by a tmux that has ended
		}
		for _, line := range strings.Split(list, "\n") {
			if f := strings.SplitN(line, " ", 3); len(f) == 3 {
				out = append(out, userPane{sock, f[0], f[1], f[2]})
			}
		}
	}
	return out
}

// around is the tmux and the pane that this runs in.
func around() (sock, pane string) {
	sock, _, _ = strings.Cut(os.Getenv("TMUX"), ",")
	return sock, os.Getenv("TMUX_PANE")
}

// isOurs reports whether a tmux is the private one around an agent.
func isOurs(sock string) bool {
	return filepath.Base(sock) == "tmux.sock" && windowFolder.MatchString(filepath.Base(filepath.Dir(sock)))
}

// goToPane shows the pane of the user's own tmux that has a terminal. If that takes no
// more than moving the terminal this runs in, it is done. Otherwise it returns the
// terminal to bring to the front, which is the same one if it is not in a tmux.
func goToPane(ctx context.Context, tty string) (front string, done bool, err error) {
	panes := userPanes(ctx)
	i := slices.IndexFunc(panes, func(p userPane) bool { return p.tty == tty })
	if i < 0 {
		return tty, false, nil
	}
	to := panes[i]

	sock, pane := around()
	here := ""
	if isOurs(sock) {
		here = window{sock: sock}.tty(ctx)
	}
	for _, p := range panes {
		if p.sock != to.sock || p.tty != here && (p.sock != sock || p.id != pane) {
			continue
		}
		if c := p.client(ctx); c != "" {
			if _, err := to.tmux(ctx, "switch-client", "-c", c, "-t", to.id); err != nil {
				return "", false, fmt.Errorf("tmux could not switch to it: %w", err)
			}
			return "", true, nil
		}
	}

	c := to.client(ctx)
	if c == "" {
		return "", false, errors.New("no window shows it: run tmux attach -t " + shellQuote(tmuxArgs(clean(to.session))[0]))
	}
	for _, cmd := range []string{"select-window", "select-pane"} {
		if _, err := to.tmux(ctx, cmd, "-t", to.id); err != nil {
			return "", false, fmt.Errorf("tmux could not show it: %w", err)
		}
	}
	return c, false, nil
}
