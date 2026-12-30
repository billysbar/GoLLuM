package main

import (
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
)

// agent describes a coding assistant GoLLuM can wrap. Each has its own archive.
type agent struct {
	name     string
	bin      string
	db       string
	homeEnv  string // overrides home
	home     string // relative to the user's home directory
	sessions string // directory of session files, inside home
	patterns []string
	commands []string // its subcommands, none of which is a session to show here
	// inject returns arguments that make the agent run hook, a shell command,
	// whenever a session starts. Nothing outside dir may be changed.
	inject func(dir, hook string, args []string) ([]string, error)
}

var claude = &agent{
	name: "Claude Code", bin: "claude", db: "history.db",
	homeEnv: "CLAUDE_CONFIG_DIR", home: ".claude", sessions: "projects",
	patterns: []string{"*/*.jsonl"}, // subagent files sit deeper
	commands: []string{"agents", "attach", "auth", "auto-mode", "doctor", "gateway", "import", "install", "logs", "mcp",
		"plugin", "plugins", "purge", "respawn", "rm", "setup-token", "stop", "kill", "ultrareview", "update", "upgrade"},
	inject: injectClaude,
}

var copilot = &agent{
	name: "Copilot", bin: "copilot", db: "history-copilot.db",
	homeEnv: "COPILOT_HOME", home: ".copilot", sessions: "session-state",
	patterns: []string{"*/events.jsonl", "*.jsonl"}, // the second is an older layout
	commands: []string{"app", "login", "help", "init", "config", "update", "version", "workflow", "sessions", "memories",
		"plugin", "mcp", "skill", "instruction", "lsp", "sandbox", "completion"},
	inject: injectCopilot,
}

func agentByBin(bin string) (*agent, error) {
	for _, a := range []*agent{claude, copilot} {
		if a.bin == bin {
			return a, nil
		}
	}
	return nil, fmt.Errorf("unknown agent %q", bin)
}

// installed reports an agent that cannot be run, and says so if the other one can.
func (a *agent) installed() error {
	if _, err := exec.LookPath(a.bin); err == nil {
		return nil
	}
	for _, other := range []*agent{claude, copilot} {
		if _, err := exec.LookPath(other.bin); err == nil {
			return fmt.Errorf("%s not found on PATH. To use %s, run \"gollum %s\"", a.bin, other.name, other.bin)
		}
	}
	return fmt.Errorf("%s not found on PATH: install %s first", a.bin, a.name)
}

// printsAndExits reports arguments that make the agent answer and end, rather than start
// a session. A prompt of one word that is also a subcommand is one to the agent as well.
func (a *agent) printsAndExits(args []string) bool {
	if len(args) > 0 && slices.Contains(a.commands, args[0]) {
		return true
	}
	for _, arg := range args {
		switch flag, _, _ := strings.Cut(arg, "="); flag {
		case "--":
			return false
		case "-p", "--print", "--prompt", "-h", "--help", "-v", "--version", "--bg", "--background", "--acp":
			return true
		}
	}
	return false
}

func (a *agent) root() (string, error) {
	if dir := os.Getenv(a.homeEnv); dir != "" {
		return filepath.Join(dir, a.sessions), nil
	}
	home, err := os.UserHomeDir()
	if err != nil {
		return "", err
	}
	return filepath.Join(home, a.home, a.sessions), nil
}

func injectClaude(dir, hook string, args []string) ([]string, error) {
	user, rest, err := takeSettings(args)
	if err != nil {
		return nil, err
	}
	settings, err := addHook(user, hook)
	if err != nil {
		return nil, err
	}
	// A file rather than an argument: settings may hold secrets, and arguments
	// are visible to other users.
	file := filepath.Join(dir, "settings.json")
	if err := os.WriteFile(file, settings, 0o600); err != nil {
		return nil, err
	}
	return append([]string{"--settings", file}, rest...), nil
}

// injectCopilot loads a throwaway plugin for this launch only. Copilot starts a
// session at the first prompt and does not announce a resumed one, so the hook
// also runs on every prompt.
func injectCopilot(dir, hook string, args []string) ([]string, error) {
	type m = map[string]any
	run := []m{{"type": "command", "bash": hook}}
	plugin := filepath.Join(dir, "plugin")
	if err := os.Mkdir(plugin, 0o700); err != nil {
		return nil, err
	}
	for name, v := range map[string]m{
		"plugin.json": {"name": "gollum", "version": "1.0.0", "description": "Tells GoLLuM which session is open", "hooks": "hooks.json"},
		"hooks.json":  {"version": 1, "hooks": m{"sessionStart": run, "userPromptSubmitted": run}},
	} {
		b, err := json.Marshal(v)
		if err != nil {
			return nil, err
		}
		if err := os.WriteFile(filepath.Join(plugin, name), b, 0o600); err != nil {
			return nil, err
		}
	}
	return append([]string{"--plugin-dir", plugin}, args...), nil
}

// recordSession stores the live transcript path. It prints nothing, because
// hook output can be added to the model's context.
func (a *agent) recordSession(r io.Reader, state string) error {
	var in struct {
		TranscriptPath string `json:"transcript_path"` // Claude Code
		SessionID      string `json:"sessionId"`       // Copilot
	}
	if err := json.NewDecoder(r).Decode(&in); err != nil {
		return err
	}
	path := in.TranscriptPath
	if path == "" {
		if in.SessionID == "" || strings.ContainsAny(in.SessionID, `/\`) || strings.HasPrefix(in.SessionID, ".") {
			return errors.New("hook input does not identify a session")
		}
		root, err := a.root()
		if err != nil {
			return err
		}
		path = filepath.Join(root, in.SessionID, "events.jsonl")
	}
	return writeAtomic(state, []byte(path))
}
