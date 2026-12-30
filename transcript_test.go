package main

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/charmbracelet/x/ansi"
)

func prompts(tr *transcript) string {
	var got []string
	for _, x := range tr.turns {
		got = append(got, x.prompt)
	}
	return strings.Join(got, "|")
}

func appendTo(t *testing.T, path, s string) {
	t.Helper()
	f, err := os.OpenFile(path, os.O_APPEND|os.O_CREATE|os.O_WRONLY, 0o600)
	if err != nil {
		t.Fatal(err)
	}
	defer f.Close()
	if _, err := f.WriteString(s); err != nil {
		t.Fatal(err)
	}
}

func TestPoll(t *testing.T) {
	path := filepath.Join(t.TempDir(), "s.jsonl")
	tr := transcript{path: path}
	poll := func() {
		t.Helper()
		if _, err := tr.poll(); err != nil {
			t.Fatal(err)
		}
	}
	poll() // file does not exist yet

	appendTo(t, path, `{"type":"brand-new-type","x":1}
not json
{"type":"user","message":{"content":"first"}}
{"type":"user","isMeta":true,"message":{"content":"meta"}}
{"type":"assistant","isSidechain":true,"message":{"content":[{"type":"text","text":"side"}]}}
{"type":"assistant","message":{"content":[{"type":"tool_use","id":"a","name":"Bash","input":{"command":"ls","description":"List"}}]}}
{"type":"user","message":{"content":[{"type":"tool_result","tool_use_id":"a","content":"\u001b[31mred\u001b[0m\u0007"}]}}
{"type":"system","subtype":"turn_duration","durationMs":65000}
{"type":"user","message":{"content":"<command-name>/clear</command-name><command-args></command-args>"}}
{"type":"user","message":{"content":"last"}}
{"type":"assistant","message":{"content":[{"type":"text","te`)
	poll()
	if s := prompts(&tr); s != "first|/clear|last" {
		t.Fatalf("prompts = %q", s)
	}
	first := tr.turns[0]
	if it := first.items; len(it) != 1 || it[0].text != "ls" || it[0].desc != "List" || it[0].result != "red" || !it[0].done {
		t.Fatalf("tool item = %+v", it)
	}
	if !first.done || first.took != 65*time.Second {
		t.Fatalf("done=%v took=%v", first.done, first.took)
	}

	long := strings.Repeat("x", 2<<20)
	appendTo(t, path, `xt":"`+long+`"}]}}`+"\n")
	poll()
	if it := tr.turns[2].items; len(it) != 1 || it[0].text != long {
		t.Fatal("partial long line was not completed")
	}
}

func TestMessageWhileWorkingStaysInTurn(t *testing.T) {
	var tr transcript
	queued := `{"type":"attachment","attachment":{"type":"queued_command","commandMode":"prompt","prompt":"also this"}}`
	tr.addAll([]byte(`{"type":"user","message":{"content":"go"}}
` + queued + `
{"type":"assistant","message":{"content":[{"type":"text","text":"ok"}]}}
{"type":"system","subtype":"turn_duration","durationMs":1000}
` + queued))
	if s := prompts(&tr); s != "go|also this" {
		t.Fatalf("prompts = %q", s)
	}
	if it := tr.turns[0].items; len(it) != 2 || it[0].kind != itemUser || it[1].text != "ok" {
		t.Fatalf("items = %+v", it)
	}
}

func TestSummaryIsKept(t *testing.T) {
	var tr transcript
	tr.addAll([]byte(`{"type":"user","message":{"content":"go"}}
{"type":"assistant","message":{"content":[{"type":"thinking","thinking":"","signature":"x"}]}}
{"type":"assistant","message":{"content":[{"type":"thinking","thinking":"The c key copies code blocks."}]}}
{"type":"assistant","message":{"content":[{"type":"tool_use","id":"t1","name":"Bash","input":{"command":"ls"}}]}}
{"type":"assistant","message":{"content":[{"type":"text","text":"done"}]}}
`))
	it := tr.turns[0].items
	if len(it) != 3 || it[0].kind != itemSummary || it[0].text != "The c key copies code blocks." ||
		it[1].kind != itemTool || it[2].kind != itemText {
		t.Fatalf("items = %+v", it)
	}
	r := renderer{style: "dark", open: map[foldKey]bool{}}
	if err := r.resize(60); err != nil {
		t.Fatal(err)
	}
	if v := ansi.Strip(strings.Join(r.turn(0, &tr.turns[0], "").lines, "\n")); !strings.Contains(v, "The c key copies code blocks.") {
		t.Fatalf("summary not shown:\n%s", v)
	}
}

