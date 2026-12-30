package main

import (
	"context"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"regexp"
	"runtime"
	"strings"
	"time"

	"github.com/charmbracelet/bubbles/viewport"
	tea "github.com/charmbracelet/bubbletea"
	"github.com/charmbracelet/lipgloss"
	"github.com/charmbracelet/x/ansi"
	"github.com/charmbracelet/x/term"
)

const (
	pollEvery = 200 * time.Millisecond
	flashFor  = 3 * time.Second
	minListW  = 24

	leaveWithin = 2 * time.Second
	minOutW     = 30
)

type tick struct{}

type leaveFailed struct{ err error }

func nextTick() tea.Cmd { return tea.Tick(pollEvery, func(time.Time) tea.Msg { return tick{} }) }

// listLine is one screen line of the prompt list; turn is -1 for a date heading.
type listLine struct {
	turn  int
	first bool
}

// model shows one session: prompts on the left, output on the right.
type model struct {
	tr      transcript
	state   string    // file naming the live transcript; empty for a saved one
	started time.Time // when the live session last (re)started
	err     error

	w, h    int
	winH    int // height of the whole tmux window, when live
	paneH   int // height of this pane in it
	size    layout
	focused bool // this terminal pane has the keyboard
	inOut   bool // keys act on the output rather than the list

	sel    int // index into tr.turns
	top    int // first visible list line
	follow bool
	filter string
	typing bool
	match  []int // visible turns
	list   []listLine

	out  viewport.Model
	page page
	r    renderer

	shown     string // stats line currently above the output
	ask       string // prompt waiting for "run again?" to be answered
	askNo     bool   // the No button is highlighted, not Yes
	send      func(prompt string) error
	clicked   int // prompt clicked last, for spotting a double click
	clickedAt time.Time

	leaving time.Time // first ctrl+c
	leave   tea.Cmd

	flash     string
	flashedAt time.Time
	lastCode  int // code block copied last, counting back from the newest
	now       func() time.Time
	quitHint  string
	help      bool   // the keys are listed in place of the output
	switchKey string // tmux key that moves focus here, when live
	welcome   string // shown until the first prompt, when live

	watch    watcher // for counting the other sessions that need you
	counting bool
	countAt  time.Time
	need     int
	where    place  // shown in the status bar
	note     string // likewise
}

func newModel(tr transcript, style string) *model {
	return &model{
		tr: tr, follow: true, focused: true, size: loadLayout(), lastCode: -1,
		send: sendToAgent, clicked: -1, leave: endSession,
		out: viewport.New(0, 0), now: time.Now,
		r: renderer{style: style, open: map[foldKey]bool{}},
	}
}

func terminalStyle() string {
	if lipgloss.HasDarkBackground() {
		return "dark"
	}
	return "light"
}

func runProgram(m tea.Model) error {
	_, err := tea.NewProgram(m, tea.WithAltScreen(), tea.WithMouseCellMotion(), tea.WithReportFocus()).Run()
	return err
}

func runViewer(path, state string) error {
	m := newModel(transcript{path: path}, terminalStyle())
	m.state = state
	m.focused = state == "" // a live session starts with the agent focused
	if state == "" {
		m.quitHint = "q quit"
	} else if conf, err := loadConfig(); err == nil {
		m.switchKey = conf.Keys.Switch // launch has already refused a bad config
		m.welcome = welcome(conf, runtime.GOOS == "darwin")
		if !conf.Split {
			m.send = sendAndClose
		}
	}
	return runProgram(m)
}

func (m *model) Init() tea.Cmd { return func() tea.Msg { return tick{} } }

func (m *model) rows() int { return max(m.h-2, 1) }

func (m *model) listW() int {
	return max(min(m.w*m.size.ListPct/100, m.w-minOutW), minListW)
}

// welcome says what this pane is for, as it is empty in a new session.
func welcome(c config, mac bool) string {
	keys := []keyHelp{
		{c.Keys.Shrink + " " + c.Keys.Grow, "shrink or grow this, or drag the border"},
		{c.Keys.Hide, "give the agent the whole window, and back"},
		{c.Keys.Switch, "come here, to pick a prompt and open its steps"},
		{c.Keys.Live, "list every open session"},
	}
	out := bold.Render("Your prompts and their replies will appear here.") + " Type below to begin."
	fn := false
	for _, k := range keys {
		out += "\n" + title.Render(k.keys) + "  " + k.does
		fn = fn || strings.HasPrefix(k.keys, "F")
	}
	if mac && fn {
		out += "\n" + dim.Render("Hold Fn too if they change brightness or music.")
	}
	return out
}

