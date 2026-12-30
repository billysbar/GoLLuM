package main

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"os/signal"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
	"syscall"
	"time"

	"github.com/charmbracelet/x/term"
)

// Each launch gets its own tmux server, so the user's tmux config and sessions
// are untouched and the agent inherits the current shell's environment.
// There is no prefix key: Ctrl-B belongs to the agent.
// Pane 0 is the history and pane 1 is the agent. The terminal's title is the one
// the agent gives its pane, which is the host name until it does.
//
// Unless the config asks for a split, the agent is zoomed while the history is closed,
// and the switch key opens and closes it. Selecting a pane ends any zoom, so the toggle
// after it always zooms.
func tmuxConf(a *agent, c config) string {
	k := c.Keys
	change := `if -F "#{pane_index}" "select-pane -t :.0" "select-pane -t :.1 ; resize-pane -Z"`
	zoomed := "#{&&:#{window_zoomed_flag},#{==:#{pane_index},0}}"
	hints := fmt.Sprintf("#{?pane_index,%[1]s history · %[3]s #{?window_zoomed_flag,split view,full window · %[4]s/%[5]s resize},%[1]s back to agent · %[2]s zoom · %[4]s/%[5]s resize} · %[6]s sessions",
		k.Switch, k.Zoom, k.Hide, k.Shrink, k.Grow, k.Live)
	few := fmt.Sprintf("#{?pane_index,%[1]s history,%[1]s back to agent} · %[2]s sessions", k.Switch, k.Live)
	if c.Split {
		change, zoomed = "select-pane -t :.+", "window_zoomed_flag"
		hints = fmt.Sprintf("%s switch · %s zoom · %s hide history · %s/%s resize · %s sessions",
			k.Switch, k.Zoom, k.Hide, k.Shrink, k.Grow, k.Live)
		few = fmt.Sprintf("%s switch · %s sessions", k.Switch, k.Live)
	}
	// In a narrow window tmux would cut the hints off in the middle of a word, so show
	// fewer when they do not fit beside the left side. The 2 is a space at each end.
	right := k.Live
	for _, h := range []string{"#{@hints_one}", "#{E:@hints_few}", "#{E:@hints}"} {
		right = "#{?#{e|<=|:#{e|+|:#{w:#{E:status-left}},#{e|+|:#{w:" + h + "},2}},#{client_width}}," + h + "," + right + "}"
	}
	right = "#{?@way_back,#{@way_back}," + right + "}"
	return fmt.Sprintf(`
set -g default-terminal "tmux-256color"
set -as terminal-features ",xterm*:RGB:extkeys"
set -g extended-keys on
set -g extended-keys-format csi-u
set -g allow-passthrough on
set -g set-clipboard on
set -g focus-events on
set -g escape-time 10
set -g history-limit 50000
set -g mouse on
set -g prefix None
bind -n %[1]s %[7]s
bind -n %[2]s resize-pane -Z
bind -n %[3]s if -F "#{window_zoomed_flag}" "resize-pane -Z" "select-pane -t :.1 ; resize-pane -Z"
bind -n %[4]s resize-pane -t :.0 -U 2
bind -n %[5]s resize-pane -t :.0 -D 2
set -g pane-border-style "fg=colour240"
set -g pane-active-border-style "fg=colour173"
set -g status-style "bg=default,fg=colour245"
set -g status-left "#[fg=colour173,bold] GoLLuM#[nobold] · #{?@need,#[fg=colour179#,bold]#{@need}#[fg=colour173#,nobold] · ,}#{?@repo,#[fg=#{@repo_colour}#,bold]#{@repo}#[fg=colour245#,nobold]#{@repo_marks},#{=/-40/…:@dir}}#[fg=colour173]#{?@note, · ✎ #{@note},} · %[6]s#{?%[8]s, (zoomed),} "
set -g status-left-length 110
set -g set-titles on
set -g set-titles-string "#{P:#{?#{==:#{pane_index},1},#{?#{==:#{pane_title},#{host}},%[6]s,#{pane_title}} · #{b:pane_current_path},}}"
set -g window-status-format ""
set -g window-status-current-format ""
set -g @hints "%[9]s"
set -g @hints_few "%[10]s"
set -g @hints_one "%[12]s sessions"
set -g status-right "%[11]s "
set -g status-right-length 100
`, k.Switch, k.Zoom, k.Hide, k.Shrink, k.Grow, a.name, change, zoomed, hints, few, right, k.Live)
}

