package main

import (
	"context"
	"fmt"
	"os/exec"
	"slices"
	"strings"
	"time"

	"github.com/charmbracelet/bubbles/viewport"
	tea "github.com/charmbracelet/bubbletea"
	"github.com/charmbracelet/lipgloss"
	"github.com/charmbracelet/x/ansi"
)

const (
	liveEvery       = 2 * time.Second
	livePreviewFrom = 16 // shorter windows show only the list
)

var liveKeys = []keyHelp{
	{"↑ ↓", "choose a session"},
	{"Enter", "go to its window, or click it again"},
	{"Space b", "scroll the preview"},
	{"q", "quit"},
}

// unmark drops the Markdown that would only clutter a single line.
var unmark = strings.NewReplacer("**", "", "`", "")

type looked struct {
	sessions []liveSession
	err      error
}

type wentThere struct {
	name string
	err  error
}

// overviewer lists every open session, those that need an answer first.
type overviewer struct {
	ctx     context.Context
	watch   watcher
	w, h    int
	rows    []liveSession
	list    []listLine // turn is an index into rows
	sel     int
	top     int
	ready   bool
	looking bool
	lookAt  time.Time
	problem string // with the last look
	note    string // about the last key
	help    bool
	r       renderer
	head    []string // above the preview, always in view
	pv      viewport.Model
	now     func() time.Time
}

func runLive() error {
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	return runProgram(newOverviewer(ctx, terminalStyle()))
}

func newOverviewer(ctx context.Context, style string) *overviewer {
	return &overviewer{ctx: ctx, now: time.Now, pv: viewport.New(0, 0),
		r: renderer{style: style, open: map[foldKey]bool{}}}
}

func (o *overviewer) Init() tea.Cmd { return func() tea.Msg { return tick{} } }

func (o *overviewer) Update(msg tea.Msg) (tea.Model, tea.Cmd) {
	switch msg := msg.(type) {
	case tick:
		if o.looking || o.now().Sub(o.lookAt) < liveEvery {
			return o, nextTick()
		}
		o.looking = true
		return o, tea.Batch(nextTick(), func() tea.Msg {
			// Half the interval, so that another window's answer is never stale here.
			rows, err := o.watch.look(o.ctx, liveEvery/2)
			return looked{rows, err}
		})
	case looked:
		o.looking, o.ready, o.lookAt, o.problem = false, true, o.now(), ""
		if msg.err != nil {
			o.problem = oneLine(msg.err.Error())
		}
		o.show(msg.sessions)
	case wentThere:
		o.note = ""
		if msg.err != nil {
			o.note = "cannot go to " + msg.name + ": " + oneLine(msg.err.Error())
		}
	case tea.WindowSizeMsg:
		o.w, o.h = msg.Width, msg.Height
		o.preview(true)
	case tea.KeyMsg:
		return o, o.key(msg)
	case tea.MouseMsg:
		return o, o.mouse(msg)
	}
	return o, nil
}

// show replaces the list, keeping the same session chosen wherever it moved to.
func (o *overviewer) show(rows []liveSession) {
	was := o.chosen()
	o.rows, o.list = rows, o.list[:0]
	o.sel = max(min(o.sel, len(rows)-1), 0)
	for i, s := range rows {
		if was != nil && s.id == was.id {
			o.sel = i
		}
		if i == 0 || rows[i-1].state != s.state {
			o.list = append(o.list, listLine{turn: -1 - i})
		}
		o.list = append(o.list, listLine{i, true})
	}
	now := o.chosen()
	o.preview(was == nil || now == nil || was.id != now.id)
}

func (o *overviewer) chosen() *liveSession {
	if o.sel >= len(o.rows) {
		return nil
	}
	return &o.rows[o.sel]
}

func (o *overviewer) listH() int {
	if o.h < livePreviewFrom {
		return o.h
	}
	return min(max(len(o.list)+2, 5), o.h/2)
}

