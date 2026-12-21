// GoLLuM shows prompt and output history above a real, unmodified Claude Code
// or Copilot CLI session, and keeps a searchable archive for each. It only ever
// reads the agents' own files.
package main

import (
	"context"
	"errors"
	"fmt"
	"os"
	"os/exec"
)

const usage = `gollum [args...]            start Claude Code with history on top
gollum browse               browse and search every archived session
gollum sync                 update the archive now

gollum copilot [args...]    the same three for Copilot CLI, with its own archive
gollum copilot browse
gollum copilot sync

gollum view <file.jsonl>    open one session file from either`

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
	a := claude
	if len(args) > 0 && args[0] == "copilot" {
		a, args = copilot, args[1:]
	}
	if len(args) == 0 {
		return launch(a, nil)
	}
	switch args[0] {
	case "browse":
		return runBrowser(a)
	case "sync":
		return syncNow(a)
	}
	if a == copilot {
		return launch(a, args)
	}
	switch args[0] {
	case "-h", "--help", "help":
		fmt.Println(usage)
		return nil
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
	case "_hook": // internal: tells the top pane which session is open
		if len(args) != 3 {
			return errors.New("_hook needs an agent and a state file")
		}
		a, err := agentByBin(args[1])
		if err != nil {
			return err
		}
		return a.recordSession(os.Stdin, args[2])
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
