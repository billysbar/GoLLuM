package main

// keyHelp is one line of the list shown by "?".
type keyHelp struct{ keys, does string }

var browseKeys = []keyHelp{
	{"↑ ↓  PgUp PgDn", "choose a session"},
	{"Home End", "first or last session"},
	{"Enter", "read it, or click it again"},
	{"o", "resume it live in its own folder"},
	{"/", "search prompts and output"},
	{"Esc", "clear the search"},
	{"a", "this folder, or all folders"},
	{"D", "forget it: delete it from the archive"},
	{"Space b", "scroll the preview"},
	{"q", "quit"},
}

// keys lists what works in this session view.
func (m *model) keys() []keyHelp {
	out := []keyHelp{
		{"↑ ↓", "choose a prompt, or scroll the output"},
		{"← →", "move between prompts and output"},
		{"PgUp PgDn", "scroll the output"},
		{"Home End", "first or last prompt, or top or bottom"},
		{"/", "filter by prompt or output; Esc clears"},
		{"Tab, Enter", "pick and open steps, a tool call or a diff"},
		{"t", "show steps, then everything, then only replies"},
		{"y", "copy the prompt and its reply"},
		{"c", "copy the last code block; again for earlier ones"},
		{"< >", "change the list width"},
	}
	if m.state == "" {
		return append(out, keyHelp{"q", "quit"})
	}
	out = append(out, keyHelp{"r", "run this prompt again, or double-click it"})
	if m.switchKey != "" {
		out = append(out, keyHelp{m.switchKey, "switch to the agent"})
	}
	return append(out, keyHelp{"Ctrl-C twice", "exit, closing the agent too"})
}

func keyLines(keys []keyHelp) []string {
	const w = 16
	var out []string
	for _, k := range keys {
		out = append(out, " "+bold.Render(pad(k.keys, w))+dim.Render(k.does))
	}
	return out
}