// keepShare gives the agent its share again when the window changes size, as tmux gives
// the new lines to whichever pane it likes. Resizing a pane ends any zoom, so that is put
// back. The viewer changes the share when the border is moved.
const keepShare = `
set-hook -g window-resized {
  if -F "#{==:#{window_panes},2}" {
    run-shell -C "resize-pane -t gollum:.1 -y #{@agent_share}% #{?window_zoomed_flag,; resize-pane -Z -t gollum:,}"
  }
}
`

func setShare(pct int) []string {
	return []string{"set-option", "-g", "@agent_share", strconv.Itoa(pct)}
}

var tmuxVersion = regexp.MustCompile(`^tmux (\d+)\.(\d+)`)

// tmuxTooOld reads what "tmux -V" prints. Older ones refuse part of tmuxConf. One that
// is not a plain release, such as "tmux next-3.6" or "tmux master", is let through.
func tmuxTooOld(v string) bool {
	m := tmuxVersion.FindStringSubmatch(v)
	if m == nil {
		return false
	}
	major, _ := strconv.Atoi(m[1])
	minor, _ := strconv.Atoi(m[2])
	return major < 3 || major == 3 && minor < 5
}

func launch(a *agent, args []string) error {
	conf, err := loadConfig()
	if err != nil {
		return err
	}
	if err := a.installed(); err != nil {
		return err
	}
	if a.printsAndExits(args) || !term.IsTerminal(os.Stdout.Fd()) {
		return runPlain(a, args)
	}
	if _, err := exec.LookPath("tmux"); err != nil {
		return errors.New("tmux not found on PATH: install version 3.5 or newer")
	}
	if v, err := exec.Command("tmux", "-V").Output(); err == nil && tmuxTooOld(string(v)) {
		return fmt.Errorf("tmux 3.5 or newer is needed, and this is %s", oneLine(clean(string(v))))
	}
	if conf.Archive {
		if err := noticeArchive(); err != nil {
			return err
		}
	}
	// Survive the terminal window closing, so the deferred cleanup still runs.
	// The attached tmux client exits by itself when its terminal goes away.
	signal.Notify(make(chan os.Signal, 1), syscall.SIGHUP, syscall.SIGTERM)

	exe, err := os.Executable()
	if err != nil {
		return err
	}
	removeLeftovers(time.Now())
	dir, err := os.MkdirTemp("", "gollum-") // created 0700
	if err != nil {
		return err
	}
	defer os.RemoveAll(dir)

	state := filepath.Join(dir, "session")
	confFile := filepath.Join(dir, "tmux.conf")
	if err := os.WriteFile(confFile, []byte(tmuxConf(a, conf)+keepShare), 0o600); err != nil {
		return err
	}
	// A failing hook must never get in the way of a prompt.
	hook := shellQuote(exe) + " _hook " + a.bin + " " + shellQuote(state) + " || true"
	agentArgs, err := a.inject(dir, hook, args)
	if err != nil {
		return err
	}

	sock := filepath.Join(dir, "tmux.sock")
	private := func(args ...string) *exec.Cmd {
		c := exec.Command("tmux", append([]string{"-S", sock, "-f", confFile}, tmuxArgs(args...)...)...)
		// Allow launching from inside another tmux.
		for _, kv := range os.Environ() {
			if !strings.HasPrefix(kv, "TMUX=") && !strings.HasPrefix(kv, "TMUX_PANE=") {
				c.Env = append(c.Env, kv)
			}
		}
		return c
	}
	defer private("kill-server").Run() // no-op if it has already exited

	output := func(args ...string) (string, error) {
		out, err := private(args...).CombinedOutput()
		if err != nil {
			return "", fmt.Errorf("tmux %s: %s", args[0], strings.TrimSpace(string(out)))
		}
		return strings.TrimSpace(string(out)), nil
	}

	// tmux executes multi-word commands directly, without a shell.
	start := []string{"new-session", "-d", "-s", "gollum"}
	// Start at the real size, so that the panes do not change theirs at once.
	w, h, err := term.GetSize(os.Stdout.Fd())
	if err == nil && w > 0 && h > 0 {
		start = append(start, "-x", fmt.Sprint(w), "-y", fmt.Sprint(h))
	}
	if _, err := output(append(start, exe, "_view", state)...); err != nil {
		return err
	}
	// Tells windows apart. Set as an option so tmux never expands the path.
	if cwd, err := os.Getwd(); err == nil {
		// Shown until the viewer finds the repo.
		// Doubled so that #[...] in a name is not read as a style.
		if _, err := output("set-option", "-g", "@dir", strings.ReplaceAll(tilde(cwd), "#", "##")); err != nil {
			return err
		}
	}
	// The overview of every session, over this window. Set here rather than in the
	// file, which would need the command quoted a second time.
	for _, on := range []string{conf.Keys.Live, "MouseDown1StatusLeft"} {
		if _, err := output("bind-key", "-n", on, "display-popup", "-E", "-B", "-w", "95%", "-h", "90%",
			shellQuote(exe)+" _live "+shellQuote(state)); err != nil {
			return err
		}
	}
	size := loadLayout()
	split := []string{"split-window", "-v", "-l", fmt.Sprintf("%d%%", size.AgentPct),
		"-t", "gollum", "-P", "-F", "#{pane_id}"}
	if _, err := output(setShare(size.AgentPct)...); err != nil {
		return err
	}
	began := "open"
	if !historyOpen(conf, size, w, h) {
		began = "closed"
		split = append(split, "-Z")
	}
	if _, err := output("set-option", "-g", "@history_began", began); err != nil {
		return err
	}
	pane, err := output(append(append(split, exe, "_run", a.bin), agentArgs...)...)
	if err != nil {
		return err
	}
	// Leaving the agent closes everything; losing the viewer does not.
	if _, err := output("set-hook", "-g", "pane-exited",
		`if -F "#{==:#{hook_pane},`+pane+`}" "kill-session -t gollum"`); err != nil {
		return err
	}

	finish := func() error { return nil }
	if conf.Archive {
		finish = archiveInBackground(a, state)
	}
	attachArgs := []string{"attach-session", "-t", "gollum"}
	if noLanguage(os.Getenv) {
		attachArgs = append([]string{"-u"}, attachArgs...)
	}
	attach := private(attachArgs...)
	attach.Stdin, attach.Stdout, attach.Stderr = os.Stdin, os.Stdout, os.Stderr
	attachErr := attach.Run()
	// Still there only if the terminal was closed. Otherwise this has been done.
	if state, err := output("display-message", "-p", "-t", pane, historyState); err == nil {
		rememberHistory(state)
	}
	// The archive must never affect the session itself, only report afterwards.
	if err := finish(); err != nil {
		fmt.Fprintln(os.Stderr, "gollum: some history was not archived:", err)
	}
	return attachErr
}