func (m *model) Update(msg tea.Msg) (tea.Model, tea.Cmd) {
	switch msg := msg.(type) {
	case tick:
		m.refresh()
		if cmd := m.countOthers(); cmd != nil {
			return m, tea.Batch(nextTick(), cmd)
		}
		// Bubble Tea can miss a resize during startup, which is when tmux attaches.
		if w, h, err := term.GetSize(os.Stdout.Fd()); err == nil && (w != m.w || h != m.h) {
			return m, tea.Batch(nextTick(), tea.WindowSize())
		}
		return m, nextTick()
	case tea.WindowSizeMsg:
		m.resize(msg.Width, msg.Height)
		if m.state != "" {
			m.saveHeight()
		}
	case tea.FocusMsg:
		m.focused = true
	case tea.BlurMsg:
		m.focused = false
	case tea.KeyMsg:
		return m, m.key(msg)
	case tea.MouseMsg:
		return m, m.mouse(msg)
	case counted:
		m.counting, m.countAt, m.where, m.note = false, m.now(), msg.where, msg.note
		if msg.err == nil {
			m.need = msg.need
		}
	case leaveFailed:
		m.say("could not exit: " + oneLine(msg.err.Error()))
	case rerunDone:
		if msg.err != nil {
			m.say("could not run it: " + oneLine(msg.err.Error()))
		}
	}
	return m, nil
}

type counted struct {
	need  int
	where place
	note  string
	err   error
}

// countOthers keeps the status bar's repo and its count of sessions that need you
// up to date. They are only hints, so when that fails the last ones stay.
func (m *model) countOthers() tea.Cmd {
	if m.state == "" || m.counting || m.now().Sub(m.countAt) < liveCountEvery {
		return nil
	}
	m.counting = true
	own, was, wasIn, noted := sessionID(m.tr.path), m.need, m.where, m.note
	dirs, begun := []string{m.tr.dir, m.tr.cwd}, m.tr.path != "" // the hook has run
	if dir, err := os.Getwd(); err == nil {
		dirs = append(dirs, dir)
	}
	return func() tea.Msg {
		where := m.watch.places.of(context.Background(), begun, dirs...)
		if where != wasIn && showPlace(where) != nil {
			where = wasIn // tried again next time
		}
		if notes, err := loadNotes(); err == nil && notes[own].Text != noted && showNote(notes[own].Text) == nil {
			noted = notes[own].Text
		}
		n, err := m.watch.othersNeedYou(context.Background(), own)
		if err == nil && n != was {
			err = showNeed(n)
		}
		if err != nil {
			debugf("count sessions: %v", err)
		}
		return counted{n, where, noted, err}
	}
}

func (m *model) resize(w, h int) {
	m.w, m.h = w, h
	m.fit(max(m.w-m.listW()-4, 10), m.rows())
}

// fit lays the output out for a space of w by h.
func (m *model) fit(w, h int) {
	m.out.Width, m.out.Height = w, h
	if err := m.r.resize(m.out.Width); err != nil {
		m.err = err
		return
	}
	m.render(m.follow)
}