func TestInterruptAndWake(t *testing.T) {
	var tr transcript
	tr.addAll([]byte(`{"type":"user","timestamp":"2026-01-01T10:00:00Z","message":{"content":"go"}}
{"type":"user","timestamp":"2026-01-01T10:00:09Z","message":{"content":"[Request interrupted by user]"}}`))
	if x := tr.turns[0]; !x.done || !x.interrupted || x.took != 9*time.Second {
		t.Fatalf("turn = %+v", x)
	}
	tr.addAll([]byte(`{"type":"assistant","timestamp":"2026-01-01T11:00:00Z","message":{"content":[{"type":"text","text":"back"}]}}`))
	if x := tr.turns[0]; x.done || x.interrupted || x.busyFrom.Hour() != 11 {
		t.Fatalf("turn should be running again: %+v", x)
	}
}

func TestDiff(t *testing.T) {
	got := parseDiff([]byte(`{"structuredPatch":[{"oldStart":5,"newStart":5,"lines":[" a","-\tb","+c","\\ No newline at end of file"]},{"oldStart":20,"newStart":20,"lines":["+z"]}]}`))
	want := []diffLine{{5, ' ', "a"}, {6, '-', "    b"}, {6, '+', "c"}, {}, {20, '+', "z"}}
	if len(got) != len(want) {
		t.Fatalf("got %+v", got)
	}
	for i := range want {
		if got[i] != want[i] {
			t.Errorf("line %d = %+v, want %+v", i, got[i], want[i])
		}
	}
	if d := parseDiff([]byte(`{"type":"create","content":"a\nb\n","structuredPatch":[]}`)); len(d) != 2 || d[1].num != 2 {
		t.Errorf("create = %+v", d)
	}
	if parseDiff([]byte(`"plain"`)) != nil {
		t.Error("string result should have no diff")
	}
}

func TestRecap(t *testing.T) {
	now := time.Date(2026, 1, 2, 12, 0, 0, 0, time.UTC)
	var tr transcript
	if tr.recapHeading(now) != "" {
		t.Fatal("there is none yet")
	}
	tr.addAll([]byte(`{"type":"user","cwd":"/w","gitBranch":"main","timestamp":"2026-01-02T10:00:00Z","message":{"content":"go"}}
{"type":"system","subtype":"away_summary","cwd":"/w/tree","gitBranch":"fix","timestamp":"2026-01-02T11:00:00Z","content":"The goal was \u001b[31mspeed.\nNext, ship it. (turn off recaps in /config)"}
`))
	if tr.recap.text != "The goal was speed. Next, ship it." || tr.recapHeading(now) != "Recap · 1h ago" {
		t.Fatalf("%q, %q", tr.recap.text, tr.recapHeading(now))
	}
	if tr.cwd != "/w" || tr.dir != "/w/tree" || tr.branch != "fix" || len(tr.current().items) != 0 {
		t.Fatalf("%+v", tr)
	}
	tr.addAll([]byte(`{"type":"user","cwd":"/w","gitBranch":"HEAD","timestamp":"2026-01-02T11:30:00Z","message":{"content":"more"}}
{"type":"system","subtype":"away_summary","timestamp":"2026-01-02T11:40:00Z","content":""}
`))
	if got := tr.recapHeading(now); got != "Recap · 1h ago, before the last prompt" || tr.branch != "" {
		t.Fatalf("%q, on %q", got, tr.branch)
	}
}

func TestPollAfterRewriteToLonger(t *testing.T) {
	line := func(s string) string {
		return `{"type":"user","timestamp":"2026-01-02T10:00:00Z","message":{"content":"` + s + `"}}` + "\n"
	}
	path := filepath.Join(t.TempDir(), "s.jsonl")
	appendTo(t, path, line("old"))
	tr := transcript{path: path}
	poll := func(want string) {
		t.Helper()
		if _, err := tr.poll(); err != nil {
			t.Fatal(err)
		}
		if got := prompts(&tr); got != want {
			t.Errorf("prompts = %q, want %q", got, want)
		}
	}
	poll("old")
	appendTo(t, path, line("next"))
	poll("old|next")
	if err := os.WriteFile(path, []byte(line("a new and longer one")+line("second")+line("third")), 0o600); err != nil {
		t.Fatal(err)
	}
	poll("a new and longer one|second|third")
}

func TestCleanKeepsTheOrderOfText(t *testing.T) {
	if got := clean("rm \u202etxt.exe\u202c \u2066a\u2069 \x1b[31mשלום\x07"); got != "rm txt.exe a שלום" {
		t.Errorf("%q", got)
	}
}
