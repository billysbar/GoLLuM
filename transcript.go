package main

import (
	"bytes"
	"encoding/json"
	"fmt"
	"io"
	"os"
	"regexp"
	"strings"
	"time"

	"github.com/charmbracelet/x/ansi"
)

type itemKind int

const (
	itemText itemKind = iota
	itemTool
	itemNote
	itemUser    // a message sent while the turn was still running
	itemSummary // Claude Code's short stand-in for prose it did not save as text
)

type item struct {
	kind   itemKind
	text   string // prose, or the tool's main argument
	desc   string // the tool call's own short description
	tool   string
	result string
	diff   []diffLine
	done   bool
	failed bool
}

// changes counts the lines an edit added and removed.
func (it *item) changes() (added, removed int) {
	for _, l := range it.diff {
		switch l.op {
		case '+':
			added++
		case '-':
			removed++
		}
	}
	return added, removed
}

// mentions reports whether a tool call contains at least need of the words, which
// must be lower case.
func (it *item) mentions(words []string, need int) bool {
	parts := []string{it.desc, it.text, it.result}
	for _, l := range it.diff {
		parts = append(parts, l.text)
	}
	return hasWords(strings.Join(parts, "\n"), words, need)
}

func hasWords(s string, words []string, need int) bool {
	s = strings.ToLower(s)
	for _, w := range words {
		if strings.Contains(s, w) {
			need--
		}
	}
	return need <= 0
}

type diffLine struct {
	num  int
	op   byte // '+', '-', ' ', or 0 for a gap between hunks or files
	text string
}

// turn is one typed prompt and everything produced until the next one.
type turn struct {
	prompt      string
	at          time.Time
	last        time.Time // newest activity
	busyFrom    time.Time
	took        time.Duration
	items       []item
	command     bool // slash or shell command; may never involve the model
	replied     bool
	done        bool
	interrupted bool
	failed      bool
}

func (t *turn) tools() (n, failed int) {
	for i := range t.items {
		if t.items[i].kind == itemTool {
			n++
			if t.items[i].failed {
				failed++
			}
		}
	}
	return n, failed
}

// text is everything searchable in the turn, with each part capped at limit bytes.
func (t *turn) text(limit int) string {
	var b strings.Builder
	add := func(s string) {
		if len(s) > limit {
			s = strings.ToValidUTF8(s[:limit], "")
		}
		if s != "" {
			b.WriteString(s)
			b.WriteByte('\n')
		}
	}
	for i := range t.items {
		it := &t.items[i]
		add(it.desc)
		add(it.text)
		add(it.result)
		if len(it.diff) > 0 {
			var d strings.Builder
			for _, l := range it.diff {
				if d.Len() > limit {
					break
				}
				d.WriteString(l.text)
				d.WriteByte('\n')
			}
			add(d.String())
		}
	}
	return b.String()
}

// noPrompt stands in when a session has output before any prompt.
const noPrompt = "(session start)"

type itemRef struct{ turn, item int }

// transcript incrementally reads a session file. The format is internal to
// each agent, so anything unrecognised is skipped rather than treated as an error.
type transcript struct {
	path     string
	offset   int64
	tail     []byte // the last bytes before offset, to notice that the file was rewritten
	title    string
	cwd      string // where it started
	dir      string // where it was last
	branch   string // the last one recorded
	scripted bool   // Claude Code was run by a program, not in a terminal
	recap    recap
	turns    []turn
	calls    map[string]itemRef
	asks     []ask // Copilot only: permission questions nobody has answered
}

type ask struct{ id, what string }

// recap is Claude Code's own note of the goal, the state and the next step. It
// writes one when its window has been left alone for a while.
type recap struct {
	text  string
	at    time.Time
	turns int // how many there were by then
}

const recapAdvice = "(turn off recaps in /config)"

// recapHeading says how old the recap is, or is empty if there is none.
func (t *transcript) recapHeading(now time.Time) string {
	if t.recap.text == "" {
		return ""
	}
	s := "Recap · " + ago(t.recap.at, now)
	switch n := len(t.turns) - t.recap.turns; {
	case n == 1:
		s += ", before the last prompt"
	case n > 1:
		s += fmt.Sprintf(", before the last %d prompts", n)
	}
	return s
}

// tailLen is enough to tell two lines apart, as each holds an id or a time.
const tailLen = 512