func (m *model) key(msg tea.KeyMsg) tea.Cmd {
	if m.help && msg.Type != tea.KeyCtrlC {
		m.help = false
		return nil
	}
	if m.ask != "" {
		switch msg.String() {
		case "left", "h":
			m.askNo = false
		case "right", "l":
			m.askNo = true
		case "tab", "shift+tab":
			m.askNo = !m.askNo
		case "enter":
			return m.answerRerun(!m.askNo)
		case "y", "Y":
			return m.answerRerun(true)
		case "n", "N", "esc", "q", "ctrl+c":
			return m.answerRerun(false)
		}
		return nil
	}
	if msg.Type == tea.KeyCtrlC {
		return m.interrupt()
	}
	if m.typing {
		switch msg.Type {
		case tea.KeyEnter:
			m.typing = false
		case tea.KeyEsc:
			m.typing = false
			m.setFilter("")
		case tea.KeyUp:
			m.move(-1)
		case tea.KeyDown:
			m.move(1)
		default:
			if s, ok := editLine(m.filter, msg); ok {
				m.setFilter(s)
			}
		}
		return nil
	}
	switch msg.String() {
	case "q":
		if m.state == "" { // the live viewer closes with the agent
			return tea.Quit
		}
	case "?":
		m.help = true
	case "/":
		m.typing, m.inOut = true, false
	case "esc":
		m.r.picked = false
		m.setFilter("")
	case "left", "h":
		m.inOut = false
	case "right", "l":
		m.inOut = true
	case "up", "k":
		if m.inOut {
			m.out.ScrollUp(1)
		} else {
			m.move(-1)
		}
	case "down", "j":
		if m.inOut {
			m.out.ScrollDown(1)
		} else {
			m.move(1)
		}
	case "home", "g":
		if m.inOut {
			m.out.GotoTop()
		} else {
			m.move(-len(m.tr.turns))
		}
	case "end", "G":
		if m.inOut {
			m.out.GotoBottom()
		} else {
			m.move(len(m.tr.turns))
		}
	case "pgup", "b":
		m.out.HalfPageUp()
	case "pgdown", " ":
		m.out.HalfPageDown()
	case "tab":
		m.pick(1)
	case "shift+tab":
		m.pick(-1)
	case "enter":
		if m.r.picked {
			m.r.toggle(m.r.cursor)
			m.render(false)
		} else {
			m.inOut = true
		}
	case "t":
		m.r.more(m.sel)
		m.render(false)
	case "r":
		m.askRerun()
	case "y":
		m.copyReply()
	case "c":
		m.copyCode()
	case "<", ",":
		m.widen(-3)
	case ">", ".":
		m.widen(3)
	}
	return nil
}

// interrupt leaves a saved session at once. A live one takes two presses, like
// the agents themselves, because it closes the agent too.
func (m *model) interrupt() tea.Cmd {
	if m.state == "" {
		return tea.Quit
	}
	if m.now().Sub(m.leaving) > leaveWithin {
		m.leaving = m.now()
		m.say("ctrl+c again to exit")
		return nil
	}
	return m.leave
}

// endSession closes both panes; launch then tidies up and archives as usual.
func endSession() tea.Msg {
	rememberHistoryHere()
	if err := exec.Command("tmux", "kill-session", "-t", "gollum").Run(); err != nil {
		return leaveFailed{err}
	}
	return nil
}

// editLine applies a key to a one-line text field.
func editLine(s string, msg tea.KeyMsg) (string, bool) {
	switch msg.Type {
	case tea.KeyRunes, tea.KeySpace:
		return s + cleanLine(string(msg.Runes)), true
	case tea.KeyBackspace:
		if r := []rune(s); len(r) > 0 {
			return string(r[:len(r)-1]), true
		}
	case tea.KeyCtrlU:
		return "", true
	}
	return s, false
}

func (m *model) mouse(msg tea.MouseMsg) tea.Cmd {
	if m.help {
		m.help = msg.Action != tea.MouseActionPress
		return nil
	}
	left := msg.X < m.listW()
	if m.ask != "" {
		if msg.Button != tea.MouseButtonLeft || msg.Action != tea.MouseActionPress {
			return nil
		}
		if !left {
			if yes, hit := askClick(msg.X-m.listW()-1, msg.Y-1); hit {
				return m.answerRerun(yes)
			}
			return nil
		}
		m.ask = "" // going back to the list means No; the click then counts there
	}
	switch {
	case msg.Button == tea.MouseButtonWheelUp && left:
		m.move(-1)
	case msg.Button == tea.MouseButtonWheelDown && left:
		m.move(1)
	case msg.Button == tea.MouseButtonWheelUp:
		m.out.ScrollUp(3)
	case msg.Button == tea.MouseButtonWheelDown:
		m.out.ScrollDown(3)
	case msg.Button == tea.MouseButtonLeft && msg.Action == tea.MouseActionPress:
		m.inOut = !left
		row := msg.Y - 1
		if row < 0 || row >= m.rows() {
			return nil
		}
		if left {
			if i := m.top + row; i < len(m.list) && m.list[i].turn >= 0 {
				t := m.list[i].turn
				m.choose(t)
				if t == m.clicked && m.now().Sub(m.clickedAt) < doubleClick {
					m.clicked = -1
					m.askRerun()
				} else {
					m.clicked, m.clickedAt = t, m.now()
				}
			}
		} else if k, ok := m.page.folds[m.out.YOffset+row]; ok {
			m.r.toggle(k)
			m.render(false)
		}
	}
	return nil
}

