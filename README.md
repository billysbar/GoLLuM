# GoLLuM

**Go + LLM: remember where you were in every AI coding session.**

[![test](https://github.com/billysbar/GoLLuM/actions/workflows/test.yml/badge.svg)](https://github.com/billysbar/GoLLuM/actions/workflows/test.yml)

You have several Claude Code or GitHub Copilot CLI sessions open, in different repos.
You want to know what each one is doing, how far it has got, and which one is waiting
for you. GoLLuM is a terminal tool, written in Go, that keeps a list of them. Simplified, it
looks like this:

![Three open sessions in three repos. The first, api, needs you: it asks whether to allow npm publish. In shop, Copilot is working on a load test. In site the plan is ready, so it is your turn.](docs/sessions.png)

It tells you:

- **Which session needs you.** The status bar counts the other sessions that are waiting
  for an answer. `F7`, or a click on that message, lists them, and `Enter` takes you to one:
  in [your own tmux](#on-linux-or-in-your-own-tmux) on Linux or a Mac, or in iTerm2.
- **Where you were.** Each session shows its goal, how far it got and the next step,
  from the recap Claude Code writes, and any note you left yourself.
- **Which repo it is.** The repo, branch and uncommitted changes, in a colour of its own.
- **What you had closed.** Sessions of the last week, ready to resume, and an archive of
  all of them that you can search.

So you can work in one window and let the status bar tell you when another needs you. In this
recording it does so after a few seconds, and `F7` opens the list:

![A new session starts with its history open above the agent, and the first prompt appears there. While you work, "1 other needs you" appears in the status bar. F7 lists every open session with its repo, branch and a recap of its goal and next step, starting at the one that needs you: it wants to run npm publish. A note is written on another.](docs/demo.gif)

The history of the session you are in opens above the agent. Press `F2` to move into it,
scroll through your prompts, read the reply to each, and open its steps to see every command
and diff. `F4` gives the agent the whole window. Here the history has been made taller with
`F6`:

![F2 moves into the history above the agent. On the left are the prompts, each with its time, duration and number of tools. Going up through them shows the reply to each on the right. The steps of one are opened, showing its diffs and the output of a command, and then the prompts are filtered by a word. F2 again closes the history.](docs/history.gif)

You work in the real, unmodified agent, so approvals, slash commands, diffs and updates
all work as normal. GoLLuM runs it in a private [tmux](https://github.com/tmux/tmux),
separate from any tmux of your own, and adds a hook for that launch only, to learn which
session is open. It never changes the agent's files, makes no network requests and never
calls a model itself.

## Before you install

- **It archives every session your agent still has**, not only those started with `gollum`.
  The copies are unencrypted and include any secrets in them. It says so before the first
  time. See [Your data](#your-data).
- **macOS or Linux, not Windows.** It is developed on macOS. The tests also pass on Linux,
  but it has had no everyday use there yet, so reports are welcome.
- **Going to another session's window needs [your own tmux](#on-linux-or-in-your-own-tmux) or
  iTerm2.** The rest works in any terminal.
- **On Linux, copying** needs `xclip`, `xsel` or `wl-clipboard`, or a terminal that lets
  programs copy (OSC 52), which also works over SSH.
- **Copilot shows less, because it provides less.** Unlike Claude Code, it writes no recaps.
  Open sessions of both are listed, whether or not they were started with `gollum`.

## Install

```sh
brew install --cask billysbar/tap/gollum
```

This installs tmux too. You also need git and at least one of the two agents.

Without Homebrew, install tmux 3.5+ and check it with `tmux -V`: some Linux distributions,
such as Ubuntu 24.04, have an older one. Then either:

- **Download it** from the [Releases page](https://github.com/billysbar/GoLLuM/releases)
  and follow the `INSTALL.txt` inside. To check first that GitHub built the file from this
  repository: `gh attestation verify gollum_*.tar.gz --repo billysbar/GoLLuM`
- **Build it** with Go 1.27+: `git clone https://github.com/billysbar/GoLLuM.git`, then
  `go build -o gollum .` in that folder, and put `gollum` somewhere on your `PATH`.

The [Gollum wiki](https://github.com/gollum/gollum) also installs a command called
`gollum`. If you have both, build this one under another name.

**To update**, run `brew upgrade --cask gollum`. Windows that are already open keep the old
version until you start them again.

**To uninstall**, run `brew uninstall --cask gollum`, then delete `~/.local/share/gollum`,
which holds the archive, and `~/.config/gollum`. The agents keep their own sessions.

## Start

1. Run `gollum` where you would have run `claude`, or `gollum copilot` for Copilot.
2. Work as usual. Your prompts and their replies collect in the history above the agent.
   Press `F5` or `F6` to make it smaller or larger, or drag the border. Press `F4` to close
   it and give the agent the whole window, or to open it again. The next start is as you left
   it, except that a window under 30 lines high starts with it closed.
3. Press `F2` to move into the history, and `F7` to see every open session.

The status bar at the bottom shows the repo, branch, number of changed files and agent.

**On a Mac, `F2` and `F7` may change the brightness or the music instead.** Hold `Fn` as
well, or turn on *Use F1, F2, etc. keys as standard function keys* in System Settings →
Keyboard → Keyboard Shortcuts → Function Keys. You can also [choose other keys](#configure).

## On Linux, or in your own tmux

Start your sessions in windows or panes of one tmux, and `F7` then `Enter` takes you straight
to the one that needs you. It works in any terminal, over SSH too, and there is nothing to
set up:

```sh
tmux              # your own, as usual
gollum            # in one window, and again in others
```

- It also finds sessions you started there with plain `claude` or `copilot`.
- `o` in `gollum browse` goes to a session that is already open in the same way.
- Your tmux and its keys are left as they are. GoLLuM's private one runs inside a pane of it.
- If the session is in a tmux that no terminal is showing, GoLLuM gives you the command to
  attach to it.

Without a tmux of your own, `F7` still shows which session needs you, and only iTerm2 on a Mac
can be told to bring its window forward.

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

![A Copilot session with GoLLuM's status bar. F7 lists it among the Claude Code sessions.](docs/copilot.gif)

## Commands

`gollum`, `browse`, `sync` and `forget` are for the default agent. Put `claude` or `copilot`
after `gollum` to choose, as in `gollum copilot browse`.

| Command | |
|---|---|
| `gollum [args...]` | Start the agent. Arguments are passed on to it, and those that only print something, such as `-p`, run without a history |
| `gollum live` | List every open session, then recently closed ones |
| `gollum browse` | Browse, search and resume archived sessions |
| `gollum sync` | Update the archive now |
| `gollum forget <session id>` | Delete one session from the archive, after asking |
| `gollum view <file.jsonl>` | Open one session file |
| `gollum --help`, `gollum --version` | List these commands, or say which version this is |

## Keys

`?` lists the keys in the history, the session list and `gollum browse`.

### Anywhere

| Key | |
|---|---|
| `F2` | Open the history and move to it, or go back to the agent and close it |
| `F3` | Zoom the current pane |
| `F4` | Close the history, giving the agent the whole window, or open it above while you go on typing |
| `F5` `F6`, or drag | Resize, showing the history if it is hidden; the size is remembered |
| `F7`, or click the left of the status bar | List every open session, over this window |
| Click | Move to that pane, leaving the history open |
| `Ctrl-C` twice | Exit, closing the agent too |

### History (`F2`)

| Key | |
|---|---|
| `↑` `↓` | Choose a prompt, or scroll the output |
| `←` `→` | Move between prompts and output |
| `PgUp` `PgDn` | Scroll the output |
| `Home` `End` | First or last prompt, or top or bottom of the output |
| `/` | Filter by prompt or output; `Esc` clears |
| `r`, or double-click | Run that prompt again, after asking. The agent must have finished |
| `y` | Copy the prompt and its reply |
| `c` | Copy the last code block in the reply; repeat for earlier ones |
| `Tab` then `Enter`, or click | Open the steps, or one tool call or diff in them |
| `t` | Show the steps in every reply, then everything in them, then only replies |
| `<` `>` | Change the list width |

Tool calls and diffs are folded into one **Steps** line, which counts them and any changed
lines. Dimmed italic text is Claude Code's own summary, shown where it did not save the
full text; `y` leaves it out.

### Open sessions (`F7` or `gollum live`)

| Key | |
|---|---|
| `↑` `↓` | Choose a session. The list opens on one that needs you |
| `Enter`, or click the chosen one | Go to its window |
| `n` | Write a note on it, such as "waiting on Sam's review"; empty removes it |
| `Space` `b` | Scroll the preview |
| `Esc` or `F7` | Close the list over a window |
| `q` | Quit |

- **Needs you** means a session cannot go on until you answer it, and **Your turn** that it
  has finished. A `*` marks a repo with uncommitted changes.
- **Recently closed** has up to ten sessions from the last seven days. `Enter` resumes one
  and comes back to the list when it ends. Over a window it copies the command instead, for
  a new tab.
- **The preview** shows Claude Code's recap, then the latest prompt and reply. Claude Code
  writes a recap when its window has been left for a few minutes, unless that is off in its
  `/config`. An old one says how many prompts it misses.
- You are told if another session is open in the same folder, as the two could change files
  under each other.
- Your note also shows in `gollum browse` and in that window's status bar.
- `Enter` can go to windows of [your own tmux](#on-linux-or-in-your-own-tmux) and of iTerm2.
- macOS asks once whether GoLLuM may switch iTerm2 windows. A Claude Code background session
  has no window, so it opens in place. `Ctrl-Z` comes back, as the status bar says then.

### Archive (`gollum browse`)

| Key | |
|---|---|
| `↑` `↓`, `PgUp` `PgDn` | Choose a session |
| `Enter`, or click the chosen one | Read it, with the history's keys |
| `o` | Resume it in its original folder, or go to its window if it is already open |
| `/` | Search prompts and output |
| `a` | Switch between this folder, with those below it, and all folders |
| `D` | Forget it: delete it from the archive, after asking |
| `Space` `b` | Scroll the preview, which needs a window 90 columns wide |
| `Esc` | Clear the search, or go back to the list from a session |
| `q` | Quit |

A search finds prompts where every word appears in the prompt or its output, and lists the
newest 200. A session can still be read, but not resumed, once the agent has deleted its own
copy or the folder is gone.

## Configure

Optional, in `~/.config/gollum/config.json`:

```json
{
  "archive": true,
  "split": false,
  "keys": { "switch": "F2", "zoom": "F3", "hide": "F4", "shrink": "F5", "grow": "F6", "live": "F7" }
}
```

- **`archive`**: `false` stops archiving when you start and leave an agent. `gollum browse`
  and `gollum sync` still update the archive.
- **`split`**: `true` always starts with the history open, and `F2` then only switches
  between the two, without closing it.
- **`keys`** use tmux names, such as `M-h` for Option-H. In iTerm2 that needs the left
  Option key set to `Esc+`. Plain characters are refused, because they belong to the agent.

`XDG_CONFIG_HOME` and `XDG_DATA_HOME` move GoLLuM's own files. Agents' sessions are found
through `CLAUDE_CONFIG_DIR` and `COPILOT_HOME` if those are set.

## Your data

- **What is kept:** full transcripts, including any secrets in them, so that you can still
  search a session after the agent has deleted or rewritten its own copy.
- **Where:** in `~/.local/share/gollum/`, as `history.db` for Claude Code and
  `history-copilot.db` for Copilot, beside your notes and pane sizes. Only your user can
  read them, but they are not encrypted.
- **When:** as you start and leave an agent, and when you run `gollum browse` or
  `gollum sync`.
- **How much:** nothing is ever removed by itself. As a guide, 600 sessions took 480 MB.
- **To forget one session**, for example because a password got into it, find it in
  `gollum browse` and press `D`. That erases it and your note on it, and it is never archived
  again, even if you resume it. The agent's own copy and any backups are left alone;
  `gollum forget` says where the agent's copy is.
- **To forget everything**, delete the `.db` files. The next start archives whatever the
  agent still has, including any session you had erased with `D` or `gollum forget`, unless
  you delete the agent's copies as well.

## Limits

- Session file formats are internal to each agent and can change. Unknown records are
  skipped, and the raw text is archived so it can be read again after a fix.
- Seeing which Claude Code sessions are open, in `F7`, `gollum live` and the status bar,
  needs a version with `claude agents --json`.
- Copilot has no command for that. Its sessions started without `gollum` are found from lock
  files it does not document, so an update to Copilot could hide them. They are listed from
  their first prompt.
- A resumed Copilot session appears after your next prompt, not immediately.
- Replies appear in finished chunks, not word by word.
- Subagent conversations are not shown.

## If something does not work

Start `gollum` with `GOLLUM_DEBUG=1`, make it happen again, and look in
`~/.local/share/gollum/debug.log`. It says what failed, with no text from your sessions, but
it can name your folders. Then [open an issue](https://github.com/billysbar/GoLLuM/issues).

## Develop

```sh
gofmt -l . && go vet ./... && go test -race ./...
```

`./docs/demo.sh` records the first GIF again, and `./docs/demo.sh history` or `copilot` the
others, using [VHS](https://github.com/charmbracelet/vhs), a short real session of the agent
and made-up ones for the list. The conversation in `history` is made up too.
[RELEASING.md](RELEASING.md) says how to make a release.

## Licence

[MIT](LICENSE)

Built by Alan Dodson with [Claude Code](https://claude.com/claude-code).

The name is Go + LLM. An independent project, not affiliated with or endorsed by
Anthropic, GitHub or Middle-earth Enterprises.

---

<h3 align="center">More apps by the same developer</h3>

<div align="center">

| App | What it is |
| :-- | :-- |
| 🔖 **GoLLuM** *(this app)* | A terminal tool that shows which Claude Code and Copilot CLI sessions need you, and where you were in each · open source |
| 📸 [**GoPhotoSort**](https://github.com/billysbar/GoPhotoSort) | A command-line tool that sorts photos and videos into folders by location and date · open source |
| ✅ [**GoTodo**](https://github.com/billysbar/GoTodo) | A fast to-do list in the macOS menu bar · open source |
| 🔔 [**GoMeet**](https://github.com/billysbar/GoMeet) | Today's meetings in the menu bar, with alerts before each one · open source |
| 🚦 [**GoNoGo**](https://usegonogo.com/) | A free Chrome and Edge extension that flags hotel listings that allow pets · closed source |

</div>
