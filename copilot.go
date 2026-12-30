package main

import (
	"cmp"
	"encoding/json"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"time"
)

// Copilot CLI event types contain a dot, such as "user.message"; Claude Code's
// record types never do, which is how add tells the two apart.
func (t *transcript) addCopilot(r record) bool {
	t.permission(r) // a subagent's questions need an answer too
	if r.AgentID != "" {
		return false // subagent
	}
	switch r.Type {
	case "session.start", "session.resume", "user.message", "assistant.message", "tool.execution_start",
		"tool.execution_complete", "tool.user_requested", "abort", "session.error", "session.compaction_complete":
	default:
		return false
	}
	var d struct {
		Content      string            `json:"content"`
		Source       string            `json:"source"`
		Delivery     string            `json:"delivery"`
		ParentCall   string            `json:"parentToolCallId"`
		ToolRequests []json.RawMessage `json:"toolRequests"`
		CallID       string            `json:"toolCallId"`
		ToolName     string            `json:"toolName"`
		Arguments    json.RawMessage   `json:"arguments"`
		Success      bool              `json:"success"`
		Message      string            `json:"message"`
		Result       struct {
			Content  string `json:"content"`
			Detailed string `json:"detailedContent"`
		} `json:"result"`
		Error struct {
			Message string `json:"message"`
		} `json:"error"`
		Context struct {
			CWD    string `json:"cwd"`
			Branch string `json:"branch"`
		} `json:"context"`
	}
	if json.Unmarshal(r.Data, &d) != nil || d.ParentCall != "" {
		return false
	}
	switch r.Type {
	case "session.start", "session.resume":
		if t.cwd == "" {
			t.cwd = clean(d.Context.CWD)
		}
		if d.Context.CWD != "" {
			t.dir, t.branch = d.Context.CWD, clean(d.Context.Branch)
		}
	case "user.message":
		if d.Source != "" && d.Source != "user" {
			return false // injected by Copilot, for example from memory
		}
		return t.prompt(clean(d.Content), r.Timestamp, false, d.Delivery == "steering" || d.Delivery == "queued")
	case "assistant.message":
		if s := clean(d.Content); s != "" {
			t.work(item{kind: itemText, text: s}, r.Timestamp)
		} else if len(t.turns) == 0 {
			return false
		}
		if len(d.ToolRequests) == 0 { // nothing left to do
			t.finish(r.Timestamp)
		}
		return true
	case "tool.execution_start":
		it := item{kind: itemTool, tool: clean(d.ToolName)}
		it.text, it.desc = t.toolArgs(d.Arguments)
		t.work(it, r.Timestamp)
		t.expect(d.CallID)
		return true
	case "tool.user_requested": // a command the user ran with "!"
		it := item{kind: itemTool, tool: "Shell"}
		it.text, _ = t.toolArgs(d.Arguments)
		t.prompt("! "+it.text, r.Timestamp, true, false)
		t.push(it, r.Timestamp)
		t.expect(d.CallID)
		return true
	case "tool.execution_complete":
		result := d.Result.Content
		if result == "" {
			result = d.Error.Message
		}
		it := t.settle(d.CallID, clean(result), !d.Success, r.Timestamp)
		if it == nil {
			return false
		}
		switch it.tool {
		case "edit", "create", "apply_patch": // "view" also returns diff-shaped text
			if d.Success {
				it.diff = t.parseUnified(d.Result.Detailed)
			}
		}
		return true
	case "abort":
		if len(t.turns) == 0 || t.current().interrupted {
			return false
		}
		t.finish(r.Timestamp)
		t.push(item{kind: itemNote, text: "interrupted"}, r.Timestamp)
		t.current().interrupted = true
		return true
	case "session.error":
		t.push(item{kind: itemNote, text: "error: " + clean(d.Message)}, r.Timestamp)
		t.finish(r.Timestamp)
		t.current().failed = true
		return true
	case "session.compaction_complete":
		t.push(item{kind: itemNote, text: "conversation compacted"}, r.Timestamp)
		return true
	}
	return false
}

// permission keeps track of the questions that are waiting for an answer.
func (t *transcript) permission(r record) {
	switch r.Type {
	case "session.start", "session.resume", "session.shutdown", "abort":
		t.asks = nil
	case "permission.requested", "permission.completed":
		var d struct {
			ID      string `json:"requestId"`
			Request struct {
				Kind      string `json:"kind"`
				Command   string `json:"fullCommandText"`
				File      string `json:"fileName"`
				Path      string `json:"path"`
				URL       string `json:"url"`
				Intention string `json:"intention"`
			} `json:"permissionRequest"`
		}
		if json.Unmarshal(r.Data, &d) != nil || d.ID == "" {
			return
		}
		t.asks = slices.DeleteFunc(t.asks, func(a ask) bool { return a.id == d.ID })
		if r.Type == "permission.requested" {
			q := d.Request
			t.asks = append(t.asks, ask{d.ID, clean(cmp.Or(q.Command, q.File, q.Path, q.URL, q.Intention, q.Kind))})
		}
	}
}

// finish marks the current turn as complete and adds up its working time.
func (t *transcript) finish(at time.Time) {
	cur := t.current()
	if !cur.done && !cur.busyFrom.IsZero() {
		cur.took += max(at.Sub(cur.busyFrom), 0)
	}
	cur.done, cur.last = true, at
}

var hunkHeader = regexp.MustCompile(`^@@ -(\d+)(?:,(\d+))? \+(\d+)(?:,(\d+))? @@`)

// parseUnified reads a git-style diff. Hunk lengths decide where a hunk ends,
// so removed lines starting "--" are not mistaken for file headers.
func (t *transcript) parseUnified(s string) []diffLine {
	var out []diffLine
	file, files := "", strings.Count("\n"+s, "\ndiff --git ")
	before, after, oldLeft, newLeft := 0, 0, 0, 0
	count := func(s string) int {
		if s == "" {
			return 1 // an omitted length means one line
		}
		n, _ := strconv.Atoi(s)
		return n
	}
	for l := range strings.SplitSeq(s, "\n") {
		l = strings.TrimSuffix(l, "\r")
		if oldLeft <= 0 && newLeft <= 0 {
			if p, ok := strings.CutPrefix(l, "+++ "); ok {
				if rest, ok := strings.CutPrefix(p, "b/"); ok { // which stands for the root
					p = "/" + strings.TrimPrefix(rest, "/")
				}
				file = t.shortPath(cleanLine(p))
			}
			if h := hunkHeader.FindStringSubmatch(l); h != nil {
				before, _ = strconv.Atoi(h[1])
				after, _ = strconv.Atoi(h[3])
				oldLeft, newLeft = count(h[2]), count(h[4])
				if files > 1 {
					out = append(out, diffLine{text: file})
				} else if len(out) > 0 {
					out = append(out, diffLine{})
				}
			}
			continue
		}
		if l == "" {
			l = " "
		}
		d := diffLine{op: l[0], text: cleanLine(l[1:])}
		switch d.op {
		case '-':
			d.num = before
			before++
			oldLeft--
		case '+':
			d.num = after
			after++
			newLeft--
		case ' ':
			d.num = after
			before++
			after++
			oldLeft--
			newLeft--
		default: // "\ No newline at end of file"
			continue
		}
		out = append(out, d)
	}
	return out
}