func (m *model) refresh() {
	if m.flash != "" && m.now().Sub(m.flashedAt) > flashFor {
		m.flash = ""
	}
	if m.state != "" {
		// Missing until a session starts; rewritten on /clear and /resume.
		if b, err := os.ReadFile(m.state); err == nil {
			if st, err := os.Stat(m.state); err == nil {
				m.started = st.ModTime()
			}
			if string(b) != m.tr.path {
				m.tr = transcript{path: string(b)}
				m.sel, m.top, m.follow, m.filter, m.ask = 0, 0, true, "", ""
				m.r.open, m.r.peek, m.r.picked = map[foldKey]bool{}, nil, false
				m.render(false)
			}
		}
	}
	if m.tr.path == "" {
		return
	}
	read := m.tr.offset
	changed, err := m.tr.poll()
	if err != nil && m.err == nil {
		debugf("read session: %v", err)
	}
	m.err = err
	if m.tr.offset < read { // rewritten, so the prompt asked about may be gone
		m.ask = ""
	}
	if !changed {
		m.tickHeader()
		return
	}
	stick := m.follow && m.out.AtBottom()
	if last := len(m.tr.turns) - 1; m.follow && m.filter == "" && m.sel != last {
		m.sel, stick = last, true
		m.r.picked = false
	}
	m.sel = max(min(m.sel, len(m.tr.turns)-1), 0)
	m.render(stick)
}

// tickHeader keeps the elapsed time above the output counting.
func (m *model) tickHeader() {
	if m.sel < len(m.tr.turns) && m.running(m.sel) && m.when(m.sel) != m.shown {
		m.render(m.follow && m.out.AtBottom())
	}
}

func (m *model) setFilter(s string) {
	if s == m.filter {
		return
	}
	m.filter = s
	m.rebuild()
	// Keep the current prompt if it still matches, or take the newest that does.
	visible := false
	for _, i := range m.match {
		visible = visible || i == m.sel
	}
	if !visible && len(m.match) > 0 {
		m.sel = m.match[len(m.match)-1]
		m.r.picked = false
	}
	m.follow = s == "" && m.sel == len(m.tr.turns)-1
	m.render(false)
	m.toMatch()
}

// toMatch scrolls to the first line containing the filter text.
func (m *model) toMatch() {
	if m.filter == "" {
		m.goTo(nil)
	} else {
		m.goTo([]string{strings.ToLower(m.filter)})
	}
}

// goTo scrolls to the first line with all of the words, or failing that any of
// them. A tool call is opened if they are nowhere else.
func (m *model) goTo(words []string) {
	if len(m.r.peek) > 0 { // opened for the last match
		m.r.peek = nil
		m.render(false)
	}
	m.out.GotoTop()
	if len(words) == 0 || len(m.match) == 0 || m.sel >= len(m.tr.turns) {
		return
	}
	t := &m.tr.turns[m.sel]
	for _, need := range []int{len(words), 1} {
		if m.scrollTo(words, need) {
			return
		}
		for i := range t.items {
			if t.items[i].kind != itemTool || !t.items[i].mentions(words, need) {
				continue
			}
			m.r.reveal(m.sel, t, i)
			m.render(false)
			if !m.scrollTo(words, need) { // split by wrapping, or cut off
				for l, k := range m.page.folds {
					if k == (foldKey{turn: m.sel, item: i}) {
						m.out.SetYOffset(max(l-2, 0))
					}
				}
			}
			return
		}
	}
}

func (m *model) scrollTo(words []string, need int) bool {
	for i, l := range m.page.lines {
		if hasWords(ansi.Strip(l), words, need) {
			m.out.SetYOffset(max(i-2, 0))
			return true
		}
	}
	return false
}

func (m *model) move(by int) {
	if len(m.match) == 0 {
		return
	}
	at := 0
	for i, t := range m.match {
		if t <= m.sel {
			at = i
		}
	}
	m.choose(m.match[max(min(at+by, len(m.match)-1), 0)])
}

