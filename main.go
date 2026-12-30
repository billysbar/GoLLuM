// GoLLuM (Go + LLM) shows where you were in every open Claude Code and Copilot CLI
// session, and keeps a searchable archive. It only ever reads the agents' own files.
package main

import (
	"cmp"
	"context"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"runtime/debug"
	"strings"
)

const usage = `GoLLuM is Go + LLM: remember where you were in every AI coding session.

gollum [args...]            start Claude Code with its history above it
gollum browse               browse, search and resume archived sessions
gollum sync                 update the archive now
gollum live                 every open session, those that need you first; also F7

gollum forget <session id>  delete one session from the archive; also D in browse

gollum copilot [args...]    the same for Copilot CLI, with its own archive
gollum copilot browse       (also sync and forget)

gollum view <file.jsonl>    open one session file from either
gollum --version            the version of GoLLuM, not of the agent

Set GOLLUM_AGENT=copilot to make Copilot the default; "gollum claude ..."
then picks Claude Code.`

// version is set when a release is built.
var version string

// versionLine falls back to the commit, which Go records in other builds.
func versionLine() string {
	v := version
	if info, ok := debug.ReadBuildInfo(); v == "" && ok {
		v = info.Main.Version
	}
	return "gollum " + cmp.Or(v, "(unknown version)")
}

func main() {
	if err := run(os.Args[1:]); err != nil {
		var exit *exec.ExitError
		if errors.As(err, &exit) {
			os.Exit(max(exit.ExitCode(), 1))
		}
		fmt.Fprintln(os.Stderr, "gollum:", err)
		os.Exit(1)
	}
}

func run(args []string) error {
	a, args, typed, err := pickAgent(args, os.Getenv("GOLLUM_AGENT"))
	if err != nil {
		return err
	}
	if len(args) == 0 {
		return launch(a, nil)
	}
	if args[0] == "browse" || args[0] == "sync" {
		if a, err = trailingAgent(a, typed, args); err != nil {
			return err
		}
		if err := noticeArchive(); err != nil {
			return err
		}
		if args[0] == "browse" {
			return runBrowser(a)
		}
		return syncNow(a)
	}
	if args[0] == "forget" {
		if len(args) != 2 {
			return errors.New("usage: gollum [claude|copilot] forget <session id>, or press D in gollum browse")
		}
		return forgetSession(a, args[1], os.Stdin, os.Stdout)
	}
	// Only a typed "copilot" hands every argument to Copilot: the panes run
	// this binary again with internal commands and inherit GOLLUM_AGENT.
	if typed && a == copilot {
		return launch(a, args)
	}
	switch args[0] {
	case "-h", "--help", "help":
		fmt.Println(usage)
		return nil
	case "--version":
		fmt.Println(versionLine())
		return nil
	case "live":
		if len(args) != 1 {
			return errors.New("usage: gollum live")
		}
		return runLive()
	case "view":
		if len(args) != 2 {
			return errors.New("usage: gollum view <file.jsonl>")
		}
		return viewFile(args[1])
	case "_view": // internal: top pane
		if len(args) != 2 {
			return errors.New("_view needs a state file")
		}
		return runViewer("", args[1])
	case "_live": // internal: the overview, over a window
		if len(args) != 2 {
			return errors.New("_live needs a state file")
		}
		return runLivePopup(args[1])
	case "_hook": // internal: tells the top pane which session is open
		if len(args) != 3 {
			return errors.New("_hook needs an agent and a state file")
		}
		a, err := agentByBin(args[1])
		if err != nil {
			return err
		}
		err = a.recordSession(os.Stdin, args[2])
		debugf("%s reported a session, error: %v", a.name, err)
		return err
	case "_run": // internal: bottom pane
		if len(args) < 2 {
			return errors.New("_run needs an agent")
		}
		a, err := agentByBin(args[1])
		if err != nil {
			return err
		}
		return runAgent(a, args[2:])
	}
	return launch(a, args)
}

// pickAgent chooses the agent: a leading "claude" or "copilot" argument, then
// env (GOLLUM_AGENT), then Claude Code. typed reports the first case.
func pickAgent(args []string, env string) (a *agent, rest []string, typed bool, err error) {
	a = claude
	if v := strings.ToLower(strings.TrimSpace(env)); v != "" {
		if a, err = agentByBin(v); err != nil {
			return nil, nil, false, fmt.Errorf("GOLLUM_AGENT=%q: want claude or copilot", env)
		}
	}
	if len(args) > 0 && (args[0] == claude.bin || args[0] == copilot.bin) {
		a, _ = agentByBin(args[0])
		return a, args[1:], true, nil
	}
	return a, args, false, nil
}

// trailingAgent lets "gollum browse copilot" mean "gollum copilot browse", and
// refuses anything else after the command.
func trailingAgent(a *agent, typed bool, args []string) (*agent, error) {
	if len(args) == 1 {
		return a, nil
	}
	if len(args) == 2 {
		if b, err := agentByBin(args[1]); err == nil && (!typed || a == b) {
			return b, nil
		}
	}
	return nil, fmt.Errorf("usage: gollum [claude|copilot] %s", args[0])
}

func syncNow(a *agent) error {
	st, err := openStore(a)
	if err != nil {
		return err
	}
	defer st.Close()
	stats, err := st.sync(context.Background(), nil)
	fmt.Printf("%s: %s checked, %d updated\n", a.name, plural(stats.files, "session"), stats.updated)
	if stats.shrunk > 0 {
		fmt.Printf("%s now shorter on disk; the archived copy was kept\n", plural(stats.shrunk, "session"))
	}
	return err
}
