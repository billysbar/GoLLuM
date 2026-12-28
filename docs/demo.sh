#!/usr/bin/env bash
# Records docs/demo.gif. Needs vhs, tmux, python3 and a signed-in Claude Code.
# Search uses made-up sessions in a throwaway archive. "Run again" is a real
# session in an empty folder, so it uses a little quota. Look through the result
# before publishing it: the agent's own window is in the picture.
set -euo pipefail
cd "$(dirname "$0")/.."

project=$HOME/gollum-demo
mkdir "$project" # fails rather than touching a folder that exists
work=$(mktemp -d)
trap 'rm -rf "$work" "$project"' EXIT
mkdir -p "$work/bin" "$work/config/gollum" "$work/agent/projects/shop"

go build -o "$work/bin/gollum" .

# Keeps the real sessions out of the demo archive, and the history open: the tape
# waits for text in it.
echo '{"archive": false, "split": true}' >"$work/config/gollum/config.json"

# vhs cannot press F2, so Alt-H does the same in the recording.
cat >"$work/bin/tmux" <<SH
#!/bin/sh
[ "\$1 \$3" = "-S -f" ] && echo 'bind -n M-h select-pane -t :.+' >>"\$4"
exec "$(command -v tmux)" "\$@"
SH

# Only GoLLuM may see the demo folders. Claude Code installs itself under
# XDG_DATA_HOME, so it would move there and be deleted with the folder.
claude=$(command -v claude)
installed=$(readlink "$claude" || true)
{
	echo '#!/bin/sh'
	for v in XDG_CONFIG_HOME XDG_DATA_HOME; do
		if [ -n "${!v:-}" ]; then printf 'export %s=%q\n' "$v" "${!v}"; else echo "unset $v"; fi
	done
	echo 'export DISABLE_AUTOUPDATER=1'
	printf 'exec %q "$@"\n' "$claude"
} >"$work/bin/claude"
chmod +x "$work/bin/tmux" "$work/bin/claude"

cat >"$project/greet.py" <<'PY'
def greet(name):
    return f"Hello, {name}!"
PY
cat >"$project/tests.py" <<'PY'
import unittest
from greet import greet


class TestGreet(unittest.TestCase):
    def test_name(self):
        self.assertEqual(greet("Sam"), "Hello, Sam!")

    def test_empty(self):
        self.assertEqual(greet(""), "Hello, !")


unittest.main()
PY

python3 - "$work/agent/projects/shop" <<'PY'
import json, sys

sessions = [
    ("/work/shop", "2026-11-03", [
        ("why does checkout time out under load?",
         "Every request opens its own database connection, so the pool runs dry at "
         "about 80 users.\n\nShare one pool and cap it:\n\n```go\ndb.SetMaxOpenConns(40)\n```"),
        ("add a test for it", "Added `TestCheckoutUnderLoad`, which runs 200 checkouts at once. It passes."),
    ]),
    ("/work/shop", "2026-11-12", [
        ("add retry to the payment client",
         "The client now retries three times, waiting longer each time. It only retries "
         "requests with an idempotency key, so nobody is charged twice."),
        ("write the changelog entry", "Added under **Unreleased**: payment requests are retried."),
    ]),
    ("/work/blog", "2026-11-20", [
        ("make the archive page load faster", "It now loads 20 posts at a time instead of all 900."),
    ]),
    ("/work/api", "2026-12-01", [
        ("explain the rate limiter", "It is a token bucket: 100 requests a minute, refilled steadily."),
        ("return 429 with a Retry-After header", "Done. Clients are told how many seconds to wait."),
    ]),
]
for n, (cwd, day, turns) in enumerate(sessions):
    with open(f"{sys.argv[1]}/{n}.jsonl", "w") as f:
        for i, (prompt, reply) in enumerate(turns):
            at = f"{day}T10:{i * 5:02}"
            for r in (
                {"type": "user", "cwd": cwd, "timestamp": at + ":00Z", "message": {"content": prompt}},
                {"type": "assistant", "timestamp": at + ":40Z", "message": {"content": [{"type": "text", "text": reply}]}},
                {"type": "system", "subtype": "turn_duration", "durationMs": 40000},
            ):
                f.write(json.dumps(r) + "\n")
PY

export DEMO_WORK=$work DEMO_PROJECT=$project
export PATH="$work/bin:$PATH" XDG_CONFIG_HOME="$work/config" XDG_DATA_HOME="$work/data"
unset GOLLUM_AGENT
vhs docs/demo.tape

if [ "$(readlink "$claude" || true)" != "$installed" ]; then
	echo "demo: $claude now points somewhere else; it was $installed" >&2
	exit 1
fi
