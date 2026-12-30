package main

import (
	"context"
	"fmt"
	"maps"
	"os"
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
	{"", "a closed one is resumed instead"},
	{"n", "write yourself a note on it; empty removes it"},
	{"Space b", "scroll the preview"},
	{"q", "quit"},
}

// unmark drops the Markdown that would only clutter a single line.
var unmark = strings.NewReplacer("**", "", "`", "")

type looked struct {
	sessions []liveSession
	err      error
}

// foundPast brings the sessions closed lately.
type foundPast struct{ sessions []liveSession }

type wentThere struct {
	name string
	here bool // it was shown in place of the overview, and has been left again
	err  error
}

// overviewer lists every open session, those that need an answer first.
type overviewer struct {
	ctx     context.Context
	watch   watcher
	past    pastFinder
	closed  []liveSession   // found last
	without map[string]bool // sessions that were open then
	finding bool
	w, h    int
	open    []liveSession
	rows    []liveSession // the open ones, then closed ones
	list    []listLine    // turn is an index into rows
	sel     int
	top     int
	own     string // session of the window this is shown over, if any
	popup   bool   // shown over a window, so it closes once it has been used
	toggle  string // the key that opened it, which closes it too
	ready   bool
	looking bool
	lookAt  time.Time
	problem string // with the last look
	note    string // about the last key
	told    string // likewise, but good news
	help    bool
	writing noteEditor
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

// runLivePopup shows the overview over the window that has this state file.
func runLivePopup(state string) error {
	conf, err := loadConfig()
	if err != nil {
		return err
	}
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	o := newOverviewer(ctx, terminalStyle())
	o.popup, o.toggle = true, teaKey(conf.Keys.Live)
	if path, err := os.ReadFile(state); err == nil { // else nothing has been started yet
		o.own = sessionID(string(path))
	}
	return runProgram(o)
}

// teaKey is what Bubble Tea calls a key that has a tmux name.
func teaKey(k string) string {
	return strings.ToLower(strings.NewReplacer("C-", "ctrl+", "M-", "alt+", "S-", "shift+").Replace(k))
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
		o.looking, o.lookAt, o.problem = false, o.now(), ""
		if msg.err != nil {
			o.problem = oneLine(msg.err.Error())
		}
		o.open = msg.sessions
		o.show()
		o.ready = true
		return o, o.findPast()
	case foundPast:
		o.finding, o.closed = false, msg.sessions
		o.show()
	case wentThere:
		o.note = ""
		if msg.here {
			o.without = nil // it may have been resumed and closed again
		}
		if msg.err != nil {
			o.note = "cannot go to " + msg.name + ": " + oneLine(msg.err.Error())
		} else if o.popup && !msg.here {
			return o, tea.Quit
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

// findPast looks for closed sessions, which can take a second. That is needed only
// at the start and when a session has been opened or closed.
func (o *overviewer) findPast() tea.Cmd {
	open := map[string]bool{}
	for _, s := range o.open {
		open[s.id] = true
	}
	if o.finding || o.problem != "" || o.without != nil && maps.Equal(open, o.without) {
		return nil
	}
	o.finding, o.without = true, open
	return func() tea.Msg { return foundPast{o.past.find(o.ctx, open, o.now())} }
}

// show replaces the list, keeping the same session chosen wherever it moved to.
func (o *overviewer) show() {
	rows := slices.Clone(o.open)
	for _, s := range o.closed {
		if !slices.ContainsFunc(o.open, func(is liveSession) bool { return is.id == s.id }) {
			rows = append(rows, s)
		}
	}
	was, first := o.chosen(), !o.ready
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
	if first && was == nil {
		o.sel = o.opening()
	}
	now := o.chosen()
	o.preview(was == nil || now == nil || was.id != now.id)
}

// opening is the session to begin with: one that needs you, or else the one whose
// window this is over.
func (o *overviewer) opening() int {
	if len(o.rows) > 0 && o.rows[0].state == needsYou && o.rows[0].id != o.own {
		return 0
	}
	return max(slices.IndexFunc(o.rows, func(s liveSession) bool { return s.id == o.own }), 0)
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
	if s.note.Text != "" {
		out = append(out, accent.Render(ansiCut(noteMark+s.note.Text, w-12))+dim.Render(" · "+ago(s.note.At, o.now())))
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
		if other := &o.rows[i]; s.where.branch != "" && other.id != s.id && other.state != closed && s.state != closed && other.where.top == s.where.top {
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
	if o.writing.id != "" {
		o.note = ""
		if o.writing.key(msg) {
			o.keepNote()
		}
		return nil
	}
	o.note, o.told = "", ""
	if o.popup && (msg.Type == tea.KeyEsc || msg.String() == o.toggle) {
		return tea.Quit
	}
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
	case "n":
		if s := o.chosen(); s != nil && s.id != "" {
			o.writing = noteEditor{s.id, s.note.Text}
		}
	case "enter":
		return o.enter()
	}
	return nil
}

// keepNote saves the note being written. If that fails it stays open, so that the
// text is not lost.
func (o *overviewer) keepNote() {
	id := o.writing.id
	n, err := saveNote(id, o.writing.text, o.now())
	if err != nil {
		o.note = "the note was not saved: " + oneLine(err.Error())
		return
	}
	o.writing, o.note = noteEditor{}, ""
	for _, rows := range [][]liveSession{o.open, o.closed} {
		for i := range rows {
			if rows[i].id == id {
				rows[i].note = n
			}
		}
	}
	if o.popup && id == o.own {
		_ = showNote(n.Text) // else the window itself does so shortly
	}
	o.show()
}

func (o *overviewer) mouse(msg tea.MouseMsg) tea.Cmd {
	press := msg.Action == tea.MouseActionPress
	if o.help {
		o.help = !press
		return nil
	}
	if o.writing.id != "" {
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

// wayBack is shown in the status bar while a background session is open over a window.
const wayBack = "#[fg=colour179,bold]Ctrl-Z back to the list"

// enter goes to the chosen session: to its window, or into it here if it runs in
// the background.
func (o *overviewer) enter() tea.Cmd {
	s := o.chosen()
	if s == nil {
		return nil
	}
	to := *s
	if o.popup && to.id == o.own {
		return tea.Quit
	}
	if to.state == closed {
		return o.resume(to)
	}
	if to.job != "" {
		// Every key goes to the session now, so say how to leave it. Without the hint it
		// can still be opened, so failing to show it is no reason to stop.
		hint := func(text string) {
			if o.popup {
				_ = tmux("", "set-option", "-g", "@way_back", text)
			}
		}
		return tea.Sequence(func() tea.Msg { hint(wayBack); return nil },
			tea.ExecProcess(exec.Command(claude.bin, "attach", to.job), func(err error) tea.Msg {
				hint("")
				return wentThere{to.title(), true, err}
			}))
	}
	return func() tea.Msg { return wentThere{to.title(), false, to.goThere(o.ctx)} }
}

// resume continues a closed session here. Over a window there is no good place for
// it, so then it only copies the command.
func (o *overviewer) resume(s liveSession) tea.Cmd {
	if fi, err := os.Stat(s.home); err != nil || !fi.IsDir() {
		o.note = "cannot resume: its folder is gone: " + tilde(clean(s.home))
		return nil
	}
	exe, err := os.Executable()
	if err != nil {
		o.note = "cannot resume: " + oneLine(err.Error())
		return nil
	}
	if o.popup {
		name := shellQuote(exe)
		if found, err := exec.LookPath("gollum"); err == nil && found == exe {
			name = "gollum"
		}
		sure, err := copyText(s.resumeCommand(name))
		if err != nil {
			o.note = "copy failed: " + oneLine(err.Error())
			return nil
		}
		o.told = "copied the command: paste it in a new tab to resume"
		if !sure {
			o.told = "copied the command, if your terminal allows it: paste it in a new tab"
		}
		return nil
	}
	c := exec.Command(exe, s.agent.bin, "--resume="+s.id)
	// Agents look sessions up by folder. PWD goes too, as programs trust it.
	c.Dir, c.Env = s.home, append(os.Environ(), "PWD="+s.home)
	return tea.ExecProcess(c, func(err error) tea.Msg { return wentThere{s.title(), true, err} })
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

// doing is the last column: what a session asks, or else the user's note on it, or
// else what it does or said.
func (s *liveSession) doing() string {
	if s.note.Text != "" && s.state != needsYou {
		return accent.Render(noteMark + s.note.Text)
	}
	return oneLine(unmark.Replace(s.detail))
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
		case closed:
			icon = dim.Render("·")
		}
		out = append(out, bar+icon+" "+cell(repoStyle(s.where.name).Render(s.where.name)+dim.Render(s.where.marks()), repoW)+
			text.Render(cell(s.title(), nameW))+dim.Render(cell(s.agent.name, 11)+cell(s.when(o.now()), 7))+
			ansiCut(s.doing(), max(w-nameW-repoW-30, 0)))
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
	hint := "↑↓ choose · enter go to it · n note · ? keys · q quit"
	if s := o.chosen(); s != nil && s.job != "" {
		hint = "↑↓ choose · enter open it here, ctrl+z to come back · ? keys · q quit"
	}
	if s := o.chosen(); s != nil && s.state == closed {
		hint = strings.Replace(hint, "go to it", "resume it here", 1)
		if o.popup {
			hint = strings.Replace(hint, "resume it here", "copy the command to resume it", 1)
		}
	}
	if o.told != "" {
		hint = good.Render(o.told)
	}
	if o.problem != "" {
		hint = bad.Render(o.problem)
	}
	if o.note != "" {
		hint = bad.Render(o.note)
	}
	if o.writing.id != "" && o.note == "" {
		hint = o.writing.line(o.w - 6)
	}
	list := box(fmt.Sprintf("Open sessions (%d)", len(o.open)), hint, lines, o.w, h, true)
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
