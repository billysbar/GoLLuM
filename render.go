package main

import (
	"fmt"
	"strings"
	"time"

	"github.com/charmbracelet/glamour"
	"github.com/charmbracelet/lipgloss"
	"github.com/charmbracelet/x/ansi"
)

const (
	groupFrom       = 3 // shorter runs of tool calls are listed individually
	maxResultLines  = 200
	diffPreview     = 12
	maxDiffLines    = 1000
	maxCachedChunks = 2000
)

var (
	colAccent = lipgloss.AdaptiveColor{Light: "130", Dark: "173"}
	colDim    = lipgloss.AdaptiveColor{Light: "243", Dark: "245"}
	accent    = lipgloss.NewStyle().Foreground(colAccent)
	title     = accent.Bold(true)
	bold      = lipgloss.NewStyle().Bold(true)
	dim       = lipgloss.NewStyle().Foreground(colDim)
	good      = lipgloss.NewStyle().Foreground(lipgloss.AdaptiveColor{Light: "28", Dark: "71"})
	bad       = lipgloss.NewStyle().Foreground(lipgloss.AdaptiveColor{Light: "124", Dark: "167"})
	warn      = lipgloss.NewStyle().Foreground(lipgloss.AdaptiveColor{Light: "136", Dark: "179"})
	toolName  = lipgloss.NewStyle().Foreground(lipgloss.AdaptiveColor{Light: "30", Dark: "73"}).Bold(true)
	border    = lipgloss.NewStyle().Foreground(lipgloss.AdaptiveColor{Light: "250", Dark: "240"})
	hit       = lipgloss.NewStyle().Foreground(colAccent).Bold(true).Underline(true)
)

// foldKey identifies something that can be opened: a tool call, a run of them, or
// all of a turn's steps.
type foldKey struct {
	turn, item int
	group      bool
}

// stepsKey is the line standing in for everything a turn did besides talking.
func stepsKey(turn int) foldKey { return foldKey{turn: turn, item: -1} }

type page struct {
	lines []string
	folds map[int]foldKey // by line
}

func (p *page) add(s string) { p.lines = append(p.lines, strings.Split(s, "\n")...) }

func (p *page) gap() {
	if n := len(p.lines); n > 0 && p.lines[n-1] != "" {
		p.lines = append(p.lines, "")
	}
}

// renderer turns a turn into lines. Finished markdown is cached, so a long
// reply is not laid out again each time it grows.
type renderer struct {
	style  string
	width  int
	md     *glamour.TermRenderer
	cache  map[string]string
	open   map[foldKey]bool // the opposite of what steps and all say
	peek   map[foldKey]bool // open only while a filter matches inside
	steps  bool             // every turn's steps shown
	all    bool             // every tool call open
	cursor foldKey
	picked bool // cursor is shown
}

func (r *renderer) resize(w int) error {
	if w == r.width && r.md != nil {
		return nil
	}
	md, err := glamour.NewTermRenderer(glamour.WithStandardStyle(r.style), glamour.WithWordWrap(max(w-2, 10)))
	if err != nil {
		return err
	}
	r.width, r.md, r.cache = w, md, map[string]string{}
	return nil
}

func (r *renderer) isOpen(k foldKey) bool {
	usual := r.all
	if k.item < 0 {
		usual = r.steps
	}
	return r.peek[k] || usual != r.open[k]
}

func (r *renderer) toggle(k foldKey) {
	want := !r.isOpen(k)
	delete(r.peek, k)
	if r.isOpen(k) != want {
		r.open[k] = !r.open[k]
	}
}

// more shows the next level of detail in every turn: only the reply, then the
// steps, then everything open. It goes on from what the given turn shows now.
func (r *renderer) more(turn int) {
	switch open := r.isOpen(stepsKey(turn)); {
	case open && r.all:
		r.steps, r.all = false, false
	case open:
		r.steps, r.all = true, true
	default:
		r.steps, r.all = true, false
	}
	r.open, r.peek = map[foldKey]bool{}, nil
}

