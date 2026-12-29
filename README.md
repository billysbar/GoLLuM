# GoLLuM

**Go + LLM: remember where you were in every AI coding session.**

[![test](https://github.com/billysbar/GoLLuM/actions/workflows/test.yml/badge.svg)](https://github.com/billysbar/GoLLuM/actions/workflows/test.yml)

You have several Claude Code or GitHub Copilot CLI sessions open, in different repos.
You come back to one and have forgotten what it was for, how far it had got, or which
repo it is in. GoLLuM is a terminal tool, written in Go, that tells you:

![A status bar says that another session needs an answer. F7 lists every open session with its repo, branch and a recap of its goal and next step. A note is written on one, and then F2 opens the history of the current session.](docs/demo.gif)

- **Which session needs you.** Every window's status bar counts the others that are
  waiting for an answer, and `F7` lists them over whatever you are doing.
- **Where you were.** Each session shows its goal, how far it got and the next step,
  from the recap Claude Code writes, and any note you left yourself.
- **Which repo it is.** The repo, branch and uncommitted changes, in a colour of its own.
- **What you had closed.** Sessions of the last week, ready to resume, and an archive of
  all of them that you can search.

You do not have to keep checking the other windows. The status bar tells you when one
needs an answer, and `F7`, or a click on that message, opens the list on it:

![The status bar shows the repo, branch and changed files. While you work, "1 other needs you" appears in it. F7 opens the list of sessions with that one chosen: it wants to run npm publish.](docs/bar.gif)

You work in the real, unmodified agent, so approvals, slash commands, diffs and updates
all work as normal. GoLLuM only reads its session files, makes no network requests and
asks no model anything.

## Before you install

- **It archives your sessions**, unencrypted and including any secrets in them. It says so
  before the first time, and you can [turn that off while you work](#configure).
- **Going to another window needs iTerm2.** The rest works in any terminal.
- **Developed on macOS.** The tests also pass on Linux, but nobody has used it there yet.
- **Copilot shows less.** It writes no recaps, and only its sessions started with
  `gollum` are listed as open.

## Install

```sh
brew install --cask billysbar/tap/gollum
```

This works on macOS and Linux, and installs [tmux](https://github.com/tmux/tmux) too. You
also need git and at least one of the two agents. Then run `gollum` where you would have
run `claude`, or `gollum copilot` for Copilot. You can also
[make Copilot the default](#claude-code-or-copilot).

Without Homebrew, install tmux 3.5+, then either:

- **Download it** from the [Releases page](https://github.com/billysbar/GoLLuM/releases)
  and follow the `INSTALL.txt` inside. To check first that GitHub built the file from this
  repository: `gh attestation verify gollum_*.tar.gz --repo billysbar/GoLLuM`
- **Build it** with Go 1.27+: `git clone https://github.com/billysbar/GoLLuM.git`, then
  `go build -o gollum .` in that folder, and put `gollum` somewhere on your `PATH`.

The [Gollum wiki](https://github.com/gollum/gollum) also installs a command called
`gollum`. If you have both, build this one under another name.

## Claude Code or Copilot?

Plain `gollum` starts **Claude Code**. To make it start **Copilot** instead, set
`GOLLUM_AGENT`:

```sh
export GOLLUM_AGENT=copilot
```

| You type | Normally | With `GOLLUM_AGENT=copilot` |
|---|---|---|
| `gollum` | Claude Code | **Copilot** |
| `gollum browse`, `sync` or `forget` | Claude Code's archive | **Copilot's archive** |
| `gollum claude` | Claude Code | Claude Code |
| `gollum copilot` | Copilot | Copilot |

Where to put that line depends on where you want Copilot:

- **Everywhere:** in `~/.zshrc`, or `~/.bashrc` for bash. Then open a new terminal.
- **In one terminal window:** type it there. Other windows are not affected, so both agents
  can run at once.
- **In one project:** in its `.envrc`, with [direnv](https://direnv.net).

`gollum live` and `F7` always show both agents.

## Use

| Command | |
|---|---|
| `gollum [args...]` | Start Claude Code with its history on `F2`; arguments are passed on |
| `gollum copilot [args...]` | The same for Copilot CLI |
| `gollum claude [args...]` | Claude Code, whatever the default |
| `gollum live` | Every open session, those that need you first, then recently closed ones |
| `gollum browse`, `gollum copilot browse` | Browse, search and resume archived sessions |
| `gollum sync`, `gollum copilot sync` | Update the archive now |
| `gollum forget <session id>`, `gollum copilot forget <session id>` | Delete one session from the archive, after asking |
| `gollum view <file.jsonl>` | Open one session file |
| `gollum --help`, `gollum --version` | List these commands, or say which version this is |

Copilot gets the same status bar and history, and `F7` lists both agents' sessions
together:

![A Copilot session with GoLLuM's status bar. F7 lists it among the Claude Code sessions, and F2 opens its history.](docs/copilot.gif)

These keys work anywhere:

| Key | |
|---|---|
| `F2` | Open the history and move to it, or go back to the agent and close it |
| `F3` | Zoom the current pane |
| `F4` | Split view: see the history above while you go on typing to the agent. Again for the full window |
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
| `o` | Resume it live in its original folder, or go to its window if it is already open; also works while reading it |
| `/` | Search prompts and output, in this folder or all of them |
| `D` | Forget it: delete it from the archive, after asking |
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

The status bar shows each window's repo, branch, uncommitted changes and agent, or its
folder if that is not in git. The terminal's title is the name the agent gives the
session, then the folder.

`XDG_CONFIG_HOME` and `XDG_DATA_HOME` move GoLLuM's own files. Agents' sessions
are found through `CLAUDE_CONFIG_DIR` and `COPILOT_HOME` if those are set.

## Your data

- Archives live in `~/.local/share/gollum/`: `history.db` for Claude Code and
  `history-copilot.db` for Copilot. Delete a file to forget all of that history. Pane
  sizes are kept beside them in `layout.json`, and the last list of open Claude Code
  sessions in `live.json`. Your notes are in `notes.json`.
- They hold full transcripts, **including any secrets that appeared in a
  session**. Only your user can read them, but they are not encrypted.
- To forget one session, for example because a password got into it, find it in
  `gollum browse` and press `D`. That erases its text and your note on it from GoLLuM's
  files, and it is never archived again, even if you resume it. The agent's own copy is
  left alone: you are told if there is one, and `gollum forget` says where. Backups of
  the archive are not touched either.
- GoLLuM itself makes no network requests.
- Archived sessions survive the agent deleting or rewriting its own copy.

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
gofmt -l . && go vet ./... && go test -race ./...
```

`./docs/demo.sh` records the first GIF again, `./docs/demo.sh bar` the second and
`./docs/demo.sh copilot` the third, using [VHS](https://github.com/charmbracelet/vhs), a
short real session of the agent and made-up ones for the list.

## Release

Tag the commit and push the tag:

```sh
git tag v1.2.3 && git push origin v1.2.3
```

The `release` workflow runs the tests, builds for macOS and Linux, signs a
[build attestation](https://docs.github.com/en/actions/concepts/security/artifact-attestations),
publishes the release and adds it to
[billysbar/homebrew-tap](https://github.com/billysbar/homebrew-tap). If a step fails before
publishing, the release stays a draft. A tag like `v1.2.3-rc.1` makes a pre-release, which
Homebrew does not get.

It needs the repository to be public, and a `HOMEBREW_TAP_GITHUB_TOKEN` secret: a
fine-grained token with *Contents: Read and write* on the tap only. If the token has
expired, replace it and re-run the `homebrew` job.

## Licence

[MIT](LICENSE)

The name is Go + LLM. An independent project, not affiliated with or endorsed by
Anthropic, GitHub or Middle-earth Enterprises.
