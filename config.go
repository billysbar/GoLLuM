package main

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"regexp"
)

// config is optional and hand-written: ~/.config/gollum/config.json.
type config struct {
	Archive bool `json:"archive"`
	Split   bool `json:"split"` // keep the history open above the agent
	Keys    struct {
		Switch string `json:"switch"`
		Zoom   string `json:"zoom"`
		Hide   string `json:"hide"`
		Shrink string `json:"shrink"`
		Grow   string `json:"grow"`
		Live   string `json:"live"`
	} `json:"keys"`
}

// These keys are taken away from the agent, so plain characters are refused.
var bindable = regexp.MustCompile(`^(F([1-9]|1[0-2])|([CMS]-)+([A-Za-z0-9]|F([1-9]|1[0-2])|Up|Down|Left|Right|Space|Tab|Enter))$`)

func loadConfig() (config, error) {
	c := config{Archive: true}
	c.Keys.Switch, c.Keys.Zoom, c.Keys.Hide, c.Keys.Shrink, c.Keys.Grow, c.Keys.Live = "F2", "F3", "F4", "F5", "F6", "F7"
	path, err := xdgPath("XDG_CONFIG_HOME", ".config", "config.json")
	if err != nil {
		return c, err
	}
	b, err := os.ReadFile(path)
	if errors.Is(err, fs.ErrNotExist) {
		return c, nil
	}
	if err != nil {
		return c, err
	}
	d := json.NewDecoder(bytes.NewReader(b))
	d.DisallowUnknownFields()
	if err := d.Decode(&c); err != nil {
		return c, fmt.Errorf("%s: %w", path, err)
	}
	seen := map[string]bool{}
	for _, k := range []string{c.Keys.Switch, c.Keys.Zoom, c.Keys.Hide, c.Keys.Shrink, c.Keys.Grow, c.Keys.Live} {
		if !bindable.MatchString(k) {
			return c, fmt.Errorf("%s: %q is not a usable key; try F2, M-h or C-Up", path, k)
		}
		if seen[k] {
			return c, fmt.Errorf("%s: %q is used twice", path, k)
		}
		seen[k] = true
	}
	return c, nil
}

// layout is remembered between launches.
type layout struct {
	// Named agent_pct before the history stayed open beside the agent. Sizes chosen
	// then, for a history opened only to be read, are left behind on purpose.
	AgentPct      int  `json:"agent_share"`
	ListPct       int  `json:"list_pct"`
	HistoryClosed bool `json:"history_closed"` // the agent had the whole window
}

func loadLayout() layout {
	l := layout{AgentPct: 65, ListPct: 33}
	if path, err := dataPath("layout.json"); err == nil {
		if b, err := os.ReadFile(path); err == nil {
			_ = json.Unmarshal(b, &l) // a damaged file only costs the saved sizes
		}
	}
	l.AgentPct = min(max(l.AgentPct, 15), 85)
	l.ListPct = min(max(l.ListPct, 15), 70)
	return l
}

func (l layout) save() error {
	path, err := dataPath("layout.json")
	if err != nil {
		return err
	}
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		return err
	}
	b, err := json.Marshal(l)
	if err != nil {
		return err
	}
	return writeAtomic(path, b)
}

func writeAtomic(path string, b []byte) error {
	tmp := fmt.Sprintf("%s.%d.tmp", path, os.Getpid())
	if err := os.WriteFile(tmp, b, 0o600); err != nil {
		return err
	}
	return os.Rename(tmp, path)
}

func dataPath(name string) (string, error) {
	return xdgPath("XDG_DATA_HOME", ".local/share", name)
}

func xdgPath(env, fallback, name string) (string, error) {
	if dir := os.Getenv(env); filepath.IsAbs(dir) {
		return filepath.Join(dir, "gollum", name), nil
	}
	home, err := os.UserHomeDir()
	if err != nil {
		return "", err
	}
	return filepath.Join(home, fallback, "gollum", name), nil
}
