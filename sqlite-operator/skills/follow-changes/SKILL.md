---
name: follow-changes
description: "Get told when rows of a replicated SQLite database change, on this node or on another one, and read only the changed rows: subscribe to notify.sock, keep a cursor over liken_seq, handle deleted rows, a new site, and a restart of the agent, with a complete Python example. Use when a program should update a screen, a cache, or a search index when another node writes, or when a program polls the database for new rows."
---

This skill is the guide at https://liken.sh/sqlite/docs/guides/follow-changes/, emitted for agents. Before the first command that reaches a cluster, run `kubectl config current-context` and confirm that it names the cluster the person means. A `liken` command that takes a deployment directory reaches that directory's cluster, whatever the context is.

# Follow the changes

A program often keeps something that depends on the rows: a page in a
browser, a cache, or a search index. It should change when a row
changes, also when a program on another node made the edit. The agent
tells every connection to `notify.sock` that the database changed, and
two tables say which rows. So the program needs no timer.

## How it works

The agent sends a line when a program connects, and after each change:

    {"changed": 57, "site": "5077331094372291473"}

The table `liken_sync_<table>` has the change counter of each row in the
column `liken_seq`. The program remembers the counter up to which it has
read everything, its cursor, and reads the rows with a greater one. A
deleted row has `liken_dead = 1`, and it is no longer in the table
itself.

The counter belongs to one copy. When `site` is another one than before,
the program forgets its cursor and reads everything again.

## An example

This program keeps the table `plays` from
[Wait until a write is safe](https://liken.sh/sqlite/docs/guides/safe-writes/) in a Python
dictionary, and prints each change.

```python
import json
import socket
import sqlite3
import time

VOLUME = "/data"

db = sqlite3.connect(f"{VOLUME}/database.sqlite", timeout=10, isolation_level=None)
plays = {}
site, cursor = None, 0


def read_changes():
    """Bring plays up to date with the file."""
    global site, cursor
    # One transaction reads one state of the file, so that the new cursor
    # belongs to exactly these rows.
    db.execute("BEGIN")
    try:
        now_site, now = db.execute("SELECT site, seq FROM liken_state").fetchone()
        if now_site != site:
            plays.clear()
            site, cursor = now_site, 0
        rows = db.execute(
            "SELECT s.id, s.liken_dead, p.position"
            " FROM liken_sync_plays AS s LEFT JOIN plays AS p ON p.id = s.id"
            " WHERE s.liken_seq > ? ORDER BY s.liken_seq",
            (cursor,),
        ).fetchall()
    finally:
        db.execute("COMMIT")
    for play, dead, position in rows:
        if dead:
            plays.pop(play, None)
            print(f"{play} was deleted", flush=True)
        else:
            plays[play] = position
            print(f"{play} is at {position}", flush=True)
    cursor = now


while True:
    try:
        with socket.socket(socket.AF_UNIX, socket.SOCK_STREAM) as s:
            s.connect(f"{VOLUME}/notify.sock")
            for line in s.makefile("rb"):
                if "changed" in json.loads(line):
                    read_changes()
    except OSError as error:
        print(f"The agent is away: {error}", flush=True)
    # The agent restarts during an upgrade. Connect again, and the first
    # line reads what changed in the meantime.
    time.sleep(1)
```

## The rules

- **Read the rows and the new cursor in one transaction.** Take the
  cursor from `liken_state` in that transaction, and not from the line
  of the socket. Rows that arrive between two transactions would
  otherwise be missed or read twice.
- **Expect to miss lines.** A program that is slow gets only the newest
  one. The cursor finds everything in between.
- **Expect only the last state of a row.** When a row changes three
  times before you read it, you see it once.
- **Do not rely on the order in which another node wrote its rows.** A new row of
  that node can be here before its older ones. So when you find one row, do not
  conclude that the rows before it have arrived. When a row needs another one, check
  that the other one is there, and look again after the next line. The cursor misses
  nothing, because each row gets its `liken_seq` when it arrives on this node.
- **Your own writes are in there too.** The counter does not say who
  made a change.
- **Keep the reads short.** An open read transaction lets the log of the
  database grow.
- **Save `site` with the cursor** when you store the cursor, for example
  next to a search index. After each restart of the node, `site` is
  another one, and the program reads everything once.

The agent keeps an index on `liken_seq`, so a query for the rows after a
cursor is fast also in a large table.
