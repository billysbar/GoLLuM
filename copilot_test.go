package main

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func TestCopilotTurns(t *testing.T) {
	var tr transcript
	tr.addAll([]byte(`{"type":"session.start","data":{"context":{"cwd":"/w"}}}
{"type":"user.message","timestamp":"2026-01-01T10:00:00Z","data":{"content":"fix it","delivery":"idle","parentAgentTaskId":"x"}}
{"type":"user.message","data":{"content":"injected","source":"memory"}}
{"type":"assistant.message","timestamp":"2026-01-01T10:00:01Z","data":{"content":"","toolRequests":[{}]}}
{"type":"tool.execution_start","data":{"toolCallId":"a","toolName":"edit","arguments":{"path":"/w/f.go"}}}
{"type":"tool.execution_start","agentId":"sub","data":{"toolCallId":"s","toolName":"bash","arguments":{}}}
{"type":"user.message","data":{"content":"and this","delivery":"steering"}}
{"type":"tool.execution_complete","data":{"toolCallId":"a","success":true,"result":{"content":"ok","detailedContent":"\ndiff --git a/w/f.go b/w/f.go\n--- a/w/f.go\n+++ b/w/f.go\n@@ -3,2 +3,2 @@\n--- old\n+new\n same\n"}}}
{"type":"assistant.message","timestamp":"2026-01-01T10:00:20Z","data":{"content":"done","toolRequests":[]}}
{"type":"tool.user_requested","data":{"toolCallId":"u","toolName":"local_shell","arguments":{"command":"ls"}}}
{"type":"tool.execution_complete","data":{"toolCallId":"u","success":false,"error":{"message":"nope"}}}
{"type":"user.message","timestamp":"2026-01-01T11:00:00Z","data":{"content":"stop"}}
{"type":"abort","timestamp":"2026-01-01T11:00:05Z","data":{"reason":"user"}}
{"type":"abort","timestamp":"2026-01-01T11:00:06Z","data":{"reason":"user"}}`))
	if s := prompts(&tr); s != "fix it|! ls|stop" {
		t.Fatalf("prompts = %q", s)
	}
	first := tr.turns[0]
	if !first.done || first.took != 20*time.Second || len(first.items) != 3 {
		t.Fatalf("first = %+v", first)
	}
	want := []diffLine{{3, '-', "-- old"}, {3, '+', "new"}, {4, ' ', "same"}}
	if d := first.items[0].diff; first.items[0].text != "f.go" || len(d) != 3 || d[0] != want[0] || d[1] != want[1] || d[2] != want[2] {
		t.Fatalf("edit = %+v", first.items[0])
	}
	if first.items[1].kind != itemUser {
		t.Fatalf("steering message = %+v", first.items[1])
	}
	if sh := tr.turns[1]; !sh.done || !sh.items[0].failed || sh.items[0].result != "nope" {
		t.Fatalf("shell = %+v", sh)
	}
	if x := tr.turns[2]; !x.interrupted || x.took != 5*time.Second || len(x.items) != 1 {
		t.Fatalf("aborted = %+v", x)
	}
}

func TestRecordSession(t *testing.T) {
	t.Setenv("COPILOT_HOME", "/c")
	state := filepath.Join(t.TempDir(), "state")
	for in, want := range map[string]string{
		`{"sessionId":"abc"}`:            "/c/session-state/abc/events.jsonl",
		`{"transcript_path":"/t.jsonl"}`: "/t.jsonl",
		`{"sessionId":"../x"}`:           "",
		`{}`:                             "",
	} {
		os.Remove(state)
		err := copilot.recordSession(strings.NewReader(in), state)
		got, _ := os.ReadFile(state)
		if string(got) != want || (err == nil) != (want != "") {
			t.Errorf("%s: %q, %v", in, got, err)
		}
	}
}

func TestUnifiedDiffPaths(t *testing.T) {
	diff := func(path string) string {
		return "diff --git x x\n--- x\n+++ " + path + "\n@@ -1 +1 @@\n-a\n+b\n"
	}
	tr := transcript{cwd: "/w"}
	for path, want := range map[string]string{"b/w/f.go": "f.go", "b/other/f.go": "/other/f.go", "build/f.go": "build/f.go", "/w/f.go": "f.go"} {
		if out := tr.parseUnified(diff(path) + diff(path)); len(out) != 6 || out[0].text != want {
			t.Errorf("%s: %+v, want %s", path, out, want)
		}
	}
}
