package main

import (
	"context"
	"fmt"
	"os"
	"strings"
	"sync/atomic"

	tea "github.com/charmbracelet/bubbletea"
	"github.com/charmbracelet/lipgloss"
)

type syncDone struct {
	stats syncStats
	err   error
}

// browser lists every archived session, or prompts matching a search, and
// opens them in a session view.
type browser struct {
	st      *store
	agent   *agent
	ctx     context.Context
	style   string
	w, h    int
	rows    []entry
	sel     int
	top     int
	query   string
	typing  bool
	syncing bool
	done    atomic.Int64
	total   atomic.Int64
	note    string
	open    *model
	resume  *resumable // session to continue once the browser has closed
}

// resumable is a session its agent can still continue.
type resumable struct{ id, dir string }

func runBrowser(a *agent) error {
	r, err := browse(a)
	if err != nil || r == nil {
		return err
	}
	// Agents look sessions up by folder. PWD goes too, as programs trust it.
	if err := os.Chdir(r.dir); err != nil {
		return err
	}
	if err := os.Setenv("PWD", r.dir); err != nil {
		return err
	}
	return launch(a, []string{"--resume=" + r.id})
}

// browse returns the session chosen to be resumed, or nil.
func browse(a *agent) (*resumable, error) {
	st, err := openStore(a)
	if err != nil {
		return nil, err
	}
	defer st.Close()
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	b := &browser{st: st, agent: a, ctx: ctx, style: terminalStyle(), syncing: true}
	b.reload()
	err = runProgram(b)
	return b.resume, err
}

func (b *browser) Init() tea.Cmd {
	return tea.Batch(nextTick(), func() tea.Msg {
		stats, err := b.st.sync(b.ctx, func(done, total int) {
			b.done.Store(int64(done))
			b.total.Store(int64(total))
		})
		return syncDone{stats, err}
	})
}

func (b *browser) reload() {
	var err error
	if strings.TrimSpace(b.query) == "" {
		b.rows, err = b.st.sessions()
	} else {
		b.rows, err = b.st.search(b.query)
	}
	b.note = ""
	if err != nil {
		b.note = "Error: " + oneLine(err.Error())
	}
	b.sel = max(min(b.sel, len(b.rows)-1), 0)
}

const rowHeight = 3

func (b *browser) visible() int { return max((b.h-2)/rowHeight, 1) }

func (b *browser) move(by int) { b.sel = max(min(b.sel+by, len(b.rows)-1), 0) }

func (b *browser) Update(msg tea.Msg) (tea.Model, tea.Cmd) {
	switch msg := msg.(type) {
	case tick:
		if b.open != nil {
			b.open.refresh()
		}
		return b, nextTick()
	case syncDone:
		b.syncing = false
		b.reload()
		if msg.err != nil {
			b.note = "Some sessions were not archived: " + oneLine(msg.err.Error())
		}
		return b, nil
	case tea.WindowSizeMsg:
		b.w, b.h = msg.Width, msg.Height
	case tea.KeyMsg:
		if b.open != nil && !b.open.typing {
			switch msg.String() {
			case "q", "ctrl+c":
				return b, tea.Quit
			case "o":
				return b, b.resumeSession()
			case "backspace":
				b.open = nil
				return b, nil
			case "esc":
				if b.open.filter == "" && !b.open.r.picked {
					b.open = nil
					return b, nil
				}
			}
		}
	}
	if b.open != nil {
		_, cmd := b.open.Update(msg)
		return b, cmd
	}
	switch msg := msg.(type) {
	case tea.KeyMsg:
		return b, b.key(msg)
	case tea.MouseMsg:
		switch {
		case msg.Button == tea.MouseButtonWheelUp:
			b.move(-1)
		case msg.Button == tea.MouseButtonWheelDown:
			b.move(1)
		case msg.Button == tea.MouseButtonLeft && msg.Action == tea.MouseActionPress:
			if i := b.top + (msg.Y-1)/rowHeight; msg.Y >= 1 && msg.Y < b.h-1 && i < len(b.rows) {
				if i == b.sel {
					b.enter()
				}
				b.sel = i
			}
		}
	}
	return b, nil
}

