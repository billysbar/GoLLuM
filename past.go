package main

import (
	"cmp"
	"context"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"time"
)

const (
	pastFor = 7 * 24 * time.Hour
	maxPast = 10
)

// pastFinder finds sessions that were closed lately. It must not be used by two
// goroutines at once.
type pastFinder struct {
	places places
	seen   map[string]pastSession // by path
}

type pastSession struct {
	size    int64
	worth   bool // someone typed something in it
	session liveSession
}

// find returns the newest sessions of both agents, leaving out the open ones. It
// reads the agents' own files, as a session they no longer have cannot be resumed.
func (f *pastFinder) find(ctx context.Context, open map[string]bool, now time.Time) []liveSession {
	type file struct {
		path  string
		size  int64
		at    time.Time
		agent *agent
	}
	var files []file
	for _, a := range []*agent{claude, copilot} {
		root, err := a.root()
		if err != nil {
			continue
		}
		for _, p := range a.patterns {
			found, _ := filepath.Glob(filepath.Join(globEscape(root), p))
			for _, path := range found {
				st, err := os.Stat(path)
				if err != nil || open[sessionID(path)] || now.Sub(st.ModTime()) > pastFor {
					continue
				}
				files = append(files, file{path, st.Size(), st.ModTime(), a})
			}
		}
	}
	slices.SortFunc(files, func(a, b file) int { return cmp.Or(b.at.Compare(a.at), strings.Compare(a.path, b.path)) })

	seen := map[string]pastSession{}
	var out []liveSession
	for _, file := range files {
		if len(out) == maxPast || ctx.Err() != nil {
			break
		}
		s, ok := f.seen[file.path]
		if !ok || s.size != file.size {
			s = readPast(file.path, file.agent)
			s.size = file.size
		}
		seen[file.path] = s
		// A file can be newer than what was last said in it.
		if s.worth && now.Sub(s.session.since) <= pastFor {
			out = append(out, s.session)
		}
	}
	f.seen = seen

	notes, _ := loadNotes() // a problem with them is reported with the open sessions
	for i := range out {
		out[i].where = f.places.of(ctx, out[i].begun, out[i].dirs...)
		out[i].note = notes[out[i].id]
	}
	slices.SortStableFunc(out, func(a, b liveSession) int { return b.since.Compare(a.since) })
	return out
}

// readPast keeps only what is shown, as whole transcripts can be large.
func readPast(path string, a *agent) pastSession {
	tr := transcript{path: path}
	if _, err := tr.poll(); err != nil || tr.scripted {
		return pastSession{}
	}
	s := liveSession{id: sessionID(path), agent: a, name: tr.title, state: closed, home: tr.cwd}
	worth := false
	for i := range tr.turns {
		if t := &tr.turns[i]; !t.command && t.prompt != noPrompt {
			worth = true
			if s.name == "" {
				s.name = oneLine(t.prompt)
			}
			break
		}
	}
	s.describe(&tr)
	return pastSession{worth: worth, session: s}
}

// resumeCommand is what to type in any terminal to continue a closed session.
func (s *liveSession) resumeCommand(exe string) string {
	return "cd " + shellQuote(s.home) + " && " + exe + " " + s.agent.bin + " --resume=" + shellQuote(s.id)
}
