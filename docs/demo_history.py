"""Writes the made-up conversation that "demo.sh history" resumes in Claude Code.

Usage: demo_history.py <session file> <repo folder>
"""

import datetime
import difflib
import json
import pathlib
import sys
import uuid

file, repo = map(pathlib.Path, sys.argv[1:])
clock = datetime.datetime.now(datetime.timezone.utc) - datetime.timedelta(minutes=64)
records = []


def add(type, **fields):
    records.append({
        "parentUuid": records[-1]["uuid"] if records else None, "isSidechain": False, "type": type,
        "uuid": str(uuid.uuid4()), "timestamp": clock.isoformat(timespec="milliseconds").replace("+00:00", "Z"),
        "userType": "external", "entrypoint": "cli", "cwd": str(repo), "sessionId": file.stem,
        "version": "2.1.358", "gitBranch": "main", **fields})


def wait(seconds):
    global clock
    clock += datetime.timedelta(seconds=seconds)


def say(block, stop="tool_use"):
    add("assistant", message={
        "id": "msg_" + uuid.uuid4().hex[:24], "type": "message", "role": "assistant", "model": "claude-haiku-4-5",
        "content": [block], "stop_reason": stop, "stop_sequence": None,
        "usage": {"input_tokens": 900, "output_tokens": 200}})


def tool(name, seconds, given, result, details=None):
    id = "toolu_" + uuid.uuid4().hex[:24]
    say({"type": "tool_use", "id": id, "name": name, "input": given})
    wait(seconds)
    add("user", message={"role": "user", "content": [
        {"tool_use_id": id, "type": "tool_result", "content": result, "is_error": False}]}, toolUseResult=details or result)


def bash(seconds, command, description, out):
    tool("Bash", seconds, {"command": command, "description": description}, out,
         {"stdout": out, "stderr": "", "interrupted": False, "isImage": False})


def read(name, text):
    numbered = "\n".join(f"{i}\t{line}" for i, line in enumerate(text.splitlines(), 1))
    lines = len(text.splitlines())
    tool("Read", 1, {"file_path": str(repo / name)}, numbered, {"type": "text", "file": {
        "filePath": str(repo / name), "content": text, "numLines": lines, "startLine": 1, "totalLines": lines}})


def edit(name, line, old, new):
    path, before, after = str(repo / name), old.splitlines(), new.splitlines()
    patch = [l for l in difflib.ndiff(before, after) if l[0] != "?"]
    tool("Edit", 2, {"file_path": path, "old_string": old, "new_string": new}, f"The file {path} has been updated.", {
        "filePath": path, "oldString": old, "newString": new, "originalFile": old, "userModified": False,
        "replaceAll": False, "structuredPatch": [{
            "oldStart": line, "oldLines": len(before), "newStart": line, "newLines": len(after),
            "lines": [l[0] + l[2:] for l in patch]}]})


def write(name, text):
    path = str(repo / name)
    tool("Write", 3, {"file_path": path, "content": text}, f"File created successfully at: {path}",
         {"type": "create", "filePath": path, "content": text, "structuredPatch": [], "originalFile": None})


class turn:
    """A prompt; what is done inside it is its steps."""

    def __init__(self, prompt, reply, pause):
        self.prompt, self.reply, self.pause = prompt, reply, pause

    def __enter__(self):
        self.began = clock
        add("user", message={"role": "user", "content": self.prompt})
        wait(4)

    def __exit__(self, *_):
        wait(6)
        say({"type": "text", "text": self.reply}, "end_turn")
        add("system", subtype="turn_duration", isMeta=False,
            durationMs=int((clock - self.began).total_seconds() * 1000))
        wait(self.pause)


POOL = '''package shop

import "database/sql"

func openDB(dsn string) (*sql.DB, error) {
	return sql.Open("pgx", dsn)
}
'''

with turn("why does checkout time out when more than 80 people use it?", """**Every request opens its own database pool**, and none of them is closed. Postgres allows 100 connections, so checkout runs out at about 80 users and the rest wait until they time out.

- `checkout.go:18` calls `openDB` inside the handler.
- `pool.go:6` sets no limit on connections.

I would open one pool at startup, share it, and cap it below what Postgres allows.""", 190):
    tool("Grep", 1, {"pattern": "openDB\\(", "output_mode": "content"}, "checkout.go:18:\tdb, err := openDB(s.dsn)\npool.go:5:func openDB(dsn string) (*sql.DB, error) {")
    read("pool.go", POOL)
    bash(21, "go test -run TestCheckoutLoad -users 100 .", "Reproduce it with 100 users",
         "--- FAIL: TestCheckoutLoad (20.41s)\n    82 of 100 finished\n    pq: sorry, too many clients already\nFAIL")

