"""Writes the made-up sessions that docs/demo.sh shows.

Usage: demo_sessions.py <agent folder> <folder with the repos>

The open ones are listed in <agent folder>/listing.json, in the form that
"claude agents --json" prints. waiting.json is the same, and in quiet.json none of
them needs an answer yet.
"""

import datetime
import json
import pathlib
import sys

agent, repos = map(pathlib.Path, sys.argv[1:])
now = datetime.datetime.now(datetime.timezone.utc)


def at(minutes_ago):
    return (now - datetime.timedelta(minutes=minutes_ago)).isoformat().replace("+00:00", "Z")


def session(name, repo, title, turns, recap=None, pending=None):
    """turns are (minutes ago, prompt, reply); no reply means it is still working."""
    folder = agent / "projects" / repo
    folder.mkdir(parents=True, exist_ok=True)
    cwd, records = str(repos / repo), [{"type": "ai-title", "aiTitle": title}]
    for ago, prompt, reply in turns:
        records.append({"type": "user", "cwd": cwd, "timestamp": at(ago), "message": {"content": prompt}})
        if reply:
            records.append({"type": "assistant", "timestamp": at(ago - 0.6), "message": {"content": [{"type": "text", "text": reply}]}})
        if reply and not pending:
            records.append({"type": "system", "subtype": "turn_duration", "durationMs": 36000})
    if pending:
        records.append({"type": "assistant", "timestamp": at(turns[-1][0] - 0.7), "message": {"content": [
            {"type": "tool_use", "id": "x", "name": "Bash", "input": {"command": pending}}]}})
    if recap:
        records.append({"type": "system", "subtype": "away_summary", "timestamp": at(recap[0]), "content": recap[1]})
    (folder / f"{name}.jsonl").write_text("".join(json.dumps(r) + "\n" for r in records))


session("retry", "api", "payment-retry", [
    (41, "add retry to the payment client",
     "The client now retries three times, waiting longer each time. It only retries requests with an "
     "idempotency key, so nobody is charged twice."),
    (4, "publish it", "The tests pass and the version is bumped to 2.4.0. Ready to publish."),
], recap=(2, "The goal is to retry failed payments without charging anyone twice. The client is done and "
             "tested, and 2.4.0 is ready. Next, approve the publish."), pending="npm publish")
session("load", "shop", "checkout-load-test", [
    (190, "why does checkout time out under load?",
     "Every request opens its own database connection, so the pool runs dry at about 80 users.\n\n"
     "Share one pool and cap it:\n\n```go\ndb.SetMaxOpenConns(40)\n```"),
    (1, "add a test for it", None),
], recap=(150, "The goal is a checkout that survives 200 users at once. The cause was one database "
               "connection per request. Next, add a load test for the shared pool."))
session("plan", "site", "launch-plan", [
    (66, "draft the launch plan", "The plan is in `launch.md`: a private beta, then the blog post on the 14th."),
], recap=(60, "The goal is a launch plan for the new site. The draft is done. Next, decide who gets the private beta."))
session("limits", "api", "rate-limiter", [
    (1500, "return 429 with a Retry-After header", "Done. Clients are told how many seconds to wait."),
], recap=(1490, "The goal was a kinder rate limiter. It is finished and merged."))

listing = [
    {"pid": 1, "cwd": str(repos / repo), "kind": "interactive", "startedAt": int(now.timestamp() * 1000),
     "sessionId": name, "name": title, "status": status, "waitingFor": waiting}
    for name, repo, title, status, waiting in [
        ("retry", "api", "payment-retry", "waiting", "permission prompt"),
        ("load", "shop", "checkout-load-test", "busy", ""),
        ("plan", "site", "launch-plan", "idle", ""),
    ]
]
for file in "listing.json", "waiting.json":
    (agent / file).write_text(json.dumps(listing))
listing[0].update(status="busy", waitingFor="")
(agent / "quiet.json").write_text(json.dumps(listing))