// poll reads newly completed lines and reports whether any turn changed. A file that
// was rewritten is read again from the start.
func (t *transcript) poll() (bool, error) {
	f, err := os.Open(t.path)
	if os.IsNotExist(err) {
		return false, nil // created on the first prompt
	}
	if err != nil {
		return false, err
	}
	defer f.Close()
	st, err := f.Stat()
	if err != nil {
		return false, err
	}
	rewritten := st.Size() < t.offset
	if !rewritten && st.Size() > t.offset && len(t.tail) > 0 {
		was := make([]byte, len(t.tail))
		if _, err := f.ReadAt(was, t.offset-int64(len(was))); err != nil {
			return false, err
		}
		rewritten = !bytes.Equal(was, t.tail)
	}
	if rewritten {
		*t = transcript{path: t.path}
	}
	if st.Size() == t.offset {
		return rewritten, nil
	}
	data, err := io.ReadAll(io.NewSectionReader(f, t.offset, st.Size()-t.offset))
	if err != nil {
		return rewritten, err
	}
	end := bytes.LastIndexByte(data, '\n') + 1 // leave a partial line for next time
	t.offset += int64(end)
	if end > 0 {
		t.tail = bytes.Clone(data[max(end-tailLen, 0):end])
	}
	return t.addAll(data[:end]) || rewritten, nil
}

func (t *transcript) addAll(data []byte) bool {
	changed := false
	for line := range bytes.SplitSeq(data, []byte{'\n'}) {
		if t.add(line) {
			changed = true
		}
	}
	return changed
}

type record struct {
	Type       string          `json:"type"`
	Subtype    string          `json:"subtype"`
	Meta       bool            `json:"isMeta"`
	Sidechain  bool            `json:"isSidechain"`
	Compact    bool            `json:"isCompactSummary"`
	APIError   bool            `json:"isApiErrorMessage"`
	Timestamp  time.Time       `json:"timestamp"`
	CWD        string          `json:"cwd"`
	Branch     string          `json:"gitBranch"`
	Entry      string          `json:"entrypoint"`
	Content    json.RawMessage `json:"content"`
	Title      string          `json:"aiTitle"`
	AgentID    string          `json:"agentId"` // Copilot
	Data       json.RawMessage `json:"data"`    // Copilot
	DurationMs int64           `json:"durationMs"`
	ToolResult json.RawMessage `json:"toolUseResult"`
	Message    struct {
		Content json.RawMessage `json:"content"`
	} `json:"message"`
	Attachment struct {
		Type   string          `json:"type"`
		Mode   string          `json:"commandMode"`
		Meta   bool            `json:"isMeta"`
		Prompt json.RawMessage `json:"prompt"`
	} `json:"attachment"`
}

type block struct {
	Type      string          `json:"type"`
	Text      string          `json:"text"`
	Thinking  string          `json:"thinking"`
	ID        string          `json:"id"`
	Name      string          `json:"name"`
	Input     json.RawMessage `json:"input"`
	ToolUseID string          `json:"tool_use_id"`
	Content   json.RawMessage `json:"content"`
	IsError   bool            `json:"is_error"`
}

func (t *transcript) add(line []byte) bool {
	var r record
	if json.Unmarshal(line, &r) != nil || r.Sidechain {
		return false
	}
	if strings.Contains(r.Type, ".") || r.Type == "abort" {
		return t.addCopilot(r)
	}
	if t.cwd == "" {
		t.cwd = clean(r.CWD)
	}
	if r.CWD != "" {
		t.dir, t.branch = r.CWD, clean(r.Branch)
		if t.branch == "HEAD" { // not on one
			t.branch = ""
		}
	}
	if r.Entry != "" {
		t.scripted = strings.HasPrefix(r.Entry, "sdk")
	}
	switch r.Type {
	case "ai-title":
		if s := clean(r.Title); s != "" {
			t.title = s
		}
	case "system":
		if r.Subtype == "turn_duration" && len(t.turns) > 0 {
			cur := t.current()
			cur.done = true
			cur.took += time.Duration(r.DurationMs) * time.Millisecond
			return true
		}
		if r.Subtype == "away_summary" {
			s := strings.TrimSpace(strings.TrimSuffix(plainText(blocks(r.Content)), recapAdvice))
			if s != "" {
				t.recap = recap{oneLine(s), r.Timestamp, len(t.turns)}
			}
		}
	case "assistant":
		return t.assistant(r)
	case "user":
		if r.Meta {
			return false
		}
		if r.Compact {
			t.push(item{kind: itemNote, text: "conversation compacted"}, r.Timestamp)
			return true
		}
		bs := blocks(r.Message.Content)
		changed := false
		for _, b := range bs {
			if b.Type != "tool_result" {
				continue
			}
			if it := t.settle(b.ToolUseID, plainText(blocks(b.Content)), b.IsError, r.Timestamp); it != nil {
				changed = true
				if !b.IsError {
					it.diff = parseDiff(r.ToolResult)
				}
			}
		}
		return t.userText(plainText(bs), r.Timestamp, false) || changed
	case "attachment":
		if a := r.Attachment; a.Type == "queued_command" && a.Mode == "prompt" && !a.Meta {
			return t.userText(plainText(blocks(a.Prompt)), r.Timestamp, true)
		}
	}
	return false
}