var windowFolder = regexp.MustCompile(`^gollum-\d+$`)

// removeLeftovers deletes the folders of windows that were killed before they could do so,
// as the agent's settings in them may hold secrets. It takes only the user's own, a day
// old, that hold what launch puts there and whose tmux is gone.
func removeLeftovers(now time.Time) {
	files, _ := filepath.Glob(filepath.Join(globEscape(os.TempDir()), "gollum-*", "tmux.conf"))
	for _, f := range files {
		dir := filepath.Dir(f)
		st, err := os.Stat(f)
		if err != nil || now.Sub(st.ModTime()) < 24*time.Hour || !windowFolder.MatchString(filepath.Base(dir)) || !ownFolder(dir, os.Getuid()) {
			continue
		}
		ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
		err = exec.CommandContext(ctx, "tmux", "-S", filepath.Join(dir, "tmux.sock"), "has-session").Run()
		slow := ctx.Err() != nil
		cancel()
		var exit *exec.ExitError
		if slow || !errors.As(err, &exit) {
			continue // it answered, or there is no telling
		}
		if err := os.RemoveAll(dir); err != nil {
			debugf("leftover window: %v", err)
		}
	}
}

// noLanguage reports that the environment does not say which characters the terminal can
// show, as in many containers. tmux then takes it for one without UTF-8, and draws "_" for
// every symbol, though hardly any such terminal is left. It looks at the same variables.
func noLanguage(getenv func(string) string) bool {
	for _, k := range []string{"LC_ALL", "LC_CTYPE", "LANG"} {
		if v := getenv(k); v != "" {
			return v == "C" || v == "POSIX"
		}
	}
	return true
}

// minBoth is the least height at which a window starts with the history open.
const minBoth = 30

// historyOpen reports whether to start with the history above the agent: as the user
// last left it, unless the config or a small window decides.
func historyOpen(c config, l layout, width, height int) bool {
	return c.Split || !l.HistoryClosed && width >= minListW+minOutW && height >= minBoth
}

// historyState asks tmux, about the agent's pane, what rememberHistory needs to know. The
// history is closed while the agent is zoomed.
const historyState = "#{window_panes} #{@history_began} #{?#{&&:#{window_zoomed_flag},#{pane_active}},closed,open}"

