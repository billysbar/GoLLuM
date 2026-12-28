# GoLLuM

*It keeps every prompt. Its precious.*

GoLLuM keeps your prompt and output history one key away in a real Claude Code or
GitHub Copilot CLI session, and keeps a permanent, searchable archive of both. The
agent has the whole window until `F2` opens the history above it:

```
╭─ Prompts (3) ────────────╮╭─ Output ───────────────────────────────╮
│  ✓ add a config file     ││why is the build failing?               │
│    14:02 · 1m 12s        ││14:05 · 48s                             │
│▌ ⠹ why is the build fai… ││▸ Steps 7 tools · Bash go build  running│
│▌   14:05 · 48s · 7 tools ││                                        │
╰──────────────────────────╯╰────────────────────────────────────────╯
 the real, unmodified agent runs down here
 ❯
```

The agent itself is untouched, so approvals, slash commands, diffs and updates
all work as normal. GoLLuM only reads its session files.

Running an earlier prompt again, then searching the archive:

![A prompt is picked in the history and run again in the live session, then a search in gollum browse finds and opens an old one](docs/demo.gif)

Recorded with `"split": true`, which keeps the history open.

## Install

Needs Go 1.27+, [tmux](https://github.com/tmux/tmux) 3.5+ and at least one of
the two agents. Developed on macOS; Linux should work but is untested.

```sh
brew install tmux
go build -o gollum .     # then put it somewhere on your PATH
```

## Use

| Command | |
|---|---|
| `gollum [args...]` | Start Claude Code with its history on `F2`; arguments are passed on |
| `gollum copilot [args...]` | The same for Copilot CLI |
| `gollum claude [args...]` | Claude Code, whatever the default |
| `gollum live` | Every open session, those that need you first, then recently closed ones |
| `gollum browse`, `gollum copilot browse` | Browse, search and resume archived sessions |
| `gollum sync`, `gollum copilot sync` | Update the archive now |
| `gollum view <file.jsonl>` | Open one session file |
| `gollum --help` | List these commands |

These keys work anywhere:

| Key | |
|---|---|
| `F2` | Open the history and move to it, or go back to the agent and close it |
| `F3` | Zoom the current pane |
| `F4` | Show or hide the history while staying in the agent |
| `F7`, or click the left of the status bar | Every open session, over this window |
| Click | Move to that pane, leaving the history open |
| `Ctrl-C` twice | Exit |
| `F5` / `F6`, or drag | Resize, showing the history if it is hidden; the size is remembered |

These work in the history pane:

| Key | |
|---|---|
| `↑` `↓` | Choose a prompt, or scroll the output |
| `←` `→` | Move between prompts and output |
| `PgUp` `PgDn` | Scroll the output |
| `Home` `End` | First or last prompt, or top or bottom of the output |
| Double-click, or `r` | Run that prompt again, after asking (live sessions only) |
| `/` | Filter by prompt or output; `Esc` clears |
| `Tab` then `Enter`, or click | Open the steps, or one tool call or diff in them |
| `t` | Show the steps in every reply, then everything in them, then only replies |
| `y` | Copy the prompt, as a `>` quote, and its reply |
| `c` | Copy only the last code block in the reply, without the text around it; repeat for earlier blocks |
| `<` `>` | Change the list width |
| `?` | List these keys |

The output shows what the agent said. Its tool calls and diffs are folded into one
**Steps** line, which counts them and any changed lines. A filter that matches
only inside a tool call opens it.

When asked whether to run a prompt again, choose Yes or No with `←` `→` and
`Enter`, press `y` or `n`, or click. No is chosen to begin with. `Esc`, or a click
in the prompt list, also means No. A prompt cannot be run again while the agent
is still working.

Dimmed italic text in the output is Claude Code's own summary, shown where it
did not save the full text. `y` leaves it out.

`F7` shows every open session over the window you are in, starting at one that needs
you. `Enter` goes to a session and `Esc` or `F7` closes the list. `gollum live` shows
the same in a window of its own:

```
╭─ Open sessions (3) ──────────────────────────────────────────────────────────╮
│ Needs you (1)                                                                │
│▌ ! api* fix/retry  payment-retry      Claude Code  4m   Allow Bash: npm pub… │
│ Working (1)                                                                  │
│  ⠹ shop main       add a test for it  Copilot      48s  add a test for it    │
│ Your turn (1)                                                                │
│  ✓ site main       launch-plan        Claude Code  6m   The plan is ready.   │
╰─ ↑↓ choose · enter go to it · n note · ? keys · q quit ──────────────────────╯
╭─ payment-retry ──────────────────────────────────────────────────────────────╮
│api fix/retry · 3 uncommitted files · ~/api                                   │
│Recap · 12m ago                                                               │
│The goal is to retry failed payments; the client is done and tested. Next,    │
│publish the package.                                                          │
│──────────────────────────────────────────────────────────────────────────────│
```

**Needs you** means a session cannot go on until you answer it; **Your turn** means
it has finished. Each session starts with its repo and branch, and a `*` if there are
uncommitted changes. A repo has the same colour everywhere, though two can share one.

Below the list is where the chosen session had got to: Claude Code's own recap of the
goal and the next step, then the latest prompt and reply, which `Space` and `b` scroll.
Claude Code writes a recap when its window has been left for a few minutes, unless that
is turned off in its `/config`, so new sessions have none and an old one says how many
prompts it misses. Copilot has no recaps. You are also told if another session is open
in the same folder, where the two could change files under each other.

`n` writes a note of your own on a session, such as "waiting on Sam's review". It
shows in the list, in `gollum browse` and in that window's status bar until you empty it.

`Enter`, or a click on the chosen one, goes to the session's window. That needs iTerm2,
and macOS asks once whether to allow it. A Claude Code background session has no
window, so it opens in place; `Ctrl-Z` comes back.

**Recently closed** lists up to ten sessions of either agent from the last seven days, so
you can pick up where you left off. `Enter` resumes one in place and comes back to the
list when it ends. In the `F7` list it copies the command to resume it, for a new tab.

The open ones are every Claude Code session on this computer, however it was started, but only
the Copilot sessions that were started with `gollum`. Each GoLLuM window's status bar
also says how many other sessions need you.

`gollum browse` lists sessions beside a preview of the chosen one: its last recap and
branch, latest prompts and last reply, or for a search, the match. It starts with the current
folder and those below it, or with every folder if there is nothing there. In a
window under 90 columns wide there is no preview.

These work in the list:

| Key | |
|---|---|
| `↑` `↓`, `PgUp` `PgDn` | Choose a session |
| `Enter`, or click the chosen one | Read it, with the history pane's keys |
| `a` | Switch between this folder and all folders |
| `Space` `b`, or the wheel over it | Scroll the preview |
| `o` | Resume it live in its original folder; also works while reading it |
| `/` | Search prompts and output, in this folder or all of them |
| `Esc` | Clear the search, or go back to the list from a session |
| `?` | List these keys |
| `q` | Quit |

To run an old prompt again, resume its session with `o`, then use `F2` and `r`. A
session cannot be resumed once the agent has deleted its own copy or the folder
is gone, but it can still be read.

A search finds prompts where every word appears in the prompt or its output, and
lists the newest 200. Opening one goes to the match.

## Configure

Optional, in `~/.config/gollum/config.json`:

```json
{
  "archive": true,
  "split": false,
  "keys": { "switch": "F2", "zoom": "F3", "hide": "F4", "shrink": "F5", "grow": "F6", "live": "F7" }
}
```

`"archive": false` stops archiving during live sessions only: `gollum browse` and
`gollum sync` still update the archive.

`"split": true` keeps the history open above the agent. `F2` then only switches
between the two, and running a prompt again leaves the history open.

Keys use tmux names, such as `M-h` for Option-H. In iTerm2 that needs the left
Option key set to `Esc+`. Plain characters are refused, because they belong to
the agent, and so is using one key twice.

To make Copilot the default for `gollum`, `gollum browse` and `gollum sync`:

```sh
export GOLLUM_AGENT=copilot   # or claude; `gollum claude ...` still overrides it
```

The variable belongs to one shell, so each terminal window can have its own
agent: leave it unset in one window and plain `gollum` runs Claude Code, export
it in another and plain `gollum` runs Copilot. Both can run at once. To set it
for you rather than by hand, put the `export` in a project's `.envrc` with
[direnv](https://direnv.net), or in a terminal profile's start-up command, such
as iTerm2's Profile → General → Send text at start. Not in `~/.zshrc`, which
would set it in every window. The status bar shows each window's repo, branch,
uncommitted changes and agent, or its folder if that is not in git. The terminal's title is the name the agent gives the
session, then the folder.

`XDG_CONFIG_HOME` and `XDG_DATA_HOME` move GoLLuM's own files. Agents' sessions
are found through `CLAUDE_CONFIG_DIR` and `COPILOT_HOME` if those are set.

## Your data

- Archives live in `~/.local/share/gollum/`: `history.db` for Claude Code and
  `history-copilot.db` for Copilot. Delete a file to forget that history. Pane
  sizes are kept beside them in `layout.json`, and the last list of open Claude Code
  sessions in `live.json`. Your notes are in `notes.json`.
- They hold full transcripts, **including any secrets that appeared in a
  session**. Only your user can read them, but they are not encrypted.
- GoLLuM itself makes no network requests.
- Archived sessions survive the agent deleting its own copy.

## Limits

- Session file formats are internal to each agent and can change. Unknown
  records are skipped, and the raw text is archived so it can be read again
  after a fix.
- A resumed Copilot session appears after your next prompt, not immediately.
- Replies appear in finished chunks, not word by word.
- Subagent conversations are not shown.
- `gollum live` needs a Claude Code with `claude agents --json`.

## Develop

```sh
go vet ./... && go test -race ./...
```

`./docs/demo.sh` records the GIF above again, using
[VHS](https://github.com/charmbracelet/vhs) and a short real Claude Code session.

## Share a binary

```sh
./release.sh
```

This writes `dist/gollum-macos-arm64.zip` for Apple Silicon Macs: the binary,
install steps and licences, but no source. It is not signed by Apple, so
recipients clear a quarantine flag once, as `INSTALL.txt` explains.

## Licence

[MIT](LICENSE)

An independent project, not affiliated with Anthropic, GitHub or Middle-earth.
