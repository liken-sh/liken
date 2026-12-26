# 07, A Go client for the socket

Proposed and built on 2026-12-24. No drill has run with it.

## The problem

A program learns through `notify.sock` whether a write is safe, whether
its copy has the edits of the other nodes, and that something changed.
The protocol is one JSON object per line, but a correct program has to do
more than read lines. It connects again when the agent restarts, repeats
its request, reads its rows again after `SiteChanged`, and looks at
`overwritten` and `unnamed`. `library-operator` is the first component
that needs this, in [several
programs](../../../library-operator/plans/completed/122-the-stores-move-to-sqlite-operator.md#what-each-program-waits-for).
Its tests also need an agent that they can hold and restart.

## The contracts

**`notify/`** is the client. It imports only the standard library, so a
program that uses it links no Kubernetes client and no SQLite.

| Call | Returns nil when |
|---|---|
| `Wait` | enough durable nodes have the edits, and none of them is known to be overwritten |
| `WaitAll` | enough durable nodes have everything that the copy had |
| `CatchUp` | the copy has what was durable at the time of the question. It stays open while rows wait for a schema |
| `Ready` | the copy finished its first comparison |
| `Follow` | never: it calls a function at each change, and ends with an error |

- Every call takes a context and has no deadline of its own. When the
  context ends while the agent is away, the error also has the reason why
  the last connection failed.
- An `*Error` has the reason and the message of an answer that says no.
- An `*OverwrittenError` has the overwritten rows, and the count of the
  edits that can be lost and that the answer does not name. A program then
  reads every row that it wrote.

**`notify/notifytest/`** is a fake agent on `net.Pipe`, for tests in a
`testing/synctest` bubble. It has the state of one copy, in memory or from
a file of the test, and the limits of the real agent. As with a Unix
socket, a program can close one side of a connection and still read.

**One table of cases**, in `notifyclient_test.go` next to the agent, runs
with the fake and with a real agent in a cluster of three nodes. It is
there because the agent is in `package main`, which no other package can
import.

## Decisions

- **Overwritten edits are an error, although the edits are durable.** A
  result that a program can leave unread would hide a lost edit. The text
  of the error says that the edits are durable, so that nobody writes them
  again.
- **Each open request has a connection of its own**, although a request
  can have an `id`. The protocol cannot take a request back. On a shared
  connection, a wait whose context ended would still count against the 64
  open requests, until the client closes the connection and repeats all
  others. An error that ends a connection would end the requests of other
  callers too. With one request for each connection, the end of a call is
  the end of its connection, and a restart concerns one request. The client
  then needs no `id`, no table of open requests, and no goroutine that
  outlives a call. A connection to a Unix socket costs little. A client has
  at most 32 waits open and queues the others, because all programs of a
  node share 256 connections.
- **`SiteChanged` reaches the caller of `Wait`.** Only the program knows
  what its rows must contain. `WaitAll` takes a function that reads the
  state, and calls it again after `SiteChanged`. A program looks for its
  rows in that function. When the second read gives the site that the agent
  just refused, the program has another file open than the agent, and
  `WaitAll` ends with the error.
- **The state comes from the file.** The line `changed` also has the site
  and the counter, but the agent sends it after it noticed the commit. A
  wait for that counter could miss the last write of the program itself.
- **The client tries again after a pause while the agent is away**, from
  50 milliseconds up to a second. This is the one timer. With inotify the
  client would see the new socket before the agent listens on it, and a
  test could not run in a bubble.
- **`Follow` always reads.** The buffer of a socket keeps thousands of
  lines, so a slow program would otherwise work through old ones.

## Set aside

- **One connection with many requests, told apart by `id`.** It saves
  connections, and 32 are few enough. It can become the better form when
  the protocol can cancel a request.
- **A number of copies for each wait.** The agent always uses
  `spec.durable.copies`, so an argument would promise something that
  nothing checks.
- **A wait that reads the rows by itself.** The client would need the
  table, the key, and the values, and would still not know whether to
  write again.
- **A table of cases in an exported package.** Both agents can be reached
  from the tests of the module, so nobody else needs it.