// rememberHistory saves whether the history was open when a window ended, for the next
// one. It saves only a change, so that a small window, which began without it, does not
// count as a choice. Failing costs no more than that.
func rememberHistory(state string) {
	f := strings.Fields(state)
	if len(f) != 3 || f[0] != "2" || f[1] == f[2] {
		return
	}
	l := loadLayout()
	l.HistoryClosed = f[2] == "closed"
	_ = l.save()
}

// rememberHistoryHere does so from inside one of the window's panes.
func rememberHistoryHere() {
	if out, err := exec.Command("tmux", "display-message", "-p", "-t", agentPane, historyState).Output(); err == nil {
		rememberHistory(string(out))
	}
}

// archiveInBackground catches up while the agent runs. The returned function stops
// that and saves the session that has just ended.
func archiveInBackground(a *agent, state string) func() error {
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan error, 1)
	go func() {
		st, err := openStore(a)
		if err != nil {
			done <- err
			return
		}
		defer st.Close()
		_, err = st.sync(ctx, nil)
		done <- err
	}()
	return func() error {
		cancel()
		if err := <-done; err != nil {
			return err
		}
		path, err := os.ReadFile(state)
		if err != nil {
			return nil // no session was started
		}
		if _, err := os.Stat(string(path)); err != nil {
			return nil // nothing was typed
		}
		st, err := openStore(a)
		if err != nil {
			return err
		}
		defer st.Close()
		_, _, err = st.syncFile(string(path))
		return err
	}
}

// runPlain runs the agent by itself, for what has no session to show. Inside tmux its
// output would be gone as soon as it ended.
func runPlain(a *agent, args []string) error {
	c := exec.Command(a.bin, args...)
	c.Stdin, c.Stdout, c.Stderr = os.Stdin, os.Stdout, os.Stderr
	signal.Notify(make(chan os.Signal, 1), os.Interrupt, syscall.SIGQUIT) // for the agent to handle
	return c.Run()
}

// runAgent keeps the pane open if the agent fails straight away, so the reason
// can be read instead of vanishing with the window.
func runAgent(a *agent, args []string) error {
	// Ctrl-C reaches the whole foreground group; it is the agent's to handle.
	signal.Notify(make(chan os.Signal, 1), os.Interrupt, syscall.SIGQUIT)
	c := exec.Command(a.bin, args...)
	c.Stdin, c.Stdout, c.Stderr = os.Stdin, os.Stdout, os.Stderr
	start := time.Now()
	err := c.Run()
	rememberHistoryHere()
	if err != nil && time.Since(start) < 10*time.Second {
		fmt.Printf("\n%s stopped: %v\nPress Enter to close.", a.name, err)
		_, _ = os.Stdin.Read(make([]byte, 1))
	}
	return err
}

// takeSettings removes --settings from args and returns its contents.
func takeSettings(args []string) (settings []byte, rest []string, err error) {
	value := ""
	for i := 0; i < len(args); i++ {
		if args[i] == "--" {
			rest = append(rest, args[i:]...)
			break
		}
		if v, ok := strings.CutPrefix(args[i], "--settings="); ok {
			value = v
		} else if args[i] == "--settings" {
			if i+1 == len(args) {
				return nil, nil, errors.New("--settings needs a file or JSON")
			}
			i++
			value = args[i]
		} else {
			rest = append(rest, args[i])
		}
	}
	if value == "" || strings.HasPrefix(strings.TrimSpace(value), "{") {
		return []byte(value), rest, nil
	}
	settings, err = os.ReadFile(value)
	return settings, rest, err
}

// addHook adds a SessionStart hook to settings, keeping everything else.
func addHook(settings []byte, command string) ([]byte, error) {
	all := map[string]any{}
	if len(bytes.TrimSpace(settings)) > 0 {
		d := json.NewDecoder(bytes.NewReader(settings))
		d.UseNumber()
		if err := d.Decode(&all); err != nil {
			return nil, fmt.Errorf("--settings: %w", err)
		}
	}
	hooks, ok := all["hooks"].(map[string]any)
	if !ok {
		if all["hooks"] != nil {
			return nil, errors.New("--settings: hooks is not an object")
		}
		hooks = map[string]any{}
	}
	existing, ok := hooks["SessionStart"].([]any)
	if !ok && hooks["SessionStart"] != nil {
		return nil, errors.New("--settings: hooks.SessionStart is not a list")
	}
	hooks["SessionStart"] = append(existing, map[string]any{
		"hooks": []any{map[string]any{"type": "command", "command": command}},
	})
	all["hooks"] = hooks
	return json.Marshal(all)
}

func shellQuote(s string) string {
	return "'" + strings.ReplaceAll(s, "'", `'\''`) + "'"
}
