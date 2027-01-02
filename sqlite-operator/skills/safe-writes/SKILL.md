---
name: safe-writes
description: "Wait until a write to a replicated SQLite database is on the disks of enough nodes, through the socket notify.sock in the volume, find out whether the edit lost to one of another node, and read your own earlier writes after a pod moves to another node: the wait, catchUp, and ready requests, with complete examples in Python and Go. Use when a program must confirm a write to a user only when a failed disk cannot lose it, when a pod that moved reads old data, or when a program gets SiteChanged or no answer from notify.sock."
---

This skill is the guide at https://liken.sh/sqlite/docs/guides/safe-writes/, emitted for agents. Before the first command that reaches a cluster, run `kubectl config current-context` and confirm that it names the cluster the person means. A `liken` command that takes a deployment directory reaches that directory's cluster, whatever the context is.

# Wait until a write is safe

A commit is on the disk of one node, and the agent sends it to the
others moments later. For most data that is enough. When a program must
know that a write survives the loss of the node, it asks the agent and
waits for the answer.

The agent answers on the socket `notify.sock`, which is in the volume
next to `database.sqlite`. Each request and each answer is one line of
JSON. [`notify.sock`](https://liken.sh/sqlite/docs/reference/notify-socket/) lists all of them.

The examples use this table, and mount the volume at `/data`:

```sql
CREATE TABLE plays (
  id TEXT NOT NULL PRIMARY KEY,
  position INTEGER NOT NULL DEFAULT 0
);
```

## How a wait works

The one-row table `liken_state` has `site`, which names the copy, and
`seq`, a counter that increases with each changed row. A program reads
them in the transaction of its edits, and gives them to the agent:

1. Start the transaction with `BEGIN IMMEDIATE`, so that nobody else
   writes between the next steps.
2. Read `site` and `seq`. This `seq` is `from`.
3. Make the edits.
4. Read `seq` again. This is `through`.
5. Commit.
6. Send `wait` with the three values, and read lines until one has
   `durable` or `error`.

The answer comes when `spec.durable.copies` durable nodes have the edits
on their disks. The node of the program counts when it is a durable one
itself. When the database has only that many durable nodes, no answer comes
while one of them is down, so
[have at least one more](https://liken.sh/sqlite/docs/guides/place-the-copies/#choose-the-nodes).

## In Python

This program needs only the standard library.

```python
import json
import socket
import sqlite3
import time

VOLUME = "/data"


def ask(request, answer, seconds):
    """Send a request to the agent, and return its answer."""
    deadline = time.monotonic() + seconds
    with socket.socket(socket.AF_UNIX, socket.SOCK_STREAM) as s:
        s.settimeout(seconds)
        s.connect(f"{VOLUME}/notify.sock")
        s.sendall(json.dumps(request).encode() + b"\n")
        for line in s.makefile("rb"):
            message = json.loads(line)
            # Other lines, such as "changed", can come first.
            if answer in message or "error" in message:
                return message
            if time.monotonic() > deadline:
                raise TimeoutError("no answer from the agent in time")
    raise ConnectionError("the agent closed the connection")


def save(db, play, position, again):
    """Write a row, and return what a wait for it needs.

    When it writes again, a newer position stays, and it returns None.
    """
    db.execute("BEGIN IMMEDIATE")
    try:
        if again:
            row = db.execute("SELECT position FROM plays WHERE id = ?", (play,)).fetchone()
            if row and row[0] > position:
                db.execute("ROLLBACK")
                return None
        site, before = db.execute("SELECT site, seq FROM liken_state").fetchone()
        db.execute(
            "INSERT INTO plays (id, position) VALUES (?, ?)"
            " ON CONFLICT (id) DO UPDATE SET position = excluded.position",
            (play, position),
        )
        (after,) = db.execute("SELECT seq FROM liken_state").fetchone()
        db.execute("COMMIT")
    except BaseException:
        if db.in_transaction:
            db.execute("ROLLBACK")
        raise
    return {"site": str(site), "from": before, "through": after}


# isolation_level=None leaves BEGIN and COMMIT to this program.
db = sqlite3.connect(f"{VOLUME}/database.sqlite", timeout=10, isolation_level=None)

result = None
try:
    for again in (False, True, True):
        edit = save(db, "film-1", 90, again)
        if edit is None:
            break
        result = ask({"wait": edit}, "durable", seconds=10)
        if result.get("error", {}).get("reason") != "SiteChanged":
            break
except OSError as error:
    print(f"The write is on this node, and maybe not on others yet: {error}")
else:
    if edit is None:
        print("The row has a newer position")
    elif "error" in result:
        print(f"The agent cannot tell: {result['error']['message']}")
    elif edit["from"] == edit["through"] and (
        result["overwritten"] or result.get("unnamed") or result.get("replaced")
    ):
        print(f"The row had these contents already, and may not keep them: {result}")
    elif result["overwritten"] or result.get("unnamed"):
        print(f"Another edit may have replaced this one, read the row again: {result}")
    else:
        print("The write is durable")
```

`TimeoutError` and `ConnectionError` are both an `OSError` in Python, and
so is the error of a socket that is not there. The loop writes the row again
[when the site changed](#when-the-site-changed). Here, a position is still
wanted when the row has no newer one.

## In Go

The package `github.com/liken-sh/liken/sqlite-operator/notify` is a
client of the socket. It connects again when the agent restarts, and it
imports only the standard library. This program also uses the library
`modernc.org/sqlite`. The statements of a transaction must run on one
connection, so it takes one from the pool.

```go
package main

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"log"
	"time"

	"github.com/liken-sh/liken/sqlite-operator/notify"
	_ "modernc.org/sqlite"
)

var errNewer = errors.New("the row has a newer position")

// save writes a row, and returns what a wait for it needs. When it writes
// again, a newer position stays, and it returns errNewer.
func save(ctx context.Context, db *sql.DB, id string, position int, again bool) (e notify.Edits, err error) {
	conn, err := db.Conn(ctx)
	if err != nil {
		return e, err
	}
	defer conn.Close()
	if _, err := conn.ExecContext(ctx, "BEGIN IMMEDIATE"); err != nil {
		return e, err
	}
	// After the commit, this fails and changes nothing.
	defer conn.ExecContext(context.WithoutCancel(ctx), "ROLLBACK")
	if again {
		var found int
		err := conn.QueryRowContext(ctx, "SELECT position FROM plays WHERE id = ?", id).Scan(&found)
		if err == nil && found > position {
			return e, errNewer
		}
		if err != nil && !errors.Is(err, sql.ErrNoRows) {
			return e, err
		}
	}
	before, err := notify.ReadState(ctx, conn)
	if err != nil {
		return e, err
	}
	if _, err := conn.ExecContext(ctx,
		`INSERT INTO plays (id, position) VALUES (?, ?)
		 ON CONFLICT (id) DO UPDATE SET position = excluded.position`, id, position); err != nil {
		return e, err
	}
	after, err := notify.ReadState(ctx, conn)
	if err != nil {
		return e, err
	}
	_, err = conn.ExecContext(ctx, "COMMIT")
	return notify.Edits{Site: before.Site, From: before.Seq, Through: after.Seq}, err
}

func main() {
	db, err := sql.Open("sqlite", "file:/data/database.sqlite?_pragma=busy_timeout(10000)")
	if err != nil {
		log.Fatal(err)
	}
	agent := notify.New("/data/notify.sock")

	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	for _, again := range []bool{false, true, true} {
		var e notify.Edits
		if e, err = save(ctx, db, "film-1", 90, again); err != nil {
			log.Fatal(err)
		}
		err = agent.Wait(ctx, e)
		if refused, ok := errors.AsType[*notify.Error](err); !ok || refused.Reason != notify.SiteChanged {
			break
		}
	}
	if lost, ok := errors.AsType[*notify.OverwrittenError](err); ok {
		fmt.Println("Read the row again:", lost)
	} else if doubtful, ok := errors.AsType[*notify.DoubtfulError](err); ok {
		fmt.Println("The row had these contents already, and may not keep them:", doubtful)
	} else if refused, ok := errors.AsType[*notify.Error](err); ok {
		fmt.Println("The agent cannot tell:", refused.Message)
	} else if err != nil {
		fmt.Println("The write is on this node, and maybe not on others yet:", err)
	} else {
		fmt.Println("The write is durable")
	}
}
```

This program writes once. One that writes often should
[keep its prepared statements](https://liken.sh/sqlite/docs/guides/add-a-database/#keep-prepared-statements).

`Wait` returns an error also when the edits are durable and one of them
lost to another node, so that a program notices. `Rows` of this
`OverwrittenError` names the rows. When its `Unnamed` is over 0, more edits
can be lost than `Rows` names, and `Rows` can be empty. A `DoubtfulError`
comes only when
[the transaction changed nothing](#when-the-transaction-changed-nothing).

`WaitAll` waits for everything that the copy has, also the rows of other nodes. So
it can take longer than `Wait` after an edit. It is for a program that
wrote nothing itself, such as a backup or a hook that runs before a shutdown.
After an edit, use `Wait`, because `WaitAll` does not write again when the site
changed. When `WaitAll` returns a `DoubtfulError`, everything is durable, so a
program that wrote nothing can go on.

In Rust, the crate [`sqlite-client`](https://liken.sh/sqlite/docs/reference/notify-socket/) writes the row,
waits, and writes it again when that is needed, all in one call.

### A program that waits often

In Go, make one client and use it for the whole program. Many goroutines can share it.
It keeps at most 32 waits open at the agent, and the others wait for their turn.

In another language, also with the Rust client, do not open a connection for each edit that you wait for. When
answers are slow, the open connections add up. A copy takes at most 256 of them, from
all its programs together, and refuses the next one with
[`TooManyClients`](https://liken.sh/sqlite/docs/reference/notify-socket/#errors). The edits are in the file
then, and only the answer is missing. Do this instead:

- Keep one connection open, and send many requests on it. With an
  [`id`](https://liken.sh/sqlite/docs/reference/notify-socket/#several-requests-on-one-connection)
  in each request, the program can tell the answers apart. A connection takes at most
  64 open requests.
- Send one `wait` for several transactions, with the `from` of the first one and the
  `through` of the last one. This works only while `site` is the same in all of them.
  A `wait` for the last transaction alone does not cover the ones before it. The
  answer is about every edit of the copy in that range, also those of other programs
  on the node. Keep the range small, because
  [the answer says less about a large one](https://liken.sh/sqlite/docs/concepts/promises-and-limits/#what-a-durable-answer-does-not-say),
  and because it can [take longer during an import](#a-wait-during-an-import).

## What to do with the answer

| Result | What it means | What to do |
|---|---|---|
| `durable`, `overwritten` is empty, and there is no `unnamed` | Enough disks have the edit. | Confirm it to the user. |
| `durable`, and a row in `overwritten` | The edit lost to an edit of another node, and is in the lost edit records. | Read the row again. Then keep it, or write your edit again. |
| `durable`, and a number in `unnamed` | More edits may have lost than `overwritten` names, and it can even be empty. | Read every row of the transaction again. |
| No answer before your deadline | The write is in the file of this node, and the agent keeps sending it. | Do not write it again. Tell the user that it is saved and not confirmed, or wait longer with the same request. |
| `SiteChanged` | The agent cannot tell, because the copy is another one now. Damage that the agent finds can end an open wait with this too. | Read the row, and write it again, as [When the site changed](#when-the-site-changed) says. |

The table is for a transaction that changed something. For the other ones, see
[When the transaction changed nothing](#when-the-transaction-changed-nothing).

`overwritten` has what is known at the moment of the answer. A node that
is away can have a later edit of the same row, which wins when the node
returns. The durable answer stays true then: your edit is in the
[lost edit records](https://liken.sh/sqlite/docs/concepts/conflicts/#a-lost-edit-is-recorded).
In a few other cases, an edit lost and the answer does not say so.
[What a durable answer does not say](https://liken.sh/sqlite/docs/concepts/promises-and-limits/#what-a-durable-answer-does-not-say)
lists them.

When no wait gets an answer,
[Troubleshoot](https://liken.sh/sqlite/docs/guides/troubleshoot/#no-durable-answer-comes) has the
causes.

### A wait during an import

While a program on the node writes very many rows, the agent sends the rows of a
`wait` ahead of them. So a program that waits for its own edits normally does not
wait for the end of the import. In these cases it can:

- The program wrote one row two times in the edits that it waits for.
- Somebody replaced one of the rows before the agent sent it ahead.
- The `wait` covers more than 256 edits.
- The rows together are larger than 124 KiB. One larger row alone is no problem.
- The transaction [changed nothing](#when-the-transaction-changed-nothing), so the
  `wait` is for everything in the copy.

The answer is right in these cases too, and only comes later. So keep a transaction
small when somebody waits for its answer, and write each row once in it.

Even without these cases, an answer comes later than usual during an import. The
program waits for the write lock of SQLite, and then its rows share the way to the
other nodes with those of the import. Two things in the import help:

- Let it wait for a durable answer after each few thousand rows. Otherwise
  [it can be faster than the other nodes](https://liken.sh/sqlite/docs/concepts/promises-and-limits/#the-limits).
- [Use short transactions, with a pause between them](https://liken.sh/sqlite/docs/guides/add-a-database/#what-a-program-must-not-do).

### When the site changed

A copy gets a new `site` when its node starts, when its file was repaired or
restored, and when the agent finds
[a damaged row](https://liken.sh/sqlite/docs/guides/damaged-copy/#what-happens-to-a-damaged-row). A
program meets this when the node restarts between the commit and the answer,
or, rarely, when the agent finds damage while the program waits. The
damaged row can be one that the program never wrote. Then:

1. Start a new transaction with `BEGIN IMMEDIATE`, and read the row.
2. Decide whether the program still wants its value. When the row has another
   one, the write was lost in a power cut or through damage, or a later edit
   replaced it.
3. If the program still wants its value, write it again, **even when the row
   looks exactly as you wrote it**. Read `site` and `seq` before and after the
   write, as for every edit.
4. Commit, and send a `wait` with the new values.

The write in step 3 is necessary, because the row can have the right value and
still be [doubtful](https://liken.sh/sqlite/docs/guides/damaged-copy/#what-happens-to-a-damaged-row)
after damage. An older value from another node can then replace it. Your write
makes a normal edit of it, which wins against the older one. So do not use a
`WHERE` that skips a row with equal contents. When the row is not doubtful and
has the same contents, the write changes nothing, and `from` and `through` are
equal. Send the `wait` in that case too. Its answer can take longer, and means
something else. See
[When the transaction changed nothing](#when-the-transaction-changed-nothing).

A deletion can be doubtful too, and a `DELETE` of a row that is not there
changes nothing. To delete the row again in step 3, insert it and delete it in
the same transaction.

Do not count on the answer to this `wait` to name a normal conflict: an edit
that lost to a later one between your read and the answer. A program that must
know this reads its row once more after the answer. An edit that loses later is
in the [lost edit records](https://liken.sh/sqlite/docs/concepts/conflicts/#a-lost-edit-is-recorded).

### When the transaction changed nothing

A write of the contents that a row already has makes no edit. `from` and
`through` are equal then. The answer comes when enough disks have everything
that the copy had at that moment, also the rows that it got from other nodes.
So it covers your row whoever wrote it.

This answer can take longer than the one for your own edits. When rows of other
nodes arrived since the last comparison, the agent first compares the copy with
the durable nodes that may lack them. The answer comes also when the other nodes
write all the time. During an import that writes faster than the network can send,
it comes only after all the waiting rows have been sent. As for every `wait`, no
answer comes while too few durable nodes are in reach, so set your own deadline.

No edit of yours can have lost, so
`overwritten` and `unnamed` mean something else in this answer. They are about
all [doubtful](https://liken.sh/sqlite/docs/guides/damaged-copy/#what-happens-to-a-damaged-row) rows of
the copy, also rows that other programs wrote:

- `overwritten` names rows that are doubtful now. Look only for your own rows.
  When one is there, write it again, even when it looks right. That makes an
  edit, because the row is doubtful.
- `unnamed` is how many more rows are doubtful, and `"replaced": true` means
  that a doubtful row got the contents of another node after you read `seq`.
  Your row can be one of those. Read it once more, and write it again if you
  still want its contents. After a restart of the agent, `replaced` can be there
  with no need.

After each of these, send a new `wait`, as after every write.

When neither applies, your rows are durable, whatever other rows the answer names.
There is one exception, during a change of the schema: your row can have lost
already to a row that this node cannot take yet. See
[While a node has the older schema](https://liken.sh/sqlite/docs/guides/change-the-schema/#while-a-node-has-the-older-schema).

## Read your writes on another node

A pod that moves to another node opens another copy. That copy can lack
the last edits of the old node. To see them, the program asks its new
node to catch up before it reads:

```python
result = ask({"catchUp": {}}, "caughtUp", seconds=30)
if result.get("caughtUp"):
    row = db.execute("SELECT position FROM plays WHERE id = ?", ("film-1",)).fetchone()
```

`{"caughtUp": true}` means that this copy has every edit that was
durable when the program asked, or a later edit that replaced it. So
this works for writes that somebody waited for, as above. An edit that
nobody waited for can still be on the old node alone.

The request stays open while too many durable nodes are out of reach,
because one of them could have an edit that this copy lacks. It also stays
open while another node has rows with a table or a column that this copy
does not know yet, until the new schema arrives here. A durable copy in which
a row was [damaged](https://liken.sh/sqlite/docs/guides/damaged-copy/#what-happens-to-a-damaged-row)
does not count until it has caught up itself. So the request can take longer
when another durable node is away at that time. The program
needs a deadline, and a decision for the time after it: start with the
data that is here, or not start.

With `spec.durable.nodeSelector`, only the matching nodes count. Without
it, every node that has a copy does, and the request then needs almost
all of them. So choose the durable nodes for a database whose programs
use `catchUp`.

## Wait until a new copy has its data

`{"ready": {}}` gives an answer at once: whether this copy has
everything that a durable copy with all the data had a short time before it
became ready. A pod can use it
as its readiness probe, so that it gets no traffic on a node whose copy
is still empty. Save the function `ask` and this line in a file, and run
it in an `exec` probe:

```python
raise SystemExit(0 if ask({"ready": {}}, "ready", seconds=3).get("ready") else 1)
```

`ready` says nothing about the last edits of another node. For those,
use `catchUp`.