func (b *browser) key(msg tea.KeyMsg) tea.Cmd {
	if !b.syncing {
		b.note = ""
	}
	switch msg.Type {
	case tea.KeyCtrlC:
		return tea.Quit
	case tea.KeyUp:
		b.move(-1)
		return nil
	case tea.KeyDown:
		b.move(1)
		return nil
	case tea.KeyPgUp:
		b.move(-b.visible())
		return nil
	case tea.KeyPgDown:
		b.move(b.visible())
		return nil
	case tea.KeyEsc:
		b.typing = false
		if b.query != "" {
			b.query, b.sel = "", 0
			b.reload()
		}
		return nil
	case tea.KeyEnter:
		if b.typing {
			b.typing = false
		} else {
			b.enter()
		}
		return nil
	}
	if b.typing {
		if s, ok := editLine(b.query, msg); ok && s != b.query {
			b.query, b.sel = s, 0
			b.reload()
		}
		return nil
	}
	switch msg.String() {
	case "q":
		return tea.Quit
	case "/":
		b.typing = true
	case "o":
		return b.resumeSession()
	case "k":
		b.move(-1)
	case "j":
		b.move(1)
	case "g", "home":
		b.sel = 0
	case "G", "end":
		b.move(len(b.rows))
	}
	return nil
}

// resumeSession closes the browser to continue the chosen session, or says why
// that is not possible.
func (b *browser) resumeSession() tea.Cmd {
	if b.sel >= len(b.rows) {
		return nil
	}
	r, err := b.st.resumable(b.rows[b.sel].session)
	if err != nil {
		if why := "cannot resume: " + oneLine(err.Error()); b.open != nil {
			b.open.say(why)
		} else {
			b.note = why
		}
		return nil
	}
	b.resume = &r
	return tea.Quit
}

func (b *browser) enter() {
	if b.sel >= len(b.rows) {
		return
	}
	e := b.rows[b.sel]
	tr, err := b.st.load(e.session)
	if err != nil {
		b.note = "Error: " + oneLine(err.Error())
		return
	}
	m := newModel(tr, b.style)
	m.quitHint = "esc back · o resume session"
	m.sel = max(len(tr.turns)-1, 0)
	if e.turn >= 0 {
		m.sel = min(e.turn, m.sel)
	}
	m.follow = false
	m.resize(b.w, b.h)
	b.open = m
}

func (b *browser) View() string {
	if b.open != nil {
		return b.open.View()
	}
	if b.w < 30 || b.h < 5 {
		return ansiCut("GoLLuM: window too small", b.w)
	}
	if b.sel < b.top {
		b.top = b.sel
	} else if b.sel >= b.top+b.visible() {
		b.top = b.sel - b.visible() + 1
	}
	var lines []string
	for i := b.top; i < len(b.rows) && i < b.top+b.visible(); i++ {
		e := b.rows[i]
		bar, text := "  ", lipgloss.NewStyle()
		if i == b.sel {
			bar, text = title.Render("▌")+" ", bold
		}
		info := e.at.Local().Format("2 Jan 2006 15:04") + " · " + e.project
		third := ""
		if e.turn < 0 {
			info += " · " + plural(e.prompts, "prompt")
		} else {
			third = "  " + highlight(oneLine(e.snippet))
		}
		lines = append(lines, bar+text.Render(ansiCut(oneLine(e.title), b.w-6)), bar+dim.Render(info), third)
	}
	name := fmt.Sprintf("%s sessions (%d)", b.agent.name, len(b.rows))
	if b.query != "" || b.typing {
		count := fmt.Sprint(len(b.rows))
		if len(b.rows) == maxHits {
			count = fmt.Sprintf("newest %d", maxHits)
		}
		name = fmt.Sprintf("Search %s (%s)  /%s", b.agent.name, count, b.query)
		if b.typing {
			name += "▏"
		}
	}
	if b.syncing {
		name += fmt.Sprintf("  archiving %d/%d", b.done.Load(), b.total.Load())
	}
	if b.note != "" {
		name = b.note
	}
	if len(b.rows) == 0 && !b.syncing {
		lines = []string{dim.Render("  Nothing found.")}
	}
	hint := "↑↓ choose · enter read · o resume session · / search everything · q quit"
	if b.typing {
		hint = "type to search · enter keep · esc clear"
	}
	return box(name, hint, lines, b.w, b.h, true)
}

func highlight(s string) string {
	var out strings.Builder
	for i, part := range strings.Split(s, "\x02") {
		if i == 0 {
			out.WriteString(dim.Render(part))
			continue
		}
		in, rest, _ := strings.Cut(part, "\x03")
		out.WriteString(hit.Render(in) + dim.Render(rest))
	}
	return out.String()
}
