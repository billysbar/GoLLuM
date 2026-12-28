package main

import (
	"slices"
	"testing"
)

func TestPickAgent(t *testing.T) {
	for _, tc := range []struct {
		args    []string
		env     string
		want    *agent
		rest    []string
		typed   bool
		wantErr bool
	}{
		{nil, "", claude, nil, false, false},
		{[]string{"sync"}, "copilot", copilot, []string{"sync"}, false, false},
		{nil, "COPILOT", copilot, nil, false, false},
		{nil, " copilot ", copilot, nil, false, false},
		{nil, "claude", claude, nil, false, false},
		{[]string{"claude", "browse"}, "copilot", claude, []string{"browse"}, true, false},
		{[]string{"copilot", "-p", "hi"}, "claude", copilot, []string{"-p", "hi"}, true, false},
		{[]string{"_run", "claude"}, "copilot", copilot, []string{"_run", "claude"}, false, false},
		{nil, "nope", nil, nil, false, true},
		{[]string{"claude"}, "nope", nil, nil, false, true},
	} {
		a, rest, typed, err := pickAgent(tc.args, tc.env)
		if (err != nil) != tc.wantErr {
			t.Errorf("pickAgent(%q, %q) err = %v", tc.args, tc.env, err)
			continue
		}
		if tc.wantErr {
			continue
		}
		if a != tc.want || typed != tc.typed || !slices.Equal(rest, tc.rest) {
			t.Errorf("pickAgent(%q, %q) = %s, %q, %v; want %s, %q, %v",
				tc.args, tc.env, a.bin, rest, typed, tc.want.bin, tc.rest, tc.typed)
		}
	}
}

func TestTrailingAgent(t *testing.T) {
	for _, tc := range []struct {
		a     *agent
		typed bool
		args  []string
		want  *agent // nil for an error
	}{
		{copilot, false, []string{"browse"}, copilot},
		{claude, false, []string{"browse", "copilot"}, copilot},
		{copilot, false, []string{"sync", "claude"}, claude},
		{copilot, true, []string{"browse", "copilot"}, copilot},
		{claude, true, []string{"browse", "copilot"}, nil},
		{claude, false, []string{"browse", "copilt"}, nil},
		{claude, false, []string{"browse", "copilot", "x"}, nil},
	} {
		got, err := trailingAgent(tc.a, tc.typed, tc.args)
		if got != tc.want || (err != nil) != (tc.want == nil) {
			t.Errorf("trailingAgent(%s, %v, %q) = %v, %v", tc.a.bin, tc.typed, tc.args, got, err)
		}
	}
}

func TestVersionLine(t *testing.T) {
	defer func(v string) { version = v }(version)
	version = "1.2.3"
	if got := versionLine(); got != "gollum 1.2.3" {
		t.Errorf("release build: %q", got)
	}
	version = ""
	if got := versionLine(); got == "gollum " {
		t.Error("another build says nothing")
	}
}
