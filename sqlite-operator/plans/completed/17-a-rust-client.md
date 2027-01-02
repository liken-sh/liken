# 17, A Rust client

Proposed and built on 2027-01-02. No drill has run with it.

## The problem

The Rust programs of `library-operator` write and read its two databases, and
need what [the Go client](07-a-go-client-for-the-socket.md) gives a Go
program. They also need what `library-operator` built around that client in
Go: a file that one connection writes and a few read, a name for the edits of
each transaction, and a write that is repeated when its rows were lost. Every
program would otherwise build that again.

## The design

`client/` is the crate `sqlite-client`. Its type `Store` is one copy.

- `write` runs a closure in one transaction and returns the site and the
  counters of its edits. `read` runs one in a transaction that only reads.
- `until_durable` waits until other nodes have a write. When the agent names
  rows of the program, or the copy got another site, it calls the program to
  write again, two times at most.
- `changes` says which of some tables have a change, whoever made it.
- `paced` is for an import. It waits after every 5,000 edits, so that the
  edits of other programs don't wait behind it.

`client/clienttest/` is for the tests of a program. It has a database file with
the tables and triggers of the operator, and a fake agent on a Unix socket.

Nothing is written twice by hand between Go and Rust. Go tests write two files,
and fail when a file is not current:

| File | Written by | Read by |
|---|---|---|
| `client/testdata/example.sql`, a whole copy as SQL | `store/storedump` | the tests of the crate |
| `client/clienttest/testdata/conversations.json`, each line of the fake agent of Go programs | `notify/notifytest` | the tests of the fake in Rust, which has to give the same lines |

`library-operator` records its two schemas the same way.

## Decisions

- **Threads, and no async.** A wait is `poll` on the socket and on an eventfd
  that says that the program stops. The programs have few waits at a time.
- **The client opens the file, and never creates one.** A file that a program
  makes at a wrong path would look like an empty database.
- **Closing leaves the log.** SQLite otherwise empties and removes the log with
  the last connection, and the agent reads it.
- **An error never has the value of a row.** It goes to a log, and a key can be
  a path or a person. It names the tables and counts.
- **No limit of 32 waits.** The Go client has one. A program in Rust that opens
  a store has a thread for each wait, so the program itself is the limit.

## Set aside

- **The Go client through a C interface.** It would bring the Go runtime into
  each Rust program, which is most of what those programs should no longer need.
- **The SQL of the triggers written in Rust for tests.** The tests would then
  check the client against a second idea of the tables.
