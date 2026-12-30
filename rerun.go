package main

import (
	"fmt"
	"os/exec"
	"slices"
	"strings"
	"time"

	tea "github.com/charmbracelet/bubbletea"
	"github.com/charmbracelet/x/ansi"
)

const (
	doubleClick = 500 * time.Millisecond
	askButtons  = 2 // line of the question holding the buttons
	yesButton   = "[ Yes, run it ]"
	noButton    = "[ No ]"
	agentPane   = "gollum:.1"
)

type rerunDone struct{ err error }

// askRerun opens the "run this prompt again?" question for the chosen prompt. No
// is highlighted, so that a stray Enter runs nothing.
func (m *model) askRerun() {
	if m.sel >= len(m.tr.turns) || len(m.match) == 0 {
		return
	}
	if why := m.cannotRerun(); why != "" {
		m.say(why)
		return
	}
	m.ask, m.askNo = m.tr.turns[m.sel].prompt, true
}

func (m *model) cannotRerun() string {
	switch last := len(m.tr.turns) - 1; {
	case m.state == "":
		return "prompts can only be run again in a live session"
	case m.sel > last || m.tr.turns[m.sel].prompt == noPrompt:
		return "there is no prompt to run"
	case m.running(last):
		// Enter could answer a permission question that is waiting.
		return "still working: run it again once this has finished"
	}
	return ""
}

func (m *model) answerRerun(yes bool) tea.Cmd {
	prompt := m.ask
	m.ask = ""
	if !yes {
		return nil
	}
	if why := m.cannotRerun(); why != "" { // it may have started meanwhile
		m.say(why)
		return nil
	}
	m.say("running it again")
	send := m.send
	return func() tea.Msg { return rerunDone{send(prompt)} }
}

func (m *model) askLines() []string {
	yes, no := yesButton, noButton
	if picked := title.Reverse(true); m.askNo {
		no = picked.Render(no)
	} else {
		yes = picked.Render(yes)
	}
	lines := []string{title.Render("Run this prompt again?"), "", yes + "  " + no, ""}
	return append(lines, strings.Split(ansi.Wrap(m.ask, m.out.Width, ""), "\n")...)
}

// askClick reports which button is at a position inside the output box.
func askClick(x, row int) (yes, hit bool) {
	if row != askButtons {
		return false, false
	}
	no := len(yesButton) + 2
	switch {
	case x >= 0 && x < len(yesButton):
		return true, true
	case x >= no && x < no+len(noButton):
		return false, true
	}
	return false, false
}

// sendToAgent types a prompt into the agent's pane and submits it. The text has
// no control characters: clean removed them when the transcript was read.
func sendToAgent(prompt string) error {
	if err := tmux(prompt, "load-buffer", "-b", "rerun", "-"); err != nil {
		return err
	}
	paste := []string{"paste-buffer", "-d", "-b", "rerun", "-t", agentPane}
	if strings.Contains(prompt, "\n") {
		paste = append(paste, "-p") // as one paste, so line breaks do not submit it
	}
	if err := tmux("", paste...); err != nil {
		return err
	}
	time.Sleep(300 * time.Millisecond) // let the agent take in the text first
	if err := tmux("", "send-keys", "-t", agentPane, "Enter"); err != nil {
		return err
	}
	return tmux("", "select-pane", "-t", agentPane)
}

// sendAndClose also closes the history, giving the agent the whole window. Zooming
// is a toggle, and the switch key may have closed the history during the send.
func sendAndClose(prompt string) error {
	if err := sendToAgent(prompt); err != nil {
		return err
	}
	return tmux("", "if-shell", "-F", "-t", agentPane, "#{?window_zoomed_flag,0,1}",
		"resize-pane -Z -t "+agentPane)
}

// tmuxArgs keeps tmux from taking an argument that ends in ";" for the end of the
// command, and what follows for another one. It does so even without a shell.
func tmuxArgs(args ...string) []string {
	out := slices.Clone(args)
	for i, a := range out {
		if s, ok := strings.CutSuffix(a, ";"); ok {
			out[i] = s + `\;`
		}
	}
	return out
}

// tmux runs a command in the tmux this runs in.
func tmux(stdin string, args ...string) error {
	c := exec.Command("tmux", tmuxArgs(args...)...)
	c.Stdin = strings.NewReader(stdin)
	if out, err := c.CombinedOutput(); err != nil {
		return fmt.Errorf("%s: %s", args[0], strings.TrimSpace(string(out)))
	}
	return nil
}
