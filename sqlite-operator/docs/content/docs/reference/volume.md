---
title: The volume
weight: 30
toc: true
---

# The volume

A pod mounts a `Database` as an inline CSI volume. There is no
`PersistentVolume`, no claim, and no `StorageClass`.

```yaml
volumes:
  - name: progress
    csi:
      driver: sqlite.liken.sh
      readOnly: false
      volumeAttributes:
        database: progress
        waitForData: 30s
```

## The attributes

| Attribute | Default | Meaning |
|---|---|---|
| `database` | none, required | The name of a `Database` in the namespace of the pod |
| `waitForData` | no wait | How long the pod may wait for the data before it starts, as a duration such as `30s` or `5m` |

The driver refuses a volume with any other attribute, and posts the
`Event` `SQLiteVolumeRefused` on the pod.

Without `waitForData`, a pod starts as soon as the file exists with the
accepted schema. On a node that never had a copy, the file has no rows
at first, and they arrive while the program runs.

With `waitForData`, the pod waits until the copy finished its first
comparison with a durable copy that has everything itself, or with every
other copy when no other durable one exists. When the first one takes
longer than a minute, the pod waits for a second one, which brings what the
others wrote during the first. A copy that was filled once does not wait
again. When the time ends first, the kubelet tries again, and the pod then
starts while the copy still fills. The Warning `SQLiteCopyStillFilling`
on the pod says so, once. So `waitForData` shortens the time in which a
program sees too few rows, and does not exclude it. A program that must know asks with
[`ready`](/docs/reference/notify-socket/#ready).

`readOnly: true` gives the pod a read-only mount. The program then
needs a library that can open a WAL database whose files it cannot
write. SQLite's own C library can, since version 3.22. The Go library
`ncruces/go-sqlite3` cannot. Open the file with `mode=ro`, and never
with `immutable=1`, because `immutable` tells SQLite to ignore the
changes of others.

## The files

| File | What it is |
|---|---|
| `database.sqlite` | The database |
| `database.sqlite-wal` | SQLite's write-ahead log |
| `database.sqlite-shm` | The shared memory of the log |
| `notify.sock` | The [socket](/docs/reference/notify-socket/) of the agent |

A program may lock the directory, for example with `flock /data`. The
agent and the plugin do not use that lock. It works between the pods of
one node, and a pod on another node does not see it.

Mount the volume as a directory of its own, such as `mountPath: /data`,
and never with `subPath` or `subPathExpr`. SQLite finds the
log and the shared memory next to the file. With the file alone, the
program gets a log and locks of its own, which nobody else sees. Its
commits are lost with the container, and it can damage the file for every
pod of the node. So the policy `sqlite-volumes-without-subpath` refuses such
a pod, and
[Troubleshoot](/docs/guides/troubleshoot/#a-pod-does-not-start) shows where
its message is.

Every user can write the files, so the program can run as any user.
Only root can write the directory, so a program that does not run as
root cannot delete or replace a file. The driver ignores `fsGroup`. The
mount has the options `nosuid`, `nodev`, and `noexec`.

A program that uses `notify.sock` needs a
[`mountPath` of at most 95 bytes](/docs/reference/notify-socket/).

The program needs SQLite 3.24 or later. An earlier version reports
`malformed database schema` for every statement.

### Temporary files

SQLite writes temporary files for some statements, such as a write of many rows
or a large sort. The triggers of the operator make it need them more often. It
does not put them into the volume. It looks for a directory that the program can
write, such as `/var/tmp` or `/tmp`.

A container with `readOnlyRootFilesystem: true` has none of these, and a statement
can then fail with this error, although others work:

    disk I/O error

Some libraries add the number, as in `disk I/O error (6410)`. The name of this
number is `SQLITE_IOERR_GETTEMPPATH`. The disk is not at fault, and no committed edit
is lost. SQLite undoes the statement, and can undo the whole transaction with it.
So the program has to do that transaction again from the start.

Do one of these:

- Mount an `emptyDir` at `/tmp` in the container, as the example in
  [Add a database](/docs/guides/add-a-database/#mount-it-into-the-pods) does.
- Run `PRAGMA temp_store = MEMORY` on each connection of the program, right after it
  opens the file. SQLite then keeps this data in the memory of the container, so its
  memory limit has to leave room for it.

## The tables that a program may read

The file has your tables, and tables whose names start with `liken_`.
A program must not write to a `liken_` table. It may read the columns
that are listed here. Every other column and table can change in any
release.

### The state of the copy

`liken_state` has one row. While that row is missing, every write to a
replicated table fails, as
[A program gets an error from SQLite](/docs/guides/troubleshoot/#a-program-gets-an-error-from-sqlite)
explains.

| Column | Meaning |
|---|---|
| `site` | A number that identifies this copy since the node started. It changes at each boot of the node, when the file was repaired or restored, and when the agent finds a damaged row. It uses 63 bits, so read it as text in a language whose numbers are floating point, such as JavaScript. |
| `seq` | The change counter. It increases with each row that changes, whether a program on this node or another node changed it. Compare two values only when `site` is the same. |

### The changes of a table

`liken_sync_<table>` has one row for each row of the table, and one
for each deleted row.

| Column | Meaning |
|---|---|
| the columns of the primary key | The same names as in the table |
| `liken_seq` | The value of the change counter when this row last changed on this copy |
| `liken_dead` | 1 when the row is deleted |
| `liken_at` | The time of the edit that wrote the row, in milliseconds since 1970-01-01 in UTC. A time below zero means that the contents are [doubtful](/docs/guides/damaged-copy/#what-happens-to-a-damaged-row). Nobody knows then when they were written. The absolute value is [normally the time of the repair](/docs/guides/damaged-copy/#a-damaged-log) |

[Follow the changes](/docs/guides/follow-changes/) shows how to use it.

### The table of lost edits

`liken_lost` has one row for each lost edit that is recorded.
[Conflicts](/docs/concepts/conflicts/#a-lost-edit-is-recorded) explains
the records.

| Column | Meaning |
|---|---|
| `day` | The day on which the loss was first noticed, as days since 1970-01-01 in UTC |
| `reason` | `LostToLaterEdit`, `LostDamaged`, `LostSameStamp`, or `LostUnreadable` |
| `table_name` | The table of the row |
| `key` | The values of the primary key in their order, as the text that `json_array()` of SQLite gives. See below for a real number and a blob |
| `dead` | 1 when the lost edit was a deletion |
| `contents` | The other columns, as a JSON object. A column that had its default value is not in it. A blob is `{"blob": "<hexadecimal>"}`. |
| `at` | The time of the edit, in milliseconds since 1970-01-01 in UTC. A time below zero means that the contents were [doubtful](/docs/guides/damaged-copy/#what-happens-to-a-damaged-row), as in every record with the reason `LostDamaged`. Nobody knows then when they were written. The absolute value is [normally the time of the repair](/docs/guides/damaged-copy/#a-damaged-log) |
| `site`, `n` | The copy that made the edit, and its change counter at that time. With the reason `LostDamaged`, the copy that found the damage |

With the reason `LostUnreadable`, only `day`, `reason`, and `table_name` say
something, and `table_name` can be empty or damaged. `day` is the day on
which the damage was found, and `at` is the start of that day. `key` is `[]`,
`contents` is `{}`, and `dead`, `site`, and `n` are 0.

To find the records of a row, compare `key` with `json_array()` of its
key, such as `key = json_array('film-1')`. Two types need care:

- In a column with the type `REAL`, write a whole number with its decimal
  point, as in `json_array(1.0)`.
- A blob is an object with lowercase hexadecimal digits, such as
  `[{"blob":"00ff"}]`, because JSON has no blobs. Write
  `json_array(json_object('blob', lower(hex(x'00ff'))))`.