// preview lays out the chosen session's latest prompt and reply. The end is what
// matters, so it starts there and stays there unless scrolled.
func (o *overviewer) preview(fresh bool) {
	stick := fresh || o.pv.AtBottom()
	room := max(o.h-o.listH()-2, 1)
	o.pv.Width = max(o.w-2, 10)
	o.head = o.about(o.pv.Width, room/2)
	o.pv.Height = max(room-len(o.head), 1)
	if err := o.r.resize(o.pv.Width); err != nil {
		o.note = oneLine(err.Error())
		return
	}
	s := o.chosen()
	if s == nil {
		o.pv.SetContent("")
		return
	}
	lines := []string{dim.Render("Nothing has been asked yet.")}
	if s.turn != nil {
		status := dim.Render(s.when(o.now()))
		if s.state == needsYou {
			status = warn.Render(ansiCut("Needs you · "+oneLine(unmark.Replace(s.detail)), o.pv.Width))
		}
		lines = o.r.turn(0, s.turn, status).lines
	}
	o.pv.SetContent(strings.Join(lines, "\n"))
	if stick {
		o.pv.GotoBottom()
	}
}

// about says where the chosen session works and had got to, in at most n lines.
func (o *overviewer) about(w, n int) []string {
	s := o.chosen()
	if s == nil || n < 2 {
		return nil
	}
	at := s.where
	line := repoStyle(at.name).Render(at.name)
	if at.branch != "" {
		line += " " + ansiCut(at.branch, w/2)
	}
	switch {
	case at.changed > 0:
		line += warn.Render(" · " + plural(at.changed, "uncommitted file"))
	case at.changed < 0:
		line += dim.Render(" · changes not known, git was slow")
	}
	out := []string{ansiCut(line+dim.Render(" · "+tilde(clean(at.top))), w)}
	if also := o.sharing(s); also != "" {
		out = append(out, warn.Render(ansiCut("Also open in this folder: "+also, w)))
	}
	if s.recap != "" && len(out)+3 <= n {
		out = append(out, dim.Render(s.noted))
		text := strings.Split(ansi.Wrap(s.recap, w, ""), "\n")
		if room := n - len(out) - 1; len(text) > room {
			text = text[:room]
			text[room-1] = ansiCut(text[room-1], w-1) + "…"
		}
		out = append(out, text...)
	}
	return append(out, border.Render(strings.Repeat("─", w)))[:min(len(out)+1, n)]
}

// sharing names the other sessions in the same checkout, which can change files
// under each other. Another worktree is a checkout of its own.
func (o *overviewer) sharing(s *liveSession) string {
	var out []string
	for i := range o.rows {
		if other := &o.rows[i]; s.where.branch != "" && other.id != s.id && other.where.top == s.where.top {
			out = append(out, other.title())
		}
	}
	return strings.Join(out, ", ")
}

func (o *overviewer) choose(i int) {
	if i = max(min(i, len(o.rows)-1), 0); i != o.sel {
		o.sel = i
		o.preview(true)
	}
}

func (o *overviewer) key(msg tea.KeyMsg) tea.Cmd {
	if msg.Type == tea.KeyCtrlC {
		return tea.Quit
	}
	if o.help {
		o.help = false
		return nil
	}
	o.note = ""
	switch msg.String() {
	case "q":
		return tea.Quit
	case "?":
		o.help = true
	case "up", "k":
		o.choose(o.sel - 1)
	case "down", "j":
		o.choose(o.sel + 1)
	case "home", "g":
		o.choose(0)
	case "end", "G":
		o.choose(len(o.rows))
	case " ", "pgdown":
		o.pv.HalfPageDown()
	case "b", "pgup":
		o.pv.HalfPageUp()
	case "enter":
		return o.enter()
	}
	return nil
}

func (o *overviewer) mouse(msg tea.MouseMsg) tea.Cmd {
	press := msg.Action == tea.MouseActionPress
	if o.help {
		o.help = !press
		return nil
	}
	above := msg.Y < o.listH()
	switch {
	case msg.Button == tea.MouseButtonWheelUp && above:
		o.choose(o.sel - 1)
	case msg.Button == tea.MouseButtonWheelDown && above:
		o.choose(o.sel + 1)
	case msg.Button == tea.MouseButtonWheelUp:
		o.pv.ScrollUp(3)
	case msg.Button == tea.MouseButtonWheelDown:
		o.pv.ScrollDown(3)
	case msg.Button == tea.MouseButtonLeft && press && above:
		l := o.top + msg.Y - 1
		if msg.Y < 1 || msg.Y >= o.listH()-1 || l >= len(o.list) || o.list[l].turn < 0 {
			return nil
		}
		if i := o.list[l].turn; i != o.sel {
			o.choose(i)
		} else {
			return o.enter()
		}
	}
	return nil
}

