package main

import (
	"context"
	"os"
	"path/filepath"
	"testing"
)

func TestArchive(t *testing.T) {
	dir := t.TempDir()
	root := filepath.Join(dir, "pro[jects")
	file := filepath.Join(root, "p", "s.jsonl")
	if err := os.MkdirAll(filepath.Dir(file), 0o700); err != nil {
		t.Fatal(err)
	}
	db := filepath.Join(dir, "data", "history.db")
	st, err := openStoreAt(db, root, claude.patterns)
	if err != nil {
		t.Fatal(err)
	}
	defer st.Close()
	sync := func(want int) syncStats {
		t.Helper()
		got, err := st.sync(context.Background(), nil)
		if err != nil || got.updated != want {
			t.Fatalf("sync = %+v, %v; want %d updated", got, err, want)
		}
		return got
	}
	appendTo(t, file, `{"type":"user","cwd":"/w","message":{"content":"fix the parser"}}`+"\n"+`{"type":"assistant","message":{"content":[{"type":"text","text":"foo-bar`)
	sync(1)
	sync(0)
	appendTo(t, file, ` done"}]}}`+"\n"+`{"type":"user","message":{"content":"next"}}`+"\n")
	sync(1)

	for q, want := range map[string]int{"parser foo-bar": 1, "pars": 1, `"AND ( * :`: 0, "next": 1, "  ": 0, "nothere": 0} {
		got, err := st.search(q)
		if err != nil || len(got) != want {
			t.Errorf("search(%q) = %d hits, %v; want %d", q, len(got), err, want)
		}
	}

	// Claude Code cleaning up or rewriting its file must not lose history.
	if err := os.WriteFile(file, []byte("{}\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	if got := sync(0); got.shrunk != 1 {
		t.Errorf("shrunk = %d", got.shrunk)
	}
	if err := os.Remove(file); err != nil {
		t.Fatal(err)
	}
	sync(0)
	all, err := st.sessions()
	if err != nil || len(all) != 1 || all[0].prompts != 2 || all[0].project != "/w" || all[0].title != "fix the parser" {
		t.Fatalf("sessions = %+v, %v", all, err)
	}
	tr, err := st.load(all[0].session)
	if err != nil || prompts(&tr) != "fix the parser|next" || tr.turns[0].items[0].text != "foo-bar done" {
		t.Fatalf("loaded %q, %v", prompts(&tr), err)
	}

	for path, want := range map[string]os.FileMode{db: 0o600, db + "-wal": 0o600, filepath.Dir(db): 0o700} {
		fi, err := os.Stat(path)
		if err != nil {
			t.Fatal(err)
		}
		if fi.Mode().Perm() != want {
			t.Errorf("%s is %v, want %v", path, fi.Mode().Perm(), want)
		}
	}
}