// reveal opens a tool call and whatever it is folded into.
func (r *renderer) reveal(idx int, t *turn, i int) {
	first := i
	for plainTool(&t.items[i]) && first > 0 && plainTool(&t.items[first-1]) {
		first--
	}
	r.peek = map[foldKey]bool{
		stepsKey(idx):                         true,
		{turn: idx, item: first, group: true}: true,
		{turn: idx, item: i}:                  true,
	}
}

// plainTool reports whether an item is a tool call that can join a group. Edits
// are always listed individually.
func plainTool(it *item) bool { return it.kind == itemTool && len(it.diff) == 0 }

func (r *renderer) markdown(s string) string {
	if out, ok := r.cache[s]; ok {
		return out
	}
	out, err := r.md.Render(s)
	if err != nil {
		out = ansi.Wrap(s, r.width, "")
	}
	out = strings.Trim(out, "\n")
	if len(r.cache) >= maxCachedChunks {
		clear(r.cache)
	}
	r.cache[s] = out
	return out
}

func (r *renderer) turn(idx int, t *turn, status string) page {
	p := page{folds: map[int]foldKey{}}
	p.add(title.Render(ansi.Wrap(t.prompt, r.width, "")))
	p.add(status)
	steps := r.summary(&p, idx, t)
	answer := answerAt(t)
	for i := 0; i < len(t.items); i++ {
		it := &t.items[i]
		if it.kind == itemTool && !steps {
			continue
		}
		if i == answer {
			p.gap()
			p.add(rule("Answer", r.width))
		}
		switch it.kind {
		case itemText:
			p.gap()
			p.add(r.markdown(it.text))
			p.gap()
		case itemNote:
			p.gap()
			p.add(dim.Render(ansi.Wrap(it.text, r.width, "")))
		case itemSummary:
			p.gap()
			p.add(dim.Italic(true).Render(ansi.Wrap(it.text, r.width, "")))
			p.gap()
		case itemUser:
			p.gap()
			for _, l := range strings.Split(ansi.Wrap(it.text, max(r.width-2, 10), ""), "\n") {
				p.add(accent.Render("┃ ") + bold.Render(l))
			}
			p.gap()
		case itemTool:
			if len(it.diff) > 0 {
				r.edit(&p, foldKey{turn: idx, item: i}, it)
				continue
			}
			end := i + 1
			for end < len(t.items) && plainTool(&t.items[end]) {
				end++
			}
			run := t.items[i:end]
			if len(run) >= groupFrom {
				k := foldKey{turn: idx, item: i, group: true}
				r.group(&p, k, run, t.done)
				if !r.isOpen(k) {
					i = end - 1
					continue
				}
			}
			for j := range run {
				r.tool(&p, foldKey{turn: idx, item: i + j}, &run[j], t.done)
			}
			i = end - 1
		}
	}
	return p
}

// answerAt finds the reply's closing part: the prose after the last tool call. It
// is -1 if there is nothing to tell it apart from.
func answerAt(t *turn) int {
	if !t.done || t.interrupted {
		return -1
	}
	at, tooled := -1, false
	for i := len(t.items) - 1; i >= 0; i-- {
		switch t.items[i].kind {
		case itemTool:
			tooled = true
		case itemText:
			if tooled {
				return at
			}
			at = i
		}
	}
	return -1
}

func rule(name string, w int) string {
	return dim.Render("── "+name+" ") + border.Render(strings.Repeat("─", max(w-4-ansi.StringWidth(name), 0)))
}