func (t *transcript) assistant(r record) bool {
	changed := false
	for _, b := range blocks(r.Message.Content) {
		var it item
		switch b.Type {
		case "text":
			it = item{kind: itemText, text: clean(b.Text)}
			if it.text == "" {
				continue
			}
		case "thinking":
			// Usually empty. When not, it is the summary the agent's own window
			// shows, and sometimes the only record of what was said.
			it = item{kind: itemSummary, text: clean(b.Thinking)}
			if it.text == "" {
				continue
			}
		case "tool_use":
			it = item{kind: itemTool, tool: toolLabel(clean(b.Name))}
			it.text, it.desc = t.toolArgs(b.Input)
		default:
			continue
		}
		t.work(it, r.Timestamp)
		if b.Type == "tool_use" {
			t.expect(b.ID)
		}
		if r.APIError {
			t.current().done, t.current().failed = true, true
		}
		changed = true
	}
	return changed
}

func (t *transcript) userText(s string, at time.Time, queued bool) bool {
	command := false
	switch {
	case s == "", strings.HasPrefix(s, "<task-notification"), strings.HasPrefix(s, "<local-command-caveat"):
		return false
	case strings.HasPrefix(s, "[Request interrupted"):
		t.push(item{kind: itemNote, text: "interrupted"}, at)
		t.finish(at)
		t.current().interrupted = true
		return true
	case strings.HasPrefix(s, "<bash-stdout"), strings.HasPrefix(s, "<local-command-stdout"):
		s = strings.TrimSpace(anyTag.ReplaceAllString(s, ""))
		if s != "" {
			t.push(item{kind: itemNote, text: s}, at)
		}
		if len(t.turns) > 0 && t.current().command {
			t.current().done = true
		}
		return true
	case strings.HasPrefix(s, "<bash-input"):
		s, command = "! "+tag(s, "bash-input"), true
	case strings.HasPrefix(s, "<command-"):
		s, command = strings.TrimSpace(tag(s, "command-name")+" "+tag(s, "command-args")), true
	}
	return t.prompt(s, at, command, queued)
}

// prompt starts a turn, or adds to the current one if it is still being worked on.
func (t *transcript) prompt(s string, at time.Time, command, queued bool) bool {
	s = strings.TrimSpace(pasteTag.ReplaceAllString(s, ""))
	if s == "" {
		return false
	}
	if queued && len(t.turns) > 0 && !t.current().done {
		t.push(item{kind: itemUser, text: s}, at)
		return true
	}
	t.turns = append(t.turns, turn{prompt: s, at: at, last: at, busyFrom: at, command: command})
	return true
}

func (t *transcript) current() *turn { return &t.turns[len(t.turns)-1] }

func (t *transcript) push(it item, at time.Time) {
	if len(t.turns) == 0 {
		t.turns = append(t.turns, turn{prompt: noPrompt, at: at, busyFrom: at})
	}
	cur := t.current()
	cur.items = append(cur.items, it)
	cur.last = at
}

// work adds something the model produced.
func (t *transcript) work(it item, at time.Time) {
	t.push(it, at)
	cur := t.current()
	if cur.done { // woken again, for example by a background task
		cur.done, cur.interrupted, cur.busyFrom = false, false, at
	}
	cur.replied, cur.failed = true, false
}

// expect remembers the tool call just added, so its result can be matched up.
func (t *transcript) expect(id string) {
	if t.calls == nil {
		t.calls = map[string]itemRef{}
	}
	t.calls[id] = itemRef{len(t.turns) - 1, len(t.current().items) - 1}
}

// settle records a tool call's result, returning nil if the call is unknown.
func (t *transcript) settle(id, result string, failed bool, at time.Time) *item {
	ref, ok := t.calls[id]
	if !ok {
		return nil
	}
	delete(t.calls, id)
	tn := &t.turns[ref.turn]
	it := &tn.items[ref.item]
	it.result, it.done, it.failed = result, true, failed
	tn.last = at
	if tn.command && !tn.replied {
		tn.done = true
	}
	return it
}