func (m *model) choose(i int) {
	m.follow = m.filter == "" && i == len(m.tr.turns)-1
	if i != m.sel {
		m.sel, m.lastCode, m.r.picked = i, -1, false
		m.render(false)
		m.toMatch()
	}
}

// pick moves the cursor between things that can be opened.
func (m *model) pick(dir int) {
	m.inOut = true
	line := m.out.YOffset - 1
	if dir < 0 {
		line = m.out.YOffset + m.out.Height
	}
	if m.r.picked {
		for l, k := range m.page.folds {
			if k == m.r.cursor {
				line = l
			}
		}
	}
	for l := line + dir; l >= 0 && l < len(m.page.lines); l += dir {
		if k, ok := m.page.folds[l]; ok {
			m.r.cursor, m.r.picked = k, true
			m.render(false)
			if l < m.out.YOffset || l >= m.out.YOffset+m.out.Height {
				m.out.SetYOffset(max(l-m.out.Height/3, 0))
			}
			return
		}
	}
}

func (m *model) say(s string) { m.flash, m.flashedAt = s, m.now() }

func (m *model) copy(s, what string) {
	sure, err := copyText(s)
	switch {
	case err != nil:
		m.say("copy failed: " + oneLine(err.Error()))
	case sure:
		m.say("copied " + what)
	default:
		m.say("copied " + what + ", if your terminal allows it")
	}
}

func (m *model) copyReply() {
	if m.sel < len(m.tr.turns) {
		if s := exchange(&m.tr.turns[m.sel]); s != "" {
			m.copy(s, "prompt and reply")
			return
		}
	}
	m.say("no reply to copy")
}

// exchange is a turn's prompt, as a Markdown quote, followed by its reply. It is
// empty if there is no reply yet.
func exchange(t *turn) string {
	var parts []string
	if t.prompt != noPrompt {
		parts = append(parts, "> "+strings.ReplaceAll(t.prompt, "\n", "\n> "))
	}
	replied := false
	for _, it := range t.items {
		if it.kind == itemText {
			parts, replied = append(parts, it.text), true
		}
	}
	if !replied {
		return ""
	}
	return strings.Join(parts, "\n\n")
}

var fence = regexp.MustCompile("(?ms)^[ ]*```[^\n]*\n(.*?)^[ ]*```[ ]*$")

// copyCode copies the newest code block; pressing it again steps back.
func (m *model) copyCode() {
	var found []string
	if m.sel < len(m.tr.turns) {
		for _, it := range m.tr.turns[m.sel].items {
			if it.kind == itemText {
				for _, f := range fence.FindAllStringSubmatch(it.text, -1) {
					found = append(found, f[1])
				}
			}
		}
	}
	if len(found) == 0 {
		m.say("no code block in this reply")
		return
	}
	m.lastCode = (m.lastCode + 1) % len(found)
	n := len(found) - m.lastCode
	m.copy(found[n-1], fmt.Sprintf("code block %d of %d", n, len(found)))
}

func (m *model) widen(by int) {
	m.size.ListPct = min(max(m.size.ListPct+by, 15), 70)
	m.resize(m.w, m.h)
	saved := loadLayout()
	saved.ListPct = m.size.ListPct
	if err := saved.save(); err != nil {
		m.say("could not save layout: " + err.Error())
	}
}

// saveHeight remembers the split with the agent's pane when it has been dragged.
func (m *model) saveHeight() {
	out, err := exec.Command("tmux", "display-message", "-p", "-t", os.Getenv("TMUX_PANE"),
		"#{window_zoomed_flag} #{pane_active} #{window_panes} #{pane_height} #{window_height}").Output()
	if err != nil || !m.sawHeight(string(out)) {
		return
	}
	if err := exec.Command("tmux", setShare(m.size.AgentPct)...).Run(); err != nil {
		m.say("could not keep this size: " + oneLine(err.Error()))
	}
}