// summary adds the line that stands for all of a turn's tool calls, and reports
// whether they should be listed.
func (r *renderer) summary(p *page, idx int, t *turn) bool {
	n, failed := t.tools()
	if n == 0 {
		return false
	}
	added, removed, waiting := 0, 0, -1
	files := map[string]bool{}
	for i := range t.items {
		it := &t.items[i]
		if it.kind != itemTool {
			continue
		}
		if !it.done {
			waiting = i
		}
		if len(it.diff) > 0 {
			plus, minus := it.changes()
			added, removed, files[it.text] = added+plus, removed+minus, true
		}
	}
	detail, status := plural(n, "tool"), ""
	if len(files) > 0 {
		detail += " · " + plural(len(files), "file") + " edited"
		status = changeCount(added, removed)
	}
	if failed > 0 {
		status = strings.TrimSpace(status + "  " + bad.Render(fmt.Sprintf("%d failed", failed)))
	}
	if waiting >= 0 && !t.done {
		it := &t.items[waiting]
		detail = plural(n, "tool") + " · " + it.tool + " " + toolSummary(it)
		status = warn.Render("running")
	}
	k := stepsKey(idx)
	r.fold(p, k, bold.Render("Steps"), dim.Render(detail), status)
	return r.isOpen(k)
}

func changeCount(added, removed int) string {
	return good.Render(fmt.Sprintf("+%d", added)) + " " + bad.Render(fmt.Sprintf("-%d", removed))
}

// fold adds a clickable line with an open/closed marker.
func (r *renderer) fold(p *page, k foldKey, label, detail, status string) {
	mark := "▸ "
	if r.isOpen(k) {
		mark = "▾ "
	}
	if r.picked && k == r.cursor {
		mark = title.Reverse(true).Render(strings.TrimSpace(mark)) + " "
	} else {
		mark = dim.Render(mark)
	}
	room := r.width - 2 - ansi.StringWidth(label) - ansi.StringWidth(status) - 3
	p.folds[len(p.lines)] = k
	p.add(mark + label + " " + ansi.Truncate(oneLine(detail), max(room, 0), "…") + "  " + status)
}

func (r *renderer) group(p *page, k foldKey, run []item, turnDone bool) {
	failed, waiting := 0, -1
	for i := range run {
		if run[i].failed {
			failed++
		}
		if !run[i].done {
			waiting = i
		}
	}
	detail, status := "", dim.Render("done")
	if failed > 0 {
		status = bad.Render(fmt.Sprintf("%d failed", failed))
	}
	if waiting >= 0 && !turnDone {
		detail, status = toolSummary(&run[waiting]), warn.Render("running")
	}
	r.fold(p, k, bold.Render(fmt.Sprintf("%d tool calls", len(run))), dim.Render(detail), status)
}

func toolSummary(it *item) string {
	if it.desc != "" {
		return it.desc
	}
	return it.text
}

func (r *renderer) tool(p *page, k foldKey, it *item, turnDone bool) {
	var result []string
	if it.result != "" {
		result = strings.Split(it.result, "\n")
	}
	status := dim.Render(plural(len(result), "line"))
	switch {
	case !it.done && turnDone:
		status = dim.Render("no result")
	case !it.done:
		status = warn.Render("running")
	case it.failed:
		status = bad.Render("failed")
	case len(result) == 0:
		status = dim.Render("done")
	}
	r.fold(p, k, toolName.Render(it.tool), toolSummary(it), status)
	if !r.isOpen(k) {
		return
	}
	if it.text != "" {
		for _, l := range strings.Split(ansi.Wrap(it.text, max(r.width-4, 10), ""), "\n") {
			p.add("    " + l)
		}
	}
	shown := result[:min(len(result), maxResultLines)]
	for _, l := range shown {
		p.add(dim.Render("  │ " + ansi.Truncate(l, max(r.width-4, 0), "…")))
	}
	if n := len(result) - len(shown); n > 0 {
		p.add(dim.Render("  │ … " + plural(n, "more line")))
	}
}

