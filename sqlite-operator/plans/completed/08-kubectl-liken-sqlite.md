# 08, `kubectl liken sqlite`

Proposed and built on 2026-12-24.

No cluster has run it yet. The drill on the lab fleet, the last item of
[How it will be proved](#how-it-will-be-proved), is open.

## The problem

`kubectl get databases,databasecopies` shows the state of a `Database`,
but three tasks need the file itself, and plain `kubectl` cannot reach it:

- read some rows, to see what a program wrote or what a node has
- take a backup to a workstation
- read the lost edits, which `lostEdits` only counts

Today a person writes a pod with the volume and a SQLite program for each.
The images of most programs have no `sqlite3`, and ours has no shell.

## The design

A plugin, `kubectl-liken-sqlite`, that follows the convention of
[root plan 67](../../../plans/completed/67-kubectl-liken-plugins.md) and
ships as the image `sqlite-operator-cli`.

| Verb | What it does |
|---|---|
| `query <database> [SQL]` | Runs one read-only statement on one copy and prints the rows. Without the SQL argument, reads it from the standard input. `-o table\|json\|csv` |
| `backup <database>` | Writes a complete SQLite file to the standard output, or to `-f`. Catches up first |
| `lost <database>` | Prints the lost edits of every copy that it can reach: when, the table, the key, the node that wrote it, and the contents. `-o table\|json` |

`-n`, `--context`, and `--kubeconfig` are those of `kubectl`. `--node`
chooses the copy of one node.

### Where it runs

The plugin starts the subcommand `read` of the operator's own binary with
`pods/exec`, and the SQL and the rows go through that stream. So there is
no new port, and Kubernetes checks who may do it. The stream is a
WebSocket, which every API server that can run the operator has, so there
is no fallback to SPDY.

The request is one line of JSON on the standard input. The arguments of an
exec would be in the audit log of the API server. The input stays open
until the answer ended, and its end tells the subcommand that the plugin is
gone. The subcommand then ends within a second, also when a write to its
output does not return, because an open read keeps the log from becoming
shorter.

An exec whose connection breaks can end without an error. So each answer
ends with a line of its own, and an answer without it has failed.

- **On a node with a keeper, in the keeper's pod.** It is in the
  `Database`'s namespace, and runs without privileges. A person who may exec into the pods of a namespace can
  already read that namespace's data. This is the default, on any keeper
  that is ready.
- **On another node, in the agent's pod.** Only `--node` chooses this,
  because the agent runs as root in the operator's namespace. It lets an
  administrator compare the copy of a node with the others. When Kubernetes
  refuses it, the error names the permission.

`lost` reads every keeper, since a lost edit can be recorded on one
copy and still be on its way to the others. It says which copies it did not
read.

### What each verb promises

- **`query` cannot write.** Only the connection protects the file, in both
  pods. The file is open read-only, so the kernel refuses a write for root
  too. An authorizer refuses everything but reads, such as `ATTACH`, and
  SQLite has to call the statement read-only, which `VACUUM INTO` is not.
  The first proposal counted on a read-only mount in the keeper. That mount
  can write, and has to, because `ncruces/go-sqlite3` cannot open a file with
  a write-ahead log on a read-only mount. `query` reads what this copy has now. `--catch-up` asks for
  every edit that was durable at the time of the request first.
- **`backup` is one transaction of one copy.** It reads the pages of the
  file inside one read transaction, in order, so it needs no space on the
  node. While it runs, the log of that copy grows, so the plugin prints the
  size and the progress on the standard error. It fails, and leaves no file
  at the name that `-f` gives, when the stream ends early or the check of
  the whole result fails. The whole result has a checksum in every case.
  With `-f`, the plugin also runs `PRAGMA integrity_check` on the file before
  it gets its name. What goes to the standard output has left the plugin
  already, so it has only the checksum and the exit status. If it cannot catch up in time, it fails too,
  unless `--catch-up=false` is given.
- **A value keeps its type.** JSON writes a blob as `{"blob":"00ff"}`, as
  the lost edits do, and an integer above 2^53 without a loss.

### Two implementations of SQLite

`backup` reads the pages from the virtual table `sqlite_dbpage`, which
`ncruces/go-sqlite3` does not have. The backup API and `VACUUM INTO` write
the first page last, so they cannot fill a stream in order. `backup`
therefore uses `modernc.org/sqlite`, and everything else in the image uses
ncruces.

This makes the stripped binary for `linux/amd64` 4.2 MB larger: 54,337,696
bytes, and 50,127,008 without the subcommand, measured on 2026-12-24. All
but 41 kB of that is `modernc.org/sqlite`. The resident memory of a keeper
went from 29.6 to 30.7 MB, because its process loads the package. We accept
this for a backup that needs no space on the node, and programs already read
these files with other builds of SQLite.

- Only `reads/pod/backup.go` imports the library, and only `read.go` imports
  that package, so the processes that run all the time never open a
  connection with it. A test checks both.
- Both libraries take the same locks. In a test, a backup waits in its
  middle while an agent merges and tries more than once to empty the log.
  The log stays, the agent goes on, the backup has one moment, and the agent
  empties the log afterwards.
  The directory of the copy is read-only for that test. On 2026-12-24 it
  also passed by hand with the backup in a container whose mount of the
  copies was read-only. `query` cannot open the file there, so the
  mount of a keeper stays writable.

The backup has 1 in place of 2 in the bytes 18 and 19 of its header, as
after `PRAGMA journal_mode = DELETE`. With a 2, SQLite cannot open it in a
directory that it cannot write, such as a read-only mount of the backups.

The statement and its values appear in no log and no `Event`, because they
can be private.

## Set aside

- **Writing with `query`.** A person with a wrong `UPDATE` would change
  every node at once. A program can write, and so can a pod that mounts the
  volume.
- **A `status` verb.** The printer columns and the conditions have it.
- **An HTTP API on the agent.** It would need its own certificates and its
  own rules for who may read what. `pods/exec` has both.
- **`VACUUM INTO` for the backup.** It needs as much space again on the
  node as the data has. The guide for a `CronJob` keeps it, because there
  the space is the volume of the backup.
- **An ephemeral container with `sqlite3`.** It cannot mount a volume that
  the pod does not mount in the same way, and it stays in the pod.

## How it will be proved

- Real files: each type of value in each format; a `query` that tries to
  write in every way that SQLite has; a backup during constant writes, which
  passes `PRAGMA integrity_check` and has the rows of exactly one moment; a
  stream cut at each quarter of a backup.
- `kubernetes/apiservertest` for the choice of the pod, no ready keeper,
  and a refused exec.
- The manual test, which runs the examples of the guides.
- On the lab fleet: each verb through a real `pods/exec`, and a backup of a
  large `Database` that is restored into a new one.