// sawHeight takes what tmux says of the split, and reports whether it was dragged to a new
// one. Rounding up keeps the size stable from one launch to the next.
func (m *model) sawHeight(state string) bool {
	var zoomed, active, panes, mine, total int
	if _, err := fmt.Sscan(state, &zoomed, &active, &panes, &mine, &total); err != nil || panes != 2 || total < 10 {
		return false
	}
	if zoomed != 0 {
		// Closing the history does not resize this pane, so opening it again will
		// not report a new window size: note it now, or the next resize is missed.
		if active == 0 {
			m.winH, m.paneH = total, mine
		}
		return false
	}
	// Only the split changing counts, not the whole window. When that is resized quickly,
	// tmux tells of its last size at an earlier step, and of the same one again.
	dragged := total == m.winH && mine != m.paneH
	m.winH, m.paneH = total, mine
	pct := ((total-mine-1)*100 + total - 1) / total
	// Compared with this window's own share, as another window may have saved its own. A
	// small difference is only keepShare's rounding.
	if d := pct - m.size.AgentPct; !dragged || d >= -2 && d <= 2 {
		return false
	}
	m.size.AgentPct = pct
	saved := loadLayout()
	saved.AgentPct = pct
	if err := saved.save(); err != nil {
		m.say("could not save layout: " + err.Error())
	}
	return true
}

func (m *model) running(i int) bool {
	t := &m.tr.turns[i]
	return m.state != "" && i == len(m.tr.turns)-1 && !t.done &&
		(!t.command || t.replied) && t.last.After(m.started)
}

func spinner(now time.Time) string {
	frames := []rune("⠋⠙⠹⠸⠼⠴⠦⠧⠇⠏")
	return string(frames[int(now.UnixMilli()/pollEvery.Milliseconds())%len(frames)])
}

func (m *model) icon(i int) string {
	t := &m.tr.turns[i]
	switch {
	case m.running(i):
		return warn.Render(spinner(m.now()))
	case t.interrupted:
		return warn.Render("■")
	case t.failed:
		return bad.Render("✗")
	case t.done:
		return good.Render("✓")
	}
	return dim.Render("·")
}

// when says at what time a turn started and how long it took.
func (m *model) when(i int) string {
	t := &m.tr.turns[i]
	var parts []string
	if !t.at.IsZero() {
		parts = append(parts, t.at.Local().Format("15:04"))
	}
	if m.running(i) {
		parts = append(parts, shortDuration(t.took+max(m.now().Sub(t.busyFrom), 0)))
	} else if t.took > 0 {
		parts = append(parts, shortDuration(t.took))
	}
	return strings.Join(parts, " · ")
}

// stats adds how many tools a turn used, which the output shows separately.
func (m *model) stats(i int) string {
	var parts []string
	if s := m.when(i); s != "" {
		parts = append(parts, s)
	}
	if n, failed := m.tr.turns[i].tools(); failed > 0 {
		parts = append(parts, fmt.Sprintf("%s, %d failed", plural(n, "tool"), failed))
	} else if n > 0 {
		parts = append(parts, plural(n, "tool"))
	}
	return strings.Join(parts, " · ")
}

// rebuild recomputes which prompts are listed and where each one sits.
func (m *model) rebuild() {
	m.match, m.list = m.match[:0], m.list[:0]
	want := strings.ToLower(m.filter)
	var day time.Time
	for i := range m.tr.turns {
		t := &m.tr.turns[i]
		if want != "" && !strings.Contains(strings.ToLower(t.prompt), want) &&
			!strings.Contains(strings.ToLower(t.text(1<<20)), want) {
			continue
		}
		if !t.at.IsZero() && !sameDay(t.at, day) {
			if !day.IsZero() || !sameDay(t.at, m.now()) {
				m.list = append(m.list, listLine{turn: -1 - i})
			}
			day = t.at
		}
		m.match = append(m.match, i)
		m.list = append(m.list, listLine{i, true}, listLine{i, false})
	}
	m.top = keepVisible(m.list, m.sel, m.top, m.rows())
}

// keepVisible returns the first line to show so that the chosen entry is on screen.
func keepVisible(list []listLine, sel, top, rows int) int {
	for l, e := range list {
		if e.turn == sel && e.first {
			if l < top || l == 1 {
				top = max(l-1, 0)
			}
			if l+2 > top+rows {
				top = l + 2 - rows
			}
		}
	}
	return max(min(top, len(list)-rows), 0)
}