with turn("share one pool and cap it at 40", """Checkout now uses one pool, opened at startup and capped at 40 connections. The test that failed with 100 users passes.

```go
db.SetMaxOpenConns(40)
db.SetMaxIdleConns(10)
db.SetConnMaxLifetime(30 * time.Minute)
```

40 leaves room for a second copy of the service while you deploy.""", 420):
    edit("pool.go", 5, '''func openDB(dsn string) (*sql.DB, error) {
	return sql.Open("pgx", dsn)
}''', '''func openDB(dsn string) (*sql.DB, error) {
	db, err := sql.Open("pgx", dsn)
	if err != nil {
		return nil, err
	}
	db.SetMaxOpenConns(40)
	db.SetMaxIdleConns(10)
	db.SetConnMaxLifetime(30 * time.Minute)
	return db, nil
}''')
    edit("checkout.go", 16, '''func (s *server) checkout(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()
	db, err := openDB(s.dsn)
	if err != nil {
		http.Error(w, "database", http.StatusInternalServerError)
		return
	}
	order, err := placeOrder(ctx, db, r)''', '''func (s *server) checkout(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()
	order, err := placeOrder(ctx, s.db, r)''')
    bash(9, "go vet . && go test ./...", "Check and run the tests", "ok  \tshop\t8.214s")

with turn("add a load test with 200 users", """The new test sends 200 users through checkout at once, and all of them finish:

| | Before | After |
|---|---|---|
| Finished | 82 of 200 | **200 of 200** |
| Slowest 5% | 20.0 s | **310 ms** |

It is skipped with `go test -short`, as it needs a database.""", 760):
    write("load_test.go", '''package shop

import "testing"

func TestCheckout200Users(t *testing.T) {
	if testing.Short() {
		t.Skip("needs a database")
	}
	got := runUsers(t, 200)
	if got.failed > 0 {
		t.Errorf("%d of 200 failed", got.failed)
	}
	if got.p95 > time.Second {
		t.Errorf("slowest 5%% took %s", got.p95)
	}
}
''')
    bash(34, "go test -run TestCheckout200Users -v .", "Run the new load test",
         "=== RUN   TestCheckout200Users\n    200 finished, 0 failed, p95 310ms\n--- PASS: TestCheckout200Users (4.02s)\nPASS")

with turn("what do customers see if the database is down?", """A blank page, after 30 seconds. `placeOrder` waits for a connection with no limit of its own, and then the error is logged but never sent.

I would give up after 2 seconds and answer **503** with a `Retry-After` header, so the browser can try again by itself.""", 95):
    read("checkout.go", "package shop\n\nfunc placeOrder(ctx context.Context, db *sql.DB, r *http.Request) (order, error) {\n\ttx, err := db.BeginTx(ctx, nil)\n")
    bash(31, "docker compose stop db && curl -si localhost:8080/checkout", "Try checkout without the database", "HTTP/1.1 200 OK\nContent-Length: 0")

with turn("yes, do that", """Checkout now gives up after 2 seconds and says when to try again:

```
HTTP/1.1 503 Service Unavailable
Retry-After: 5
```

No order is created and no card is charged when that happens. A new test covers it.""", 600):
    edit("checkout.go", 16, '''	ctx := r.Context()
	order, err := placeOrder(ctx, s.db, r)
	if err != nil {
		log.Print(err)
		return
	}''', '''	ctx, cancel := context.WithTimeout(r.Context(), 2*time.Second)
	defer cancel()
	order, err := placeOrder(ctx, s.db, r)
	if err != nil {
		log.Print(err)
		w.Header().Set("Retry-After", "5")
		http.Error(w, "try again shortly", http.StatusServiceUnavailable)
		return
	}''')
    bash(12, "go test ./...", "Run all the tests", "ok  \tshop\t11.630s")

with turn("write a short summary for the pull request", """**Keep checkout working under load**

- Share one database pool, capped at 40 connections, instead of opening one per request.
- Answer 503 with `Retry-After` within 2 seconds when the database is down.
- Add a load test: 200 users at once, slowest 5% in 310 ms.""", 0):
    bash(1, "git diff --stat", "See what has changed", " checkout.go  | 13 +++++++------\n load_test.go | 16 ++++++++++++++++\n pool.go      | 10 +++++++++-\n 3 files changed, 32 insertions(+), 7 deletions(-)")

records.append({"type": "ai-title", "aiTitle": "checkout-timeouts", "sessionId": file.stem})
file.write_text("".join(json.dumps(r) + "\n" for r in records))