func parseDiff(raw json.RawMessage) []diffLine {
	var res struct {
		Type    string `json:"type"`
		Content string `json:"content"`
		Patch   []struct {
			OldStart int      `json:"oldStart"`
			NewStart int      `json:"newStart"`
			Lines    []string `json:"lines"`
		} `json:"structuredPatch"`
	}
	if len(raw) == 0 || raw[0] != '{' || json.Unmarshal(raw, &res) != nil {
		return nil
	}
	var out []diffLine
	if res.Type == "create" && len(res.Patch) == 0 && res.Content != "" {
		for i, l := range strings.Split(strings.TrimSuffix(res.Content, "\n"), "\n") {
			out = append(out, diffLine{i + 1, '+', cleanLine(l)})
		}
		return out
	}
	for i, h := range res.Patch {
		if i > 0 {
			out = append(out, diffLine{})
		}
		before, after := h.OldStart, h.NewStart
		for _, l := range h.Lines {
			if l == "" {
				l = " "
			}
			d := diffLine{op: l[0], text: cleanLine(l[1:])}
			switch d.op {
			case '-':
				d.num = before
				before++
			case '+':
				d.num = after
				after++
			case ' ':
				d.num = after
				before++
				after++
			default: // "\ No newline at end of file"
				continue
			}
			out = append(out, d)
		}
	}
	return out
}

// blocks normalises content, which is either a string or a list of blocks.
func blocks(raw json.RawMessage) []block {
	if len(raw) == 0 {
		return nil
	}
	if raw[0] == '"' {
		var s string
		if json.Unmarshal(raw, &s) != nil {
			return nil
		}
		return []block{{Type: "text", Text: s}}
	}
	var bs []block
	if json.Unmarshal(raw, &bs) != nil {
		return nil
	}
	return bs
}

func plainText(bs []block) string {
	var parts []string
	for _, b := range bs {
		switch b.Type {
		case "text":
			parts = append(parts, b.Text)
		case "image":
			parts = append(parts, "[image]")
		}
	}
	return clean(strings.Join(parts, "\n"))
}

// toolLabel turns mcp__some_server__do_thing into "some_server: do_thing".
func toolLabel(name string) string {
	if rest, ok := strings.CutPrefix(name, "mcp__"); ok {
		return strings.Replace(rest, "__", ": ", 1)
	}
	return name
}

func (t *transcript) toolArgs(raw json.RawMessage) (arg, desc string) {
	var in map[string]any
	if json.Unmarshal(raw, &in) != nil {
		return "", ""
	}
	str := func(keys ...string) string {
		for _, k := range keys {
			if s, ok := in[k].(string); ok && s != "" {
				return clean(s)
			}
		}
		return ""
	}
	desc = str("description", "action_summary")
	if arg = str("file_path", "path"); arg != "" {
		return t.shortPath(arg), desc
	}
	return str("command", "pattern", "query", "url", "skill", "action", "question", "intent", "message"), desc
}

func (t *transcript) shortPath(p string) string {
	if t.cwd != "" {
		if rel, ok := strings.CutPrefix(p, t.cwd+"/"); ok {
			return rel
		}
	}
	return tilde(p)
}

func tilde(p string) string {
	if home, err := os.UserHomeDir(); err == nil {
		if rel, ok := strings.CutPrefix(p, home+"/"); ok {
			return "~/" + rel
		}
	}
	return p
}

var (
	anyTag   = regexp.MustCompile(`</?[a-z-]+>`)
	pasteTag = regexp.MustCompile(`</?pasted_content[^>]*>`)
)

func tag(s, name string) string {
	_, rest, ok := strings.Cut(s, "<"+name+">")
	if !ok {
		return ""
	}
	body, _, _ := strings.Cut(rest, "</"+name+">")
	return strings.TrimSpace(body)
}

// clean removes escape sequences and control characters, so transcript content
// cannot drive the terminal.
func clean(s string) string { return strings.TrimSpace(sanitize(s)) }

// cleanLine is clean for a single line whose indentation matters.
func cleanLine(s string) string { return strings.ReplaceAll(sanitize(s), "\n", " ") }

func sanitize(s string) string {
	s = strings.ReplaceAll(ansi.Strip(s), "\t", "    ")
	return strings.Map(func(r rune) rune {
		switch {
		case r != '\n' && (r < 0x20 || (r >= 0x7f && r < 0xa0)):
			return -1
		case r >= 0x202a && r <= 0x202e, r >= 0x2066 && r <= 0x2069:
			return -1 // these can show a command in another order than it has
		}
		return r
	}, s)
}