func (r *renderer) edit(p *page, k foldKey, it *item) {
	widest := 0
	for _, l := range it.diff {
		widest = max(widest, l.num)
	}
	r.fold(p, k, toolName.Render(it.tool), it.text, changeCount(it.changes()))
	limit := diffPreview
	if r.isOpen(k) {
		limit = maxDiffLines
	}
	digits := len(fmt.Sprint(widest))
	for i, l := range it.diff {
		if i == limit {
			p.add(dim.Render("    … " + plural(len(it.diff)-i, "more line")))
			break
		}
		if l.op == 0 {
			p.add(dim.Render("    " + ansi.Truncate("⋯ "+l.text, max(r.width-4, 0), "…")))
			continue
		}
		style := dim
		switch l.op {
		case '+':
			style = good
		case '-':
			style = bad
		}
		s := fmt.Sprintf("%*d %c %s", digits, l.num, l.op, l.text)
		p.add("    " + style.Render(ansi.Truncate(s, max(r.width-4, 0), "…")))
	}
	p.gap()
}

// box draws a titled frame exactly w by h. Every line inside is cut or padded
// to fit, whatever it contains.
func box(name, hint string, lines []string, w, h int, active bool) string {
	edge, head := border, dim
	if active {
		edge, head = accent, title
	}
	name = ansi.Truncate(name, max(w-6, 0), "…")
	var b strings.Builder
	b.WriteString(edge.Render("╭─ ") + head.Render(name) +
		edge.Render(" "+strings.Repeat("─", max(w-5-ansi.StringWidth(name), 0))+"╮") + "\n")
	side := edge.Render("│")
	for i := range h - 2 {
		l := ""
		if i < len(lines) {
			l = lines[i]
		}
		b.WriteString(side + pad(l, w-2) + side + "\n")
	}
	if hint == "" {
		b.WriteString(edge.Render("╰" + strings.Repeat("─", w-2) + "╯"))
	} else {
		hint = ansi.Truncate(hint, max(w-6, 0), "…")
		b.WriteString(edge.Render("╰─ ") + dim.Render(hint) +
			edge.Render(" "+strings.Repeat("─", max(w-5-ansi.StringWidth(hint), 0))+"╯"))
	}
	return b.String()
}

func pad(s string, w int) string {
	s = ansi.Truncate(s, w, "")
	return s + strings.Repeat(" ", max(w-ansi.StringWidth(s), 0))
}

func ansiCut(s string, w int) string { return ansi.Truncate(s, w, "…") }

func oneLine(s string) string { return strings.Join(strings.Fields(s), " ") }

func plural(n int, noun string) string {
	if n == 1 {
		return "1 " + noun
	}
	return fmt.Sprintf("%d %ss", n, noun)
}

func shortDuration(d time.Duration) string {
	d = d.Round(time.Second)
	switch {
	case d < time.Minute:
		return fmt.Sprintf("%ds", int(d.Seconds()))
	case d < time.Hour:
		return fmt.Sprintf("%dm %02ds", int(d.Minutes()), int(d.Seconds())%60)
	}
	return fmt.Sprintf("%dh %02dm", int(d.Hours()), int(d.Minutes())%60)
}

// ago says how long ago something was, to the nearest useful unit.
func ago(t, now time.Time) string {
	if s := age(now.Sub(t)); s != "now" {
		return s + " ago"
	}
	return "just now"
}

func age(d time.Duration) string {
	switch {
	case d < time.Minute:
		return "now"
	case d < time.Hour:
		return fmt.Sprintf("%dm", int(d.Minutes()))
	case d < 48*time.Hour:
		return fmt.Sprintf("%dh", int(d.Hours()))
	}
	return fmt.Sprintf("%dd", int(d.Hours())/24)
}

func dayName(t time.Time) string { return t.Local().Format("Mon 2 Jan 2006") }

func sameDay(a, b time.Time) bool {
	return a.Local().Format(time.DateOnly) == b.Local().Format(time.DateOnly)
}