func (m *model) render(toBottom bool) {
	if m.r.md == nil {
		return // no size yet
	}
	m.rebuild()
	if m.sel >= len(m.tr.turns) || len(m.match) == 0 {
		msg := dim.Render("No prompts in this session.")
		if m.filter != "" {
			msg = dim.Render("No prompt or output contains that.")
		} else if m.state != "" {
			msg, toBottom = ansi.Wrap(m.welcome, m.out.Width, ""), false
		}
		m.page = page{lines: strings.Split(msg, "\n")}
	} else {
		m.shown = m.when(m.sel)
		m.page = m.r.turn(m.sel, &m.tr.turns[m.sel], dim.Render(m.shown))
	}
	if m.r.picked { // it may just have been folded away
		m.r.picked = false
		for _, k := range m.page.folds {
			m.r.picked = m.r.picked || k == m.r.cursor
		}
	}
	m.out.SetContent(strings.Join(m.page.lines, "\n"))
	if toBottom {
		m.out.GotoBottom()
	}
}

func (m *model) listLines(w int) []string {
	var out []string
	for l := m.top; l < len(m.list) && len(out) < m.rows(); l++ {
		e := m.list[l]
		if e.turn < 0 {
			out = append(out, dim.Render("── "+dayName(m.tr.turns[-1-e.turn].at)+" ──"))
			continue
		}
		bar, text := "  ", lipgloss.NewStyle()
		if e.turn == m.sel {
			bar, text = title.Render("▌")+" ", bold
		}
		if e.first {
			out = append(out, bar+m.icon(e.turn)+" "+text.Render(ansiCut(oneLine(m.tr.turns[e.turn].prompt), w-5)))
		} else {
			out = append(out, bar+"  "+dim.Render(ansiCut(m.stats(e.turn), w-5)))
		}
	}
	return out
}

func (m *model) View() string {
	if m.w < minListW+minOutW || m.h < 4 {
		return ansiCut("GoLLuM: pane too small", m.w)
	}
	lw := m.listW()
	name := fmt.Sprintf("Prompts (%d)", len(m.tr.turns))
	if m.filter != "" || m.typing {
		name = fmt.Sprintf("Prompts (%d/%d)  /%s", len(m.match), len(m.tr.turns), m.filter)
		if m.typing {
			name += "▏"
		}
	}
	out := "Output"
	if m.out.TotalLineCount() > m.out.Height {
		out += fmt.Sprintf("  %.0f%%", m.out.ScrollPercent()*100)
	}
	switch {
	case m.err != nil:
		out = "Error: " + oneLine(m.err.Error())
	case m.flash != "":
		out += "  " + m.flash
	}
	var listHint, outHint string
	if m.focused {
		switch {
		case m.typing:
			listHint = "enter keep · esc clear"
		case m.filter != "":
			listHint = "↑↓ choose · esc clear"
		default:
			listHint = "↑↓ choose · / filter"
			if m.state != "" {
				listHint += " · r run again"
			}
		}
		if m.inOut {
			outHint = "? keys · y copy prompt + reply · c copy code block · ↑↓ scroll · tab pick · enter open · t steps · ← prompts"
		} else {
			outHint = "? keys · y copy prompt + reply · c copy code block · → output · t steps · < > width"
		}
		if m.quitHint != "" {
			outHint = m.quitHint + " · " + outHint
		}
	} else if m.switchKey != "" {
		// The keys only reach this pane once it has focus.
		outHint = m.switchKey + " or click here · then y copy prompt + reply · c copy code block"
	}
	body := strings.Split(m.out.View(), "\n")
	if m.ask != "" {
		out, body = "Run again", m.askLines()
		listHint, outHint = "", "←→ choose · enter select · y yes · esc or n no"
	}
	over := m.ask != "" || m.help
	if m.help {
		out, body = "Keys", keyLines(m.keys())
		listHint, outHint = "", "any key to close"
	}
	return lipgloss.JoinHorizontal(lipgloss.Top,
		box(name, listHint, m.listLines(lw-2), lw, m.h, m.focused && !m.inOut && !over),
		box(out, outHint, body, m.w-lw, m.h, m.focused && (m.inOut || over)))
}

func viewFile(path string) error {
	st, err := os.Stat(path)
	if err != nil {
		return err
	}
	if st.IsDir() {
		return errors.New(path + " is a directory")
	}
	return runViewer(path, "")
}
