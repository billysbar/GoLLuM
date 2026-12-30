#!/usr/bin/env bash
# Records docs/demo.gif, docs/history.gif with "demo.sh history", or docs/copilot.gif with
# "demo.sh copilot". Needs vhs, tmux, git, python3 and a signed-in Claude Code, or for the
# last one a signed-in Copilot CLI.
# The window is a real session in a new folder, so it uses a little quota, except for
# history, which resumes a made-up one and asks nothing. The other sessions are made up.
# Look through the result before publishing it: the agent's own window is in the picture.
set -euo pipefail
cd "$(dirname "$0")/.."
tape=${1:-demo}
[ -f "docs/$tape.tape" ] || { echo "demo: there is no docs/$tape.tape" >&2; exit 1; }

repos=$HOME/gollum-demo
mkdir "$repos" # fails rather than touching a folder that exists
work=$(mktemp -d)
resumed=
trap 'rm -rf "$work" "$repos"; [ -z "$resumed" ] || { rm -f "$resumed"; rmdir "${resumed%/*}" 2>/dev/null; }' EXIT
mkdir -p "$work/bin" "$work/config/gollum" "$work/data/gollum" "$work/agent" "$work/copilot" "$work/tmp"

go build -o "$work/bin/gollum" .

# Keeps the real session out of the demo archive.
echo '{"archive": false}' >"$work/config/gollum/config.json"
if [ "$tape" = copilot ]; then # it is about the agent and the list
	echo '{"history_closed": true}' >"$work/data/gollum/layout.json"
elif [ "$tape" = history ]; then # it is about the history, so give that more room
	echo '{"agent_share": 50}' >"$work/data/gollum/layout.json"
fi

# vhs cannot press F2 or F7, so Alt-H and Alt-L do the same in the recording. Alt-N
# makes another session need you, for a tape that begins without one.
cat >"$work/bin/tmux" <<SH
#!/bin/sh
if [ "\$1 \$3 \$5" = "-S -f new-session" ]; then
	sed -n 's/^bind -n F2 /bind -n M-h /p' "\$4" >"\$4.demo"
	echo 'bind -n M-n run-shell "cp $work/agent/waiting.json $work/agent/listing.json"' >>"\$4.demo"
	cat "\$4.demo" >>"\$4"
fi
if [ "\$5 \$6 \$7" = "bind-key -n F7" ]; then
	sock=\$2 conf=\$4
	shift 7
	"$(command -v tmux)" -S "\$sock" -f "\$conf" bind-key -n M-l "\$@"
	exec "$(command -v tmux)" -S "\$sock" -f "\$conf" bind-key -n F7 "\$@"
fi
exec "$(command -v tmux)" "\$@"
SH

# GoLLuM sees only the made-up sessions, and the real Claude Code none of the demo's
# folders. It installs itself under XDG_DATA_HOME, so it would move there and be
# deleted with the folder.
usual() { # prints commands that put the environment back as it is now
	for v in CLAUDE_CONFIG_DIR COPILOT_HOME XDG_CONFIG_HOME XDG_DATA_HOME TMPDIR; do
		if [ -n "${!v:-}" ]; then printf 'export %s=%q\n' "$v" "${!v}"; else echo "unset $v"; fi
	done
}
claude=$(command -v claude)
installed=$(readlink "$claude" || true)
{
	echo '#!/bin/sh'
	printf '[ "$1" = agents ] && exec cat %q\n' "$work/agent/listing.json"
	usual
	echo 'export DISABLE_AUTOUPDATER=1'
	printf 'exec %q "$@"\n' "$claude"
} >"$work/bin/claude"
chmod +x "$work/bin/tmux" "$work/bin/claude"
if [ "$tape" = copilot ]; then
	copilot=$(command -v copilot)
	{
		echo '#!/bin/sh'
		usual
		printf 'exec %q "$@"\n' "$copilot"
	} >"$work/bin/copilot"
	chmod +x "$work/bin/copilot"
fi

repo() { # name, branch
	git init -q -b main "$repos/$1"
	git -C "$repos/$1" -c user.name=demo -c user.email=demo@example.com commit -q --allow-empty -m "Start"
	[ "$2" = main ] || git -C "$repos/$1" checkout -q -b "$2"
}
repo api fix/payment-retry
repo shop main
repo site main
repo greeter main
touch "$repos/api/client.go" "$repos/api/client_test.go" "$repos/shop/pool.go"
cat >"$repos/greeter/greet.py" <<'PY'
def greet(name):
    return f"Hello, {name}!"
PY
git -C "$repos/greeter" add greet.py
git -C "$repos/greeter" -c user.name=demo -c user.email=demo@example.com commit -q -m "Greet"

python3 docs/demo_sessions.py "$work/agent" "$repos"
if [ "$tape" = demo ]; then
	cp "$work/agent/quiet.json" "$work/agent/listing.json"
	echo 'print(greet("Sam"))' >>"$repos/greeter/greet.py" # for the bar to count
fi

export DEMO_PROJECT=$repos/greeter
if [ "$tape" = history ]; then
	DEMO_PROJECT=$repos/shop
	cp "$work/agent/quiet.json" "$work/agent/listing.json"
	touch "$repos/shop/checkout.go" "$repos/shop/load_test.go"
	# Claude Code resumes only what is in its own folder, so it goes there for now.
	DEMO_SESSION=$(python3 -c 'import uuid; print(uuid.uuid4())')
	export DEMO_SESSION
	folder=${CLAUDE_CONFIG_DIR:-$HOME/.claude}/projects/$(printf %s "$DEMO_PROJECT" | sed 's/[^A-Za-z0-9]/-/g')
	mkdir -p "$folder"
	resumed=$folder/$DEMO_SESSION.jsonl
	python3 docs/demo_history.py "$resumed" "$DEMO_PROJECT"
fi
export PATH="$work/bin:$PATH" XDG_CONFIG_HOME="$work/config" XDG_DATA_HOME="$work/data" TMPDIR="$work/tmp"
export CLAUDE_CONFIG_DIR="$work/agent" COPILOT_HOME="$work/copilot"
for v in $(env | grep -oE '^CLAUDE_CODE_[A-Z_]*|^CLAUDECODE|^ANTHROPIC_[A-Z_]*|^TMUX[A-Z_]*'); do unset "$v"; done
unset GOLLUM_AGENT
vhs "docs/$tape.tape"

if [ "$(readlink "$claude" || true)" != "$installed" ]; then
	echo "demo: $claude now points somewhere else; it was $installed" >&2
	exit 1
fi
