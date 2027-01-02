---
title: notify.sock
weight: 40
toc: true
---

# `notify.sock`

The volume of a `Database` contains the Unix socket `notify.sock`, next
to `database.sqlite`. Through it, a program asks the agent of its node
about the copy, and learns when the copy changes. The socket is a
stream socket, and any user in the pod can connect to it.

The `mountPath` of the volume can have at most 95 bytes in a container
that uses the socket. Linux limits the path of a Unix socket to 107
bytes, and `/notify.sock` takes 12 of them. With a longer path, the
connection fails with an error such as `invalid argument` or `AF_UNIX
path too long`. The database file has no such limit.

Each message is one JSON object on one line, in both directions. The
agent also sends `changed` on every connection, between the answers, so a
program skips the lines that it does not need.

[Wait until a write is safe](/docs/guides/safe-writes/) and
[Follow the changes](/docs/guides/follow-changes/) have programs that
use the socket.

A Go program can use the package
`github.com/liken-sh/liken/sqlite-operator/notify`, which speaks this
protocol, connects again after a restart of the agent, and imports only
the standard library. The package `notify/notifytest` has a fake agent for
the tests of such a program.

A Rust program can link the crate `sqlite-client` in
[`sqlite-operator/client`](https://github.com/liken-sh/liken/tree/main/sqlite-operator/client).
It also opens the database file, and it writes the rows again that lost to
an edit of another node. The crate `sqlite-clienttest` beside it has a fake
agent and a database file for tests. Neither is on crates.io, so link them
with `git` or `path` in `Cargo.toml`.

## Several requests on one connection

A connection can have several requests open at once, and their answers
can come in another order. To tell them apart, give a request an `id`,
which is a string of at most 64 bytes:

    {"id": "save-17", "wait": {"site": "5077331094372291473", "from": 41, "through": 42}}

The answer has the same `id`, also when it is an error:

    {"id": "save-17", "durable": 42, "overwritten": []}

The agent does not check that an `id` is used only once. The line
`changed`, the error `TooManyClients`, and an error about a line that the
agent cannot read have no `id`.

## `wait`

    {"wait": {"site": "5077331094372291473", "from": 41, "through": 42}}

The agent answers when `spec.durable.copies` durable nodes have the
edits of this copy with a counter over `from` and up to `through`:

    {"durable": 42, "overwritten": []}

Read `site` and `seq` from
[`liken_state`](/docs/reference/volume/#the-state-of-the-copy) in the
transaction that makes the edits. `from` is `seq` before the first
edit, and `through` is `seq` after the last one. `site` is a string,
and the two counters are numbers.

- `durable` is the value of `through`.
- `overwritten` lists the rows whose edit lost to an edit of another
  node. Each is written as `{"table": "plays", "key": ["film-1"]}`. The list has what is
  known at the time of the answer. The values of a key are strings, and
  a blob is in hexadecimal. It can also have a row that did not lose. See
  [What a durable answer does not say](/docs/concepts/promises-and-limits/#what-a-durable-answer-does-not-say).
- `"unnamed": 12` means that the list is not complete, and that 12 more
  edits may have been overwritten. Read every row of the edits again. It is
  there when the list would be longer than 16 KiB, when very many edits
  lost before the program asked, or when a lost edit record is damaged. A
  record with the reason `LostUnreadable` counts too, because it can be about
  one of the edits. So does an edit whose row disappeared from the disk of this
  node after the program asked.

When `from` and `through` are equal, the agent waits until enough durable nodes
have everything that this copy had at that counter, also the rows of other nodes.
It can have to compare the copy with them first, so the answer can take longer. No
edit can have lost then. The answer tells about the rows that are
[doubtful](/docs/guides/damaged-copy/#what-happens-to-a-damaged-row) after
damage. `overwritten` lists those of the whole copy, and `unnamed` is how many
more there are. `"replaced": true` means that one of them got the contents of
another node after the program read `seq`. It is left out when it is false, and
is never in the answer to another `wait`. See
[When the transaction changed nothing](/docs/guides/safe-writes/#when-the-transaction-changed-nothing).

The agent sets no deadline. While too few durable nodes are in reach,
no answer comes. The number of nodes is `spec.durable.copies` also when
fewer nodes match, so the program sets its own deadline.

## `catchUp`

    {"catchUp": {}}

The agent answers when this copy has every edit that was durable when
the program asked, or a later edit that replaced it:

    {"caughtUp": true}

When rows of another node have a table or a column that this copy does
not know yet, the answer comes after the new schema is here.

The agent sets no deadline here either. When the request waits longer
than 10 seconds, the condition `CaughtUp` of the `DatabaseCopy` is `False`
and names the nodes. Its reason is `WaitingForDurableCopies` when they are
not connected, `Comparing` when they are and the comparison still runs, or
`WaitingForSchema` when their rows need another schema here.

## `ready`

    {"ready": {}}

The agent answers at once whether the copy has everything that a durable
copy with all the data had a short time before it became ready:

    {"ready": true}
    {"ready": false, "reason": "Filling", "message": "..."}

The reasons are those of the condition `Ready` of a `DatabaseCopy`,
which [Troubleshoot](/docs/guides/troubleshoot/#a-copy-is-not-ready)
lists.

    {"ready": {"caughtUp": true}}

This asks for more: the copy must also have caught up once with the other durable
copies since its file was opened, was filled again, or lost something. Otherwise
the answer is `false` with the reason `NotCaughtUp`, and the message names the
nodes that the copy waits for. The keepers use this request as their readiness
probe. A program that can start with older rows does not need it.

## `seal`

    {"seal": {}}

The agent adds a checksum to each row about a second after its edit. This
request asks it to add the missing ones now. Use it before you copy the
file, so that somebody can later find damage in each row of the copy. The
agent answers at once whether every row has its checksum:

    {"sealed": true}
    {"sealed": false}

`false` means that another program had the write lock, or that new edits
came. Ask again after a moment. A program that wants to know whether its
write is safe does not need this request, but [`wait`](#wait).

## `changed`

    {"changed": 57, "site": "5077331094372291473"}

The agent sends this line when a program connects, and after each
change of the copy, whether a program on this node or another node made
it. `changed` is `seq` of `liken_state`. A program that reads slowly
gets only the latest one. When `site` is another one than before, the
counters do not compare, and the program reads everything again.

## Errors

    {"error": {"reason": "SiteChanged", "message": "...", "through": 42}}

`through` is there when the error answers a `wait`.

| Reason | Cause and what to do |
|---|---|
| `SiteChanged` | The copy got another `site` after the edits, for example because the node restarted, or because the agent found damage. This can also end a `wait` that is open. The counters can now name other edits. [Read the row, and write it again](/docs/guides/safe-writes/#when-the-site-changed) when the program still wants its value, even when the row looks right. |
| `InvalidRequest` | The request is not one of those above, or its values are wrong. The message says which. After a request that is not valid JSON, is unknown, or is longer than 16 KiB, the agent closes the connection. |
| `TooManyRequests` | The connection has more than 64 open requests. The agent closes it. |
| `TooManyClients` | The copy has 256 connections already. The agent closes this one. |

## When the connection ends

The connection ends when the agent restarts, for example during an
upgrade. The database stays usable meanwhile. Connect again, and send
the requests that had no answer again. A repeated request does no harm.

A program can close its side of the connection for writing after its last
request, and still gets the answers. The agent does not close the
connection after an answer. So read until the answer that you want, and
then close the connection. A tool that reads until the connection ends
waits forever. When the program closes the connection, the agent drops
its open requests.