// enter goes to the chosen session: to its window, or into it here if it runs in
// the background.
func (o *overviewer) enter() tea.Cmd {
	s := o.chosen()
	if s == nil {
		return nil
	}
	to := *s
	if to.job != "" {
		return tea.ExecProcess(exec.Command(claude.bin, "attach", to.job), func(err error) tea.Msg {
			return wentThere{to.title(), err}
		})
	}
	return func() tea.Msg { return wentThere{to.title(), to.goThere(o.ctx)} }
}

func (s *liveSession) title() string {
	if s.name == "" {
		return "(new session)"
	}
	return oneLine(s.name)
}

// when says how long a session has been in its state.
func (s *liveSession) when(now time.Time) string {
	d := max(now.Sub(s.since), 0)
	if s.state == working {
		return shortDuration(d)
	}
	return age(d)
}

func (o *overviewer) listLines(w int) []string {
	cell := func(s string, n int) string { return pad(ansiCut(s, n), n) + "  " }
	nameW, repoW := min(w/3, 32), min(w/4, 30)
	count := make([]int, len(liveGroups))
	for _, s := range o.rows {
		count[s.state]++
	}
	var out []string
	for l := o.top; l < len(o.list) && len(out) < o.listH()-2; l++ {
		at := o.list[l]
		if at.turn < 0 {
			state := o.rows[-1-at.turn].state
			head := dim
			if state == needsYou {
				head = warn.Bold(true)
			}
			out = append(out, head.Render(fmt.Sprintf(" %s (%d)", liveGroups[state], count[state])))
			continue
		}
		s := &o.rows[at.turn]
		bar, text := "  ", lipgloss.NewStyle()
		if at.turn == o.sel {
			bar, text = title.Render("▌")+" ", bold
		}
		icon := good.Render("✓")
		switch s.state {
		case needsYou:
			icon = warn.Render("!")
		case working:
			icon = warn.Render(spinner(o.now()))
		}
		out = append(out, bar+icon+" "+cell(repoStyle(s.where.name).Render(s.where.name)+dim.Render(s.where.marks()), repoW)+
			text.Render(cell(s.title(), nameW))+dim.Render(cell(s.agent.name, 11)+cell(s.when(o.now()), 7))+
			ansiCut(oneLine(unmark.Replace(s.detail)), max(w-nameW-repoW-30, 0)))
	}
	return out
}

func (o *overviewer) View() string {
	if o.w < 40 || o.h < 5 {
		return ansiCut("GoLLuM: window too small", o.w)
	}
	if o.help {
		return box("Keys", "any key to close", keyLines(liveKeys), o.w, o.h, true)
	}
	h := o.listH()
	o.top = keepVisible(o.list, o.sel, o.top, h-2)
	lines := o.listLines(o.w - 2)
	if len(o.rows) == 0 {
		lines = []string{dim.Render("  No sessions are open.")}
		if !o.ready {
			lines = []string{dim.Render("  Looking…")}
		}
	}
	hint := "↑↓ choose · enter go to it · ? keys · q quit"
	if s := o.chosen(); s != nil && s.job != "" {
		hint = "↑↓ choose · enter open it here, ctrl+z to come back · ? keys · q quit"
	}
	if o.problem != "" {
		hint = bad.Render(o.problem)
	}
	if o.note != "" {
		hint = bad.Render(o.note)
	}
	list := box(fmt.Sprintf("Open sessions (%d)", len(o.rows)), hint, lines, o.w, h, true)
	if h == o.h {
		return list
	}
	name := "Preview"
	if s := o.chosen(); s != nil {
		name = s.title()
	}
	return lipgloss.JoinVertical(lipgloss.Left, list,
		box(name, "space/b scroll", append(slices.Clone(o.head), strings.Split(o.pv.View(), "\n")...), o.w, o.h-h, false))
}
