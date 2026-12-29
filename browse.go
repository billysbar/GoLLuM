package main

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync/atomic"
	"time"
	"unicode"

	"github.com/charmbracelet/bubbles/viewport"
	tea "github.com/charmbracelet/bubbletea"
	"github.com/charmbracelet/lipgloss"
	"github.com/charmbracelet/x/ansi"
)

type syncDone struct {
	stats syncStats
	err   error
}

const (
	previewFrom  = 90 // narrower windows show only the list
	previewAfter = 100 * time.Millisecond
	maxPreviews  = 5 // transcripts kept, as some are large
)

// entryKey tells a preview what it is for.
type entryKey struct {
	session int64
	turn    int
	query   string // decides what a search result is scrolled to
}

type previewDue struct{ key entryKey }

type previewLoaded struct {
	session int64
	gen     int
	tr      transcript
	err     error
}

// browser lists archived sessions, or prompts matching a search, beside a preview
// of the chosen one, and opens them in a session view.
type browser struct {
	st       *store
	agent    *agent
	ctx      context.Context
	style    string
	w, h     int
	folder   scope
	all      bool // every folder, not only the current one
	rows     []entry
	list     []listLine // turn is an index into rows
	sel      int
	top      int
	query    string
	typing   bool
	syncing  bool
	done     atomic.Int64
	total    atomic.Int64
	note     string
	open     *model
	reading  int64      // session shown in open
	checking bool       // whether the session to resume is open already
	resume   *resumable // session to continue once the browser has closed
	help     bool       // the keys are listed in place of everything else
	forget   string     // session that "forget it?" is being asked about
	erasing  bool       // it is being deleted

	wanted entryKey // preview asked for last
	shown  entryKey // preview in pv
	pv     viewport.Model
	r      renderer
	loaded map[int64]transcript
	recent []int64 // keys of loaded, oldest first
	gen    int     // raised when the archive changes under loaded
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
	if dir, err := os.Getwd(); err == nil {
		b.folder = folderScope(dir)
	}
	b.start()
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

// start shows the current folder's sessions, or all of them if it has none.
func (b *browser) start() {
	if b.all = len(b.folder.exact) == 0; !b.all {
		b.reload()
		b.all = len(b.rows) == 0
	}
	b.reload()
}

func (b *browser) scope() scope {
	if b.all {
		return scope{}
	}
	return b.folder
}

// reload lists sessions or matches again, keeping the same one chosen if it is
// still there.
func (b *browser) reload() {
	was := b.key()
	var err error
	if strings.TrimSpace(b.query) == "" {
		b.rows, err = b.st.sessions(b.scope())
	} else {
		b.rows, err = b.st.search(b.query, b.scope())
	}
	b.note = ""
	if err != nil {
		b.note = "Error: " + oneLine(err.Error())
	}
	b.sel = max(min(b.sel, len(b.rows)-1), 0)
	b.list = b.list[:0]
	var day time.Time
	for i, e := range b.rows {
		if e.session == was.session && e.turn == was.turn {
			b.sel = i
		}
		if !sameDay(e.at, day) {
			b.list, day = append(b.list, listLine{turn: -1 - i}), e.at
		}
		b.list = append(b.list, listLine{i, true}, listLine{i, false})
	}
}

// find changes what is searched for and goes to the newest result.
func (b *browser) find(query string) {
	b.query, b.rows, b.sel, b.top = query, nil, 0, 0
	b.reload()
}

// key identifies the chosen entry; it is zero if there is none.
func (b *browser) key() entryKey {
	if b.sel >= len(b.rows) {
		return entryKey{}
	}
	return entryKey{b.rows[b.sel].session, b.rows[b.sel].turn, b.query}
}

func (b *browser) lines() int { return max(b.h-2, 1) }

func (b *browser) visible() int { return max(b.lines()/2, 1) }

func (b *browser) move(by int) { b.sel = max(min(b.sel+by, len(b.rows)-1), 0) }

func (b *browser) listW() int {
	if b.w < previewFrom {
		return b.w
	}
	return min(b.w*2/5, 70)
}

// preview shows the chosen entry beside the list. Reading a session can be slow,
// so that waits until the choice has settled and happens in the background.
func (b *browser) preview() tea.Cmd {
	key := b.key()
	if b.open != nil || b.listW() == b.w || key == b.wanted {
		return nil
	}
	b.wanted = key
	if key.session == 0 || b.show() {
		return nil
	}
	return tea.Tick(previewAfter, func(time.Time) tea.Msg { return previewDue{key} })
}

func (b *browser) loadPreview(key entryKey) tea.Cmd {
	if key != b.wanted {
		return nil // moved on
	}
	if b.show() {
		return nil
	}
	st, gen := b.st, b.gen
	return func() tea.Msg {
		tr, err := st.load(key.session)
		return previewLoaded{key.session, gen, tr, err}
	}
}

func (b *browser) keep(msg previewLoaded) {
	if msg.gen != b.gen {
		return // the archive has changed since; it is being read again
	}
	if msg.err != nil {
		b.note = "Error: " + oneLine(msg.err.Error())
		return
	}
	if b.loaded == nil {
		b.loaded = map[int64]transcript{}
	}
	if _, ok := b.loaded[msg.session]; !ok {
		b.recent = append(b.recent, msg.session)
	}
	b.loaded[msg.session] = msg.tr
	if len(b.recent) > maxPreviews {
		delete(b.loaded, b.recent[0])
		b.recent = b.recent[1:]
	}
	if msg.session == b.wanted.session {
		b.show()
	}
}

// show fills the preview, if its session has been read.
func (b *browser) show() bool {
	tr, ok := b.loaded[b.wanted.session]
	if !ok || b.wanted != b.key() {
		return false
	}
	w, h := max(b.w-b.listW()-2, 10), b.lines()
	if e := b.rows[b.sel]; e.turn >= 0 {
		m := b.view(tr, e)
		m.fit(w, h)
		m.goTo(searchWords(b.query))
		b.pv = m.out
	} else {
		b.r.style = b.style
		if err := b.r.resize(w); err != nil {
			b.note = "Error: " + oneLine(err.Error())
			return true
		}
		b.pv = viewport.New(w, h)
		b.pv.SetContent(strings.Join(b.overview(&tr, e), "\n"))
	}
	b.shown = b.wanted
	return true
}

// overview is a session at a glance: its latest prompts and how it ended.
func (b *browser) overview(tr *transcript, e entry) []string {
	w := b.r.width
	where := e.project
	if where == "" {
		where = "folder not recorded"
	}
	p := page{}
	if tr.branch != "" {
		where += " · " + tr.branch
	}
	p.add(dim.Render(ansiCut(where+" · "+plural(e.prompts, "prompt"), w)))
	p.gap()
	if notes, _ := loadNotes(); notes[e.id].Text != "" {
		n := notes[e.id]
		p.add(accent.Render(ansiCut(noteMark+n.Text, w-12)) + dim.Render(" · "+ago(n.At, time.Now())))
		p.gap()
	}
	if tr.recap.text != "" {
		p.add(rule(tr.recapHeading(time.Now()), w))
		p.add(ansi.Wrap(tr.recap.text, w, ""))
		p.gap()
	}
	clock, n := "15:04", len(tr.turns)
	if n > 0 && !sameDay(tr.turns[0].at, tr.turns[n-1].at) {
		clock = "_2 Jan 15:04"
	}
	from := max(n-max(b.lines()/2-2, 3), 0)
	if from > 0 {
		p.add(dim.Render("… " + plural(from, "earlier prompt")))
	}
	for i := from; i < n; i++ {
		at := strings.Repeat(" ", len(clock))
		if t := tr.turns[i].at; !t.IsZero() {
			at = t.Local().Format(clock)
		}
		p.add(dim.Render(at) + "  " + ansiCut(oneLine(tr.turns[i].prompt), max(w-len(clock)-2, 0)))
	}
	for i := n - 1; i >= 0; i-- {
		if reply := closing(&tr.turns[i]); len(reply) > 0 {
			p.gap()
			p.add(rule("Last reply", w))
			for _, s := range reply {
				p.gap()
				p.add(b.r.markdown(s))
			}
			break
		}
	}
	return p.lines
}

// closing is the prose at the end of a reply, or all of it if nothing marks the end.
func closing(t *turn) []string {
	var out []string
	for i := max(answerAt(t), 0); i < len(t.items); i++ {
		if t.items[i].kind == itemText {
			out = append(out, t.items[i].text)
		}
	}
	return out
}

// searchWords splits a search as the archive does, near enough to find the
// matches on screen.
func searchWords(query string) []string {
	var out []string
	for _, w := range strings.Fields(strings.ToLower(query)) {
		if w = strings.TrimFunc(w, func(r rune) bool { return !unicode.IsLetter(r) && !unicode.IsNumber(r) }); w != "" {
			out = append(out, w)
		}
	}
	return out
}

func (b *browser) Update(msg tea.Msg) (tea.Model, tea.Cmd) {
	cmd := b.update(msg)
	return b, tea.Batch(cmd, b.preview())
}

func (b *browser) update(msg tea.Msg) tea.Cmd {
	switch msg := msg.(type) {
	case tick:
		if b.open != nil {
			b.open.refresh()
		}
		return nextTick()
	case syncDone:
		b.syncing = false
		b.reload()
		if msg.stats.updated > 0 { // what has been read may be out of date
			b.gen++
			b.loaded, b.recent, b.wanted = nil, nil, entryKey{}
		}
		if msg.err != nil {
			b.note = "Some sessions were not archived: " + oneLine(msg.err.Error())
		}
		return nil
	case previewDue:
		return b.loadPreview(msg.key)
	case resumeChecked:
		return b.resumeOrSay(msg)
	case forgotten:
		b.erased(msg)
		return nil
	case previewLoaded:
		b.keep(msg)
		return nil
	case tea.WindowSizeMsg:
		b.w, b.h = msg.Width, msg.Height
		b.wanted = entryKey{} // lay the preview out again
	case tea.KeyMsg:
		if b.open != nil && !b.open.typing && !b.open.help {
			switch msg.String() {
			case "q", "ctrl+c":
				return tea.Quit
			case "o":
				return b.resumeSession()
			case "backspace":
				b.open = nil
				return nil
			case "esc":
				if b.open.filter == "" && !b.open.r.picked {
					b.open = nil
					return nil
				}
			}
		}
	}
	if b.open != nil {
		_, cmd := b.open.Update(msg)
		return cmd
	}
	switch msg := msg.(type) {
	case tea.KeyMsg:
		return b.press(msg)
	case tea.MouseMsg:
		if b.erasing {
			return nil
		}
		b.forget = "" // the question is about the chosen session, which may change
		if b.help {
			b.help = msg.Action != tea.MouseActionPress
			return nil
		}
		left := msg.X < b.listW()
		switch {
		case msg.Button == tea.MouseButtonWheelUp && !left:
			b.pv.ScrollUp(3)
		case msg.Button == tea.MouseButtonWheelDown && !left:
			b.pv.ScrollDown(3)
		case msg.Button == tea.MouseButtonWheelUp:
			b.move(-1)
		case msg.Button == tea.MouseButtonWheelDown:
			b.move(1)
		case left && msg.Button == tea.MouseButtonLeft && msg.Action == tea.MouseActionPress:
			l := b.top + msg.Y - 1
			if msg.Y < 1 || msg.Y >= b.h-1 || l >= len(b.list) || b.list[l].turn < 0 {
				return nil
			}
			if i := b.list[l].turn; i == b.sel {
				b.enter()
			} else {
				b.sel = i
			}
		}
	}
	return nil
}

func (b *browser) press(msg tea.KeyMsg) tea.Cmd {
	if b.help && msg.Type != tea.KeyCtrlC {
		b.help = false
		return nil
	}
	if b.erasing {
		return nil // leaving now would stop it half way, and it only takes seconds
	}
	if !b.syncing {
		b.note = ""
	}
	if id := b.forget; id != "" && msg.Type != tea.KeyCtrlC {
		b.forget = ""
		if s := msg.String(); s != "y" && s != "Y" {
			return nil
		}
		b.erasing = true
		return func() tea.Msg {
			left, err := b.st.forget(id)
			return forgotten{len(left) > 0, err}
		}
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
			b.find("")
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
			b.find(s)
		}
		return nil
	}
	switch msg.String() {
	case "q":
		return tea.Quit
	case "?":
		b.help = true
	case "/":
		b.typing = true
	case "o":
		return b.resumeSession()
	case "D":
		b.askForget()
	case "a":
		if len(b.folder.exact) > 0 {
			b.all = !b.all
			b.reload()
		}
	case " ":
		b.pv.HalfPageDown()
	case "b":
		b.pv.HalfPageUp()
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

// forgotten says how deleting a session went.
type forgotten struct {
	left bool // the agent still has its own copy
	err  error
}

func (b *browser) askForget() {
	key := b.key()
	if key.session == 0 {
		return
	}
	if b.syncing {
		b.note = "wait until archiving is done, then press D again"
		return
	}
	id, err := b.st.idOf(key.session)
	if err != nil {
		b.note = "Error: " + oneLine(err.Error())
		return
	}
	b.forget = id
}

func (b *browser) erased(msg forgotten) {
	b.erasing = false
	b.reload()
	b.gen++
	b.loaded, b.recent, b.wanted = nil, nil, entryKey{}
	switch {
	case msg.err != nil:
		b.note = "Error: " + oneLine(msg.err.Error())
	case msg.left:
		b.note = "forgotten here, but " + b.agent.name + " still has its own copy"
	default:
		b.note = "forgotten"
	}
}

// resumeChecked says whether a session about to be resumed is open already.
type resumeChecked struct {
	session resumable
	open    bool
	job     bool  // open in the background, so it has no window
	err     error // from going to its window
}

// say shows a message where the user is looking.
func (b *browser) say(s string) {
	if b.open != nil {
		b.open.say(s)
	} else {
		b.note = s
	}
}

// resumeSession closes the browser to continue the chosen session, or says why
// that is not possible. A session that is open already is shown instead: a second
// copy would write to the same file.
func (b *browser) resumeSession() tea.Cmd {
	id := b.reading
	if b.open == nil {
		id = b.key().session
	}
	if id == 0 || b.checking {
		return nil
	}
	r, err := b.st.resumable(id)
	if err != nil {
		b.say("cannot resume: " + oneLine(err.Error()))
		return nil
	}
	b.checking = true
	return func() tea.Msg {
		s, open := openSession(b.ctx, b.agent, r.id)
		msg := resumeChecked{session: r, open: open, job: s.job != ""}
		if open && !msg.job {
			msg.err = s.goThere(b.ctx)
		}
		return msg
	}
}

func (b *browser) resumeOrSay(msg resumeChecked) tea.Cmd {
	b.checking = false
	switch {
	case !msg.open:
		b.resume = &msg.session
		return tea.Quit
	case msg.job:
		b.say("it is already running in the background: open it from gollum live")
	case msg.err != nil:
		b.say("it is already open in another window: " + oneLine(msg.err.Error()))
	default:
		b.say("it was already open, so this went to its window")
	}
	return nil
}

func (b *browser) enter() {
	if b.sel >= len(b.rows) {
		return
	}
	e := b.rows[b.sel]
	tr, ok := b.loaded[e.session]
	if !ok {
		var err error
		if tr, err = b.st.load(e.session); err != nil {
			b.note = "Error: " + oneLine(err.Error())
			return
		}
	}
	m := b.view(tr, e)
	m.quitHint = "esc back · o resume session"
	m.resize(b.w, b.h)
	if e.turn >= 0 {
		m.goTo(searchWords(b.query))
	}
	b.open, b.reading = m, e.session
}

// view is a session view at an entry's prompt, or at the last one.
func (b *browser) view(tr transcript, e entry) *model {
	m := newModel(tr, b.style)
	m.sel = max(len(tr.turns)-1, 0)
	if e.turn >= 0 {
		m.sel = min(e.turn, m.sel)
	}
	m.follow = false
	return m
}

func (b *browser) listLines(w int) []string {
	var out []string
	for l := b.top; l < len(b.list) && len(out) < b.lines(); l++ {
		at := b.list[l]
		if at.turn < 0 {
			out = append(out, dim.Render("── "+dayHeading(b.rows[-1-at.turn].at, time.Now())+" ──"))
			continue
		}
		e := b.rows[at.turn]
		bar, text := "  ", lipgloss.NewStyle()
		if at.turn == b.sel {
			bar, text = title.Render("▌")+" ", bold
		}
		if at.first {
			name := oneLine(e.title)
			if name == "" {
				name = "(untitled)"
			}
			out = append(out, bar+text.Render(ansiCut(name, w-3)))
			continue
		}
		var info string
		if e.turn >= 0 {
			info = highlight(nearMatch(oneLine(e.snippet), w/3))
		} else {
			info = dim.Render(e.at.Local().Format("15:04") + " · " + plural(e.prompts, "prompt"))
			if e.project != "" && (b.all || !slices.Contains(b.folder.exact, e.project)) {
				name := filepath.Base(e.project)
				info += dim.Render(" · ") + repoStyle(name).Render(name)
			}
		}
		out = append(out, bar+"  "+ansiCut(info, w-5))
	}
	return out
}

func (b *browser) heading() string {
	where := "this folder"
	if b.all {
		where = "all folders"
	}
	name := fmt.Sprintf("%s · %s (%d)", b.agent.name, where, len(b.rows))
	if b.query != "" || b.typing {
		count := fmt.Sprint(len(b.rows))
		if len(b.rows) == maxHits {
			count = fmt.Sprintf("newest %d", maxHits)
		}
		name = fmt.Sprintf("Search %s (%s)  /%s", where, count, b.query)
		if b.typing {
			name += "▏"
		}
	}
	if b.syncing {
		name += fmt.Sprintf("  archiving %d/%d", b.done.Load(), b.total.Load())
	}
	if b.erasing {
		name += "  forgetting…"
	}
	return name
}

func (b *browser) View() string {
	if b.open != nil {
		return b.open.View()
	}
	if b.w < 30 || b.h < 5 {
		return ansiCut("GoLLuM: window too small", b.w)
	}
	if b.help {
		return box("Keys", "any key to close", keyLines(browseKeys), b.w, b.h, true)
	}
	b.top = keepVisible(b.list, b.sel, b.top, b.lines())
	lw := b.listW()
	lines := b.listLines(lw - 2)
	other := "a all folders"
	if b.all {
		other = "a this folder"
	}
	if len(b.folder.exact) == 0 {
		other = ""
	}
	if len(b.rows) == 0 && !b.syncing {
		lines = []string{dim.Render("  Nothing found.")}
		if !b.all {
			lines = []string{dim.Render("  Nothing in this folder."), dim.Render("  Press a to look in all of them.")}
			if b.typing {
				lines[1] = dim.Render("  Press enter, then a, to look in all.")
			}
		}
	}
	hint, more := "enter open · o resume · / search · ? keys · q quit", "space/b scroll"
	if other != "" {
		more = other + " · " + more
	}
	if b.typing {
		hint, more = "type to search · enter keep · esc clear", ""
	}
	if b.forget != "" {
		hint = bad.Render("forget it for good? y yes · n no")
	}
	if lw == b.w {
		if other != "" && !b.typing {
			hint = strings.Replace(hint, " · q", " · "+other+" · q", 1)
		}
		if b.note != "" {
			hint = bad.Render(b.note)
		}
		return box(b.heading(), hint, lines, b.w, b.h, true)
	}
	if b.note != "" {
		more = bad.Render(b.note)
	}
	name, body := "Preview", []string(nil)
	if key := b.key(); key.session != 0 {
		if s := oneLine(b.rows[b.sel].title); s != "" {
			name = s
		}
		if key == b.shown {
			body = strings.Split(b.pv.View(), "\n")
		} else {
			body = []string{dim.Render("Loading…")}
		}
	}
	return lipgloss.JoinHorizontal(lipgloss.Top,
		box(b.heading(), hint, lines, lw, b.h, true),
		box(name, more, body, b.w-lw, b.h, false))
}

func dayHeading(t, now time.Time) string {
	switch {
	case sameDay(t, now):
		return "Today"
	case sameDay(t, now.AddDate(0, 0, -1)):
		return "Yesterday"
	}
	return dayName(t)
}

// nearMatch shortens what comes before a snippet's first match to n characters, so
// that a narrow list does not cut the match off.
func nearMatch(s string, n int) string {
	before, rest, ok := strings.Cut(s, "\x02")
	r := []rune(before)
	if !ok || len(r) <= n {
		return s
	}
	return "…" + string(r[len(r)-n:]) + "\x02" + rest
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
