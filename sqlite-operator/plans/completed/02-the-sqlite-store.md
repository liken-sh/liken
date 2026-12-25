# 02, The SQLite store

Proposed and built on 2026-12-24. No drill on a cluster has run.

`store/` keeps one copy of a database in an ordinary SQLite file, and
implements `replica.Store` on it. Programs write the same file through
their own SQLite library. This plan has the contracts of the package,
the reasons for its decisions, and what was measured.
[The design](../00-design.md) explains how the parts work together.

## The problem

The replication logic needs a version for every change that any
program makes, from any language, with no help from the program. It
also needs to know when a program committed, what is on the disk, and
whether the file is older than what this copy already sent. Several
processes have the file open, and any of them can be killed at any
time.

## Contracts

### The schema

`ReadSchema` runs the text in an empty in-memory database and reads the
tables back from SQLite. An error names the table and the column, and
says what to write instead. An authorizer refuses every statement that
is not `CREATE TABLE` or `CREATE INDEX`. The text has a limit of 128
KiB, 128 MiB of memory, and 10 seconds.

`Compare` returns the statements that change one schema into another,
or an error that says what changed and why two nodes could not agree
on it. It needs no copy of the data, so the operator can call it.

`Store.Apply` runs those statements and makes every trigger again, in
one transaction. A program sees the old schema with its triggers or the
new one with its triggers.

The file records the text of its schema. These rules are for a new text.
A release with stricter rules keeps the schema that a file already has,
because programs use it.

### The triggers

A trigger gives a row the version that `replica.Next` returns for the
same edit. The statement of the program fails when the new row has more
than `MaxRowBytes`, 1 MiB, of text and blobs. `INSERT OR IGNORE` fails
too, because `RAISE(ABORT)` does not follow the conflict rule of the
statement.

A program needs SQLite 3.24 or later, because the triggers use an
upsert. An earlier version cannot read the schema of the file, so every
statement fails, and it can neither read nor write a row.

### The file

`Open` returns after these are true, and no program may have access to
the directory before:

- The directory has the mode 0755 and belongs to the agent. The
  database, the log, and its shared memory exist with the mode 0666.
  Programs write the three files and cannot make or delete one.
- The copy has a new site when the boot ID or the inode is another
  one, or when the counter is lower than the one in `/run`. `Recorded`
  reads and writes that counter.
- The file passed `quick_check`, if the copy got a new site or needed a
  repair in place.
- No row has a higher number than the counter. The counter would give
  such a number a second time.
- SQLite reads the recorded text of the schema.

A file that another program made, or that has another format, gives
`ErrFormat`. A damaged one gives `ErrDamaged`. `Refill` then fills it
from another copy, in place.

A refill of a healthy file can lose edits that no peer has. So every
other error, such as a full disk or a text that only the rules above
refuse, is not `ErrDamaged`. When the disk fails to read a page during the
check, the check proves nothing, and `Open` returns the error of the disk. A merge can also make a row that a `CHECK`
refuses, and no check calls that damage.

A program can keep tables of its own in the file. When one of them needs a
collation that only the program has, SQLite cannot check it, and the check
covers the other tables one by one.

### Nothing but regular files

Root in a container can put anything into the directory of its copy, and
swap it at any time. It can damage its own copy, and must not reach another
one through the agent. So the agent never follows a link there, and never
waits for a pipe:

- SQLite opens the database through a small file system of this package. It
  resolves links in the path of the directory only, and compares the inode of
  the open file with the one that the store expects, before SQLite reads it.
- `Look` gives the inode and the sizes without opening a file. `OpenToRead`
  gives a connection that refuses to write.
- Another SQLite library, such as `modernc.org/sqlite`, resolves every link
  and has no way to refuse one. `Hold` opens the three files first, and
  `Verify` then compares what the process has open. A program must not use
  what it read before that.

Anything else in the place of a file gives `ErrNotRegular`.

### A quiet copy

A connection of SQLite in Go has at least 1 MiB of its own, and gives nothing
back before its end. `Rest` closes the two connections of a copy, and the next
call opens them again. A watch goes on.

While the store has no connection, it keeps the two read locks that an idle
connection has. Without the one on the database, the last program that closes
deletes the log. Without the one on the shared memory, the next program
starts it again while the store reads it.

### Tables of the agent that contradict each other

A program can write to the tables of the agent, and damage can hide a row
from an index. SQLite then reads the file without an error, so a
contradiction is no proof of damage, and a refill could lose edits that no
peer has. `Open` builds the indexes of the shadow tables again and checks the
whole file. When the check finds nothing, `Open` repairs the file in place
and keeps every row:

| What is wrong | The repair |
| --- | --- |
| The index of the counter hides an edit | The new index has it, and nothing else changes. |
| The counter went back or is lower than that of a row, the edits do not add up, or the row of `liken_state` is missing | The counter goes above every row. The rows with no checksum get new numbers, because two edits could have used one. The copy gets a new site, `whole` becomes 0, and all rows count as unsent. |
| SQLite cannot read the recorded schema | The definitions of the tables become the recorded schema. With no accepted schema to compare it with, the triggers have to fit the tables too, because a program could have altered a table. |
| The recorded schema is not that of the tables, and the accepted one is | The accepted schema is recorded. |

When this happens while the agent runs, the store returns an error that is
not `ErrDamaged`. The agent then opens the store again, which repairs it.
Until then, a trigger refuses each write while the row of `liken_state` is
missing, because the write would have no version.

### Every edit is counted

An answer that an edit is durable rests on a complete read of the changes.
That read uses the index of the counter, and a damaged page could hide an
edit from it. So the triggers count the edits a second time:

- `liken_state.stamps` rises with `seq`. When a program sets `seq` back, the
  two never agree again, whatever it commits after that.
- `liken_edits` of a row is the number of its edits since the counter passed
  `sealed_through`. It is also in the index of the counter.
- `liken_state.sealed_edits` is the number of edits that are not in those
  counts any more.

At the end of a complete read, the `liken_edits` that the index has after
`sealed_through` must add up to `stamps - sealed_edits`. A merge counts in
the same way, and a move of `sealed_through` reads only the rows that it
passes. Rows before `sealed_through` do not need this, because a comparison
finds them without that index.

A stream that is behind `sealed_through` can still miss a row that damage
hides in that time, which lasts until the stream has caught up, and at most
until the daily check of the indexes.

### Too little memory

A damaged index can make SQLite ask for hundreds of megabytes, and so
can a statement on a healthy file. The driver then panics. The store
recovers, closes the connection, and returns `ErrMemory` from then on.
It then checks the whole file once, with a connection of its own that
can use 64 MiB. It holds no lock of the store meanwhile. The error is
also `ErrDamaged` only when that check finds damage. When the check does
not end, for example because it needs more memory too, the error says
that nobody knows whether the file is damaged. Unless the error is
`ErrDamaged`, the agent opens the store again after a pause.

### Temporary files

SQLite writes temporary files: the old pages of a statement that can still fail, and rows
that it sorts. The container of the agent has a read-only root and no `/tmp`, so SQLite
gave `disk I/O error`. An index over 60,000 rows was enough for that. So the store has
temporary files of its own.

- A file of up to 1 MiB stays in memory. Nearly all of them are smaller.
- A larger one goes to the disk of the copy. It has no name (`O_TMPFILE`), so a program does
  not see it, and the kernel removes it when the agent ends. That was so after a `kill -9`
  on ext4.
- When the disk is full, or its file system has no such files, the file stays in memory. It
  can have 256 MiB there, which is also the most that SQLite can have.

`temp_store = MEMORY` alone is not enough, because the memory grows with the table. The
repair of the counter needed 172 MB for a million rows, and the driver gives a connection
no more than 256 MiB.

A copy that is set aside, salvaged, and refilled needs no temporary file on the disk. The
repair of the counter needed 29 MB for a database of 54 MB, and a new index on two columns
10 MB.

### Every read ends

A damaged page can send a scan of SQLite back to entries that it already
read, and SQLite does not notice. The scan then takes years, or never
ends. A restart would read the same file again, so the node would never
come back.

Each statement of the store therefore has a limit on its work, which
comes from the size of the file and its log. One unit is a step of the
statement, or 1,000 instructions of SQLite within a step. A statement
gets 10,000 units, and after that as many as entries fit on the pages.
The end of the agent's context ends a statement in the same way.

| What reads | What ends it | Then |
| --- | --- | --- |
| Any statement, which includes those of `Open`, the scrub, `CheckLost`, and a merge | The limit. `Changes` and `CheckLost` also refuse a row that is out of order. | The store checks the file, as it does after `ErrMemory`. The error is `ErrDamaged` only when that check finds damage. |
| SQLite loads the list of the tables | A limit of its own, because SQLite parses each entry. | `ErrDamaged`, because the file has no room for so many entries |
| The check of the file, at the start or after another error | Its first finding. SQLite checks the pages of every tree before the rows, and notices a page that it reaches twice. The limit also applies. | `ErrDamaged` |
| `Salvage` | The limit, for all restarts of one scan together. It comes from the number of entries that each page says it has. | The next scan. The rows that it read before stay, and each one counts once. |
| `ReadSchema` | 10 seconds. It reads no file. | A plain error |
| The triggers, in the program's process | They find each row by a unique key, or read the page of the one row of `liken_state`. SQLite goes at most 20 pages deep. | SQLite gives the program an error |

### A damaged file

When `Open` refuses a file, the rows that are still whole can include
edits that no peer has. The agent then does this, in this order:

1. `SetAside` copies the database and the log to another directory. It
   takes the lock of a checkpoint and keeps it. Programs can still commit,
   and their commits stay in the log.
2. `Refill` replaces the contents of the file with an empty copy, in
   place. In the same transaction, before it writes, it adds the commits
   since step 1 to the copied log. Then it gives back the lock.
3. `Open` opens the file.
4. `Salvage` merges the whole rows from the directory of step 1.
5. The logic starts, and the peers send the rest.

`Salvage` never writes to the damaged files. It takes a sealed row when
its checksum matches. It takes an unsealed row when the table and the
shadow table agree about it, and its version is one that a trigger of
this copy writes. The merge is the one that a push of a peer gets. All
rows count as unsent again, and `Own` still answers for the old sites.

### Transactions

`Update` holds the write lock from its start. `View` is one snapshot. `TryUpdate` is an
`Update` that gives up after 50 ms, for what can also be done without the database.
`Sync` returns after every commit that a `View` has seen is on the
disk. `Watch` reports each commit of another process, and never
reports a merge of the store itself. When it could have missed one, it
reports that too, and the agent reads from its last counter.

`Checkpoint` moves the log into the database without waiting for a
program, and says when a long read keeps pages in the log.

`EmptyLog` is for a log that `Checkpoint` cannot keep short. SQLite starts the log
again from its front only when all of its pages are in the database and no reader
uses it. When programs read all the time, in transactions that overlap, one of them
always uses it, and the log grew to more than twice the size of the database. So over
64 MiB, the agent takes the write lock for a moment. No new page comes then, the
readers end, the new ones need only the database, and SQLite cuts the log to nothing.

- **It runs beside the loop of the copy**, on a connection of its own. Its syncs and its
  waits for locks can take seconds, and other nodes wait for the answers of the loop.
- **It waits for the checkpoints of the programs.** With the defaults of SQLite, a
  program makes one after almost each commit while the log is long, and then only
  one of the two can run.
- **The programs wait only for a short time.** The pages move and both files are
  synced before the store takes the lock. The time of that sync is the forecast for the
  one under the lock. When it is too long, the store syncs again first, up to five times,
  and then gives up. With the lock, it waits for the readers for at most 200 ms.
- **A log over 512 MiB makes the programs wait longer**, up to 2 s from 1 GiB on, and
  then not again for ten times as long. A disk that is slower than the programs would
  otherwise fill up. The agent writes a warning.
- **The database is synced before the log goes.** SQLite does this only when its own
  checkpoint moves a page. When a program with `synchronous=OFF` moved the last ones,
  a power cut would lose edits that were safe in the log.
- **A long read still keeps the log.** When it holds back more than 8,000 pages, the
  store does not take the lock at all.

### The checksum in the index of the leaves

The index `liken_leaf_…` has the leaf and the checksum. `LeafSums` reads the
checksums of a leaf from it and no row of the table. The index can disagree
with its table, so only the running fingerprint of a leaf uses it:

- `Sums`, for the tree at the start, reads the table.
- `Leaf`, for a comparison, finds the rows with the index and reads them from
  the table. SQLite takes each column from the index that has it, also when it
  reads the row. So the statement names the table twice.
- `RepairLeaves` makes the index again from the table. One entry alone cannot
  be repaired, because SQLite ends the change of a row whose old entry is
  missing.

`Open` makes an index again that is missing or has another text, as in a file
of an earlier version.

### What the scrub reads

[The logic](01-the-replication-logic.md) checks the copy a page at a
time, and each page is one transaction of the store:

1. `Changes` reads the versions in the order of the counter, with the
   contents of each row. The logic compares the checksum, the leaf, and
   the version. A leaf number above 65,535 is damage. Until the repair,
   such a row is in no leaf.
   The scrub finds each row through the index of the counter, so an entry
   whose row is gone is damage too, in both layouts of the shadow table.
2. `Strays` reads the keys of the tables, and gives the rows that have no
   version. A program makes one when it writes with its triggers
   disabled, and so does a damaged key. The row gets a version, as an
   edit of this copy, and an alert. When a peer has a version of the
   same key, the later one wins, and the other is a lost edit.
3. `CheckLost` reads the records of lost edits in the order of their
   checksums. A record is damaged when it does not match its checksum,
   or when the columns that a program reads say something else than the
   record. The logic repairs a record when it can, and removes it when
   it cannot. The next comparison with a peer brings it back.

A lost record that nobody can read becomes a marker in `liken_lost`, with the
reason `LostUnreadable`. It has the table, as far as that is readable, and the
day on which the damage was found. Its key is an empty array, its contents are
an empty object, and its site and number are 0. The column `row` has these
values with a checksum of their own, so a scrub notices a damaged marker too.
The record replaces the marker when a peer sends it again. `Salvage` takes the
markers along and makes one for each record that it cannot read, but only where
the new copy has no record with that checksum.

`Salvage` counts a row without a version, and does not take it. Nothing
shows that its contents are whole.

## Decisions

**SQLite in Go.** `github.com/ncruces/go-sqlite3` is SQLite translated
to Go, so the component has no C code to build. It takes the locks of
SQLite as open file description locks. A POSIX lock belongs to the
process, and closing any descriptor of the file drops it. An open file
description lock conflicts with a POSIX lock of another process in the
same way, and the close of another descriptor leaves it. `Sync` can
therefore open the files by itself. A test reads `/proc/locks` before
and after.

**The agent syncs, and commits do not.** The store and most programs
commit with `synchronous = NORMAL`, which does not sync a commit. The
agent syncs the log and then the database before it sends, so a peer
never has an edit that a power cut can take back.

**The deleted mark comes from the table.** `INSERT OR REPLACE` deletes
the old row, and runs the delete triggers only when the program turned
`recursive_triggers` on. So each trigger looks for the row in the table
instead of trusting which trigger it is.

**The size check runs after the change.** The value then has the type
of its column. A number in a `TEXT` column counts as text, which is what
a message carries.

**Two forms of one number.** SQLite says that the keys `1` and `1.0`
are equal, and that `-0.0` equals `0.0`. The store reads a key that is
a whole number as an integer. It reads a negative zero as a zero, and as
the integer 0 in a column that stores whole numbers as integers.
Otherwise a merged row would not match its own checksum.

**The clock is `julianday`.** `unixepoch('subsec')` gives null before
SQLite 3.42. The two gave the same millisecond for 1,000,001 times. A
clock before 1970 gives the time 1, also on top of a version with a time
below 0, because such a time marks a version that the logic doubts.

**The same contents end a doubt.** A row with a time below 0 is doubtful:
damage could have changed it. A program that writes the same contents again
confirms them, so the update trigger also fires for a doubtful row that
does not change. SQLite looks up the version only when no column changed.
A trigger that reads the shadow table and writes it needs a temporary table,
though. In the benchmark of [plan 06](06-the-cost-of-a-write.md), a bulk
update took 14 to 18 µs per row instead of 10 to 13, as the smallest times of
three series. An insert, a delete, and the bytes in the log stayed the same.
A trigger only for this case took 0.2 ms more for each `UPDATE` that a program
prepares, which is most of the work for a single row.

The index of the doubtful rows is empty in almost every copy, and no
measurement showed a cost.

**`Seal` takes the counter that was read.** A checksum of an earlier
version would make the row look damaged, and the repair would replace
the later edit with the earlier one.

**The agent gets the write lock beside a program that never pauses.** SQLite sleeps
and asks again for a lock. A program that commits 2,000 rows at a time, one commit after
the other, gives the lock back for some microseconds only. `SetAside` missed that moment
thousands of times and waited for 6.5 seconds, and `Refill` failed. Two things help:

- The kernel waits for the lock, with `F_OFD_SETLKW`, and wakes the agent when it is
  free. That wait has no time limit. So another thread does it, with an open file of its
  own, and each connection has at most one such thread.
- `BEGIN IMMEDIATE` opens a snapshot and then asks for the lock. When a program commits
  between the two, SQLite starts again, although the lock is free. So the agent takes
  the lock on the open file of its connection first. The lock belongs to the open file,
  and SQLite gets the same one again.

**`Watch` looks again until the write lock was free.** SQLite writes the
log first, which wakes the watch, and makes the commit visible in the
shared memory after that. The shared memory is mapped, so the second step
brings no event. A read directly after the event can miss the commit. So
when some transaction has the write lock then, the watch reads again after
1, 2, 4, 8 ms and so on, until it has seen the lock free once. It finds a
commit after at most about twice the time that the commit took to become
visible. These are the only timers of the watch, and they end with the
transaction. It does not wait for the lock itself. A program can take the
lock again directly after its commit and keep it, and the report would then
wait for that whole transaction.

**One inotify instance for all copies.** The kernel gives a user 128 of them,
and a node can have more copies than that.

**The trigger for a changed key names the columns of the key.** SQLite then
compiles it only for a statement that sets one of them, which takes an update
from 185 to 71 µs. In a table with an `INTEGER PRIMARY KEY`, `rowid` would be
one more name of the key, and a foreign key could change it from another table.
The schema refuses both.

**A repair fills the same file.** Programs have the file open and
mapped. A new file under the same name would leave them writing to the
old one.

**Salvage reads each row by itself.** SQLite stops a scan at a damaged
page. `Salvage` scans the table, the shadow table, and each index of the
shadow, from both ends, and then reads each row by itself. The counter,
the leaf, and the row ID are numbers, so a scan along them jumps over a
damaged page. So it loses the rows on the damaged pages and few others.
[Plan 06](06-the-cost-of-a-write.md) gives a shadow table row IDs, except
when the key is one `INTEGER` column. With row IDs, the indexes of the
counter and the leaf lead to a row whose key is on a damaged page of the
index of the key. Without row IDs, the key is a number, and a scan along it
jumps over a damaged page in the same way. A private file system for SQLite opens the files for
reads only, so SQLite cannot write to them or need their locks.

**A missing page is an error, and never zeros.** The last page of a large
value is only contents. Zeros in its place would come back as the value of a
row that has no checksum yet. So the reader of `Salvage` gives an error for a
page that the file no longer has, or of which it has only a part. Where the
disk does not give a block, `SetAside` writes a text that the reader knows,
and goes on.

**`Salvage` names the contents of the file.** Before a file was damaged, the
agent can have learned that its peers have everything in it. `Contents` lets it
compare. `ContentsKnown` is false when something in the file speaks against the
comparison: a site that is not in `liken_sites`, a counter that differs from
`stamps`, an edit with a later number, a row or a record that is not whole, a
marker, a broken log, or a guessed schema. A later number, and the index of
`liken_lost`, show an old page that a lost write left in the place of a newer one.

**The leaves below a damaged page come back by their checksums.** SQLite finds no
leaf below a damaged page, and in a small table the root is the only page above
them. So `Salvage` follows each tree from its root. When one is broken, it shows
SQLite each leaf that no tree reaches in the place of the root, one after the
other. SQLite then decodes a table of one page, so there is no second decoder. A
leaf does not say which table it is of, and a freed page has old rows. The
checksum has the name of the table, the key, and the version in it, so only a
sealed row comes back in this way. Other edits count in `LeftOut`. An old version
loses the merge to a newer row, and to a deletion.

**A row does not need an index to come back.** An entry of an index can have a
wrong key in a page that is well formed. `integrity_check` finds that, and
`quick_check` does not. When the indexes of a table and of its versions both have
such an entry, neither leads to the other half of the row. So `Salvage` lists the
versions that did not come back, and then looks for their rows in one scan of the
table. The key of a row comes from the row and never from an index.

**With a broken log, only a checksum proves a row.** SQLite reads the log up
to the first damaged frame. A checkpoint can have moved later pages into the
database, so the tables have pages of several commits: a version of one commit
can stand next to the contents of another. In a test of power cuts during a
checkpoint, with a log that was damaged afterwards, an earlier `Salvage` gave
back a row that nobody wrote in 24 of 300 files. So `Salvage` first looks
for a part of the present log after the place where SQLite stops. If there is
one, only sealed rows with a right checksum count as whole, and it reads the database
two more times. The greatest version of each row wins. Pages from after the damage look
like a proof too, but they are none:
[Rows without a checksum after a gap](../open-problems/rows-without-a-checksum-after-a-gap.md)
says why.

One of these times is without the log. The other one is with the frames after the
damaged one, because they have the newest edits. The checksum of a frame is over all
frames before it, so the one of its neighbor and its own contents prove it. The first
frame after a damaged one has no such neighbor, and does not count. SQLite would stop
at the damage, so `Salvage` shows it these pages in their places in the database,
and no log.

A row without a checksum that is only in frames after a damaged one does not come back,
unless a number proves that synced edits are missing. `LeftOut` counts it, and "All or
nothing" below says why. The other rows without a checksum come back as doubtful, so every
real edit replaces them. Their key
has to be in the table and in the shadow table. When a whole version of the row came
back too, that one is in the table, and `liken_lost` has the doubtful contents. The
contents can be of an earlier edit or of a later one, and the version does not say
which. So `liken_lost` can also name an edit that a later one replaced. The doubtful
versions have a site of their own, which depends on the site of the file only. With
the site of the damaged version, a program that edits such a row would claim to have
seen an edit that perhaps only another node has. A second salvage of the same file
gives the same versions, and adds no records.

With half a checkpoint, an index can be of another commit than its table, and lead
from a row to a wrong version or to none. So with a broken log, `Salvage` also
compares the first 262,144 versions of each table with their rows without an index.
The page above a row can be of another commit too. SQLite then finds the row in a
scan and not by its number. Such a row counts in `Seen` and does not come back. In a
test with 1,800 files, that was one row.

An unsealed deletion does not come back, and neither does what is past the first
32 MiB of doubtful contents. `LeftOut` has their number. What only the lost part of
the log had is in no number, so later edits and deletions can be missing. The caller
keeps the file and says so.

A log that is missing or empty looks like one that a checkpoint finished with,
so nothing in the files shows that a part of it is gone. The last connection of a
program deletes the log when it closes and no agent runs, so a missing log is
nothing unusual. The agent can compare `Contents.Seq` with a number that it saved
elsewhere.

**A failure of the disk is not damage, and Salvage says so.** The reader of the
damaged file notes each read that failed. A caller above it can drop an error,
as the scan does with the error of a single row. `Salvage` goes on, merges what
it could read, and returns `ErrPartlyRead`, also when SQLite had no memory. The
caller keeps the file and calls `Salvage` again. The rows that are back already
have the same versions, so a second run changes nothing about them. In a test
that lets one read fail once, every run returned the error.

**Salvage has two connections.** When a read finds a damaged page, SQLite
looks up the place of every open scan of the same connection again. Next
to a damaged row ID it finds an earlier place, and the scan comes back to
the same damage for ever. One connection now scans, and another one reads
the rows.

**A deletion needs its key twice.** The key of a deleted row is in no
table of the program, so a damaged one would delete a row that nobody
deleted. An unsealed deletion is taken only when the shadow table and one
of its indexes have the same key.

**A sealed row needs its checksum.** `liken_sealed` alone says whether a
row was sealed. A sealed row whose checksum is missing, is all zeros, or
has another length is damaged. It is not one that waits for its seal, so
the agent never gives damaged contents a new checksum.

**A second look before a row counts as damaged.** A damaged index can hide a
row or name it wrongly, and `quick_check` does not find that. The row is whole
then. Without a second look, a row with no checksum yet looked like a deletion,
and the seal would have sent it to every node. So the store reads such a row
again with `NOT INDEXED`, and returns `ErrDamaged` when the two differ. A second
read goes through the whole table when the key is text. A program can damage any
number of rows, so these reads take at most a second plus a tenth of the time
since the store opened. After that, a row counts as the index gives it.

**An older file loses `whole` in the commit that gives it a new site.** The
inode or the recorded counter shows that a file is an older one. After a few
edits of programs, the counter is past the recorded one again. When the agent
ended between the two marks, the older copy counted as one with every durable
edit. A new boot alone does not change `whole`.

**A refill is all or nothing.** It is one transaction. After a failed one, the
file has the old contents or the new ones, and no program ever sees it without
its tables. SQLite cannot start a transaction on a file with a broken first page,
so the connection then has `SQLITE_DBCONFIG_RESET_DATABASE`, with which it takes
the file for an empty one. An earlier design emptied the file in a transaction of
its own. A program could have made its tables again in between, and lost what it
wrote there.

**No commit is lost during a repair.** Programs have the file open, and commit
into its healthy part. In an earlier design, a commit after the copy and before
the refill was gone, and nobody could tell. Now the lock of the checkpoint keeps
the database file as it was copied, so only the end of the log can be new. `Refill`
reads it with the write lock, and needs no second try, so programs that write all the
time cannot keep a repair from its end. When programs started the log again
meanwhile, the new frames go after those of the copied log, with its salts and new
checksums. The older frames stay, because the database can have a damaged page
where they have a good one. So do the frames after a damaged one, behind the new
ones: only a person can read them, and they can have an edit that is nowhere else.

The log grows until the refill. With a database of 1 GB and a program that wrote
all the time, on a laptop with a fast disk, it had 80 and 97 MB. The longest wait of
a commit was 0.3 seconds during the copy, for the copy of the log, and 0.15 seconds
during the refill.

**A disk with no room for the copy.** `Examine` reads the damaged file in place, and
keeps the same lock. It writes nothing except an empty log and its shared memory,
when they are missing. When its `Contents` prove that other nodes have everything,
the caller gives the result to `Refill` without a copy. A commit since `Examine`
began is on no other node, so the refill then ends with `ErrChangedSince` and
changes nothing. A program that never pauses for as long as `Examine` reads
prevents such a refill for ever. The caller has to give up after some attempts.

**A connection of the store changes no file when it closes.** When the last
connection closes, SQLite moves the log into the database and deletes it. After a
restart, it reads the log only up to the first damaged frame. So it would write older
pages over the newer ones that an earlier checkpoint moved, and delete the frames
after the damage. An earlier `Open` did that to a file that it refused, before
anybody had copied it. Every connection of the store now switches both off before its
first read. A copy that rests has no connection, and its locks keep the last
program from doing the same.

**`Open` looks for commits after a damaged frame.** The first connection reads the log
up to the first damaged frame and gives no error. The next commits go over the frames
after it, so confirmed edits were gone, and nothing said so. A test with ten of them
lost all ten. `Open` now reads the log before its first connection. When a commit ends
after the damage, `Open` does this:

1. It copies the log beside the database, as `database.sqlite-later-` and a number,
   and syncs the copy and the directory.
2. It cuts the log where SQLite stops. Otherwise a part of the later frames would
   still be after the next commits, and the next start would take them for later ones.
3. It opens the copy as before, and gives it a new site. The counter of the file is
   older than the lost edits, so the old site would use their numbers again.
4. It looks at the database with the later pages of the kept log in their places, and
   merges the rows that the copy lacks. An edit always writes the leaf of its row and
   the leaf of its version, so `Open` reads only the leaves that the later frames have.
   With 200,000 rows and ten later commits that took 0.4 seconds, where a scan of the
   tables took 39. There is no checkpoint meanwhile, so the pages of the database stay
   those that the frames belong to.
5. When there is nothing to report, it deletes the kept log. Otherwise the log stays until
   the agent calls `Settled`, after it has saved what `Regained` says. When the agent ends
   before that, the next `Open` says the same again. Before the first row of a log comes
   back, the name of the log notes that, because the next `Open` finds those rows in the
   table and could not say that they were missing.
6. `Settled` deletes the log, unless `LeftOut` counts edits of it. That log can be the
   only place that has them, so it stays, and `Regained.Kept` names it. The agent moves it
   to the damaged files, for a person to look at. If nobody moves it, the next `Open`
   reports it again.

An `Open` that ends early leaves the kept log, and the next one goes on from it. A
second merge of the same rows changes nothing. `SetAside` copies such a log too,
`Salvage` reads it, and `Refill` deletes it. When the log cannot be copied, the error is
`ErrLogNotKept` and no file has changed.

The checksum in a frame is over all frames before it, so its neighbor proves a frame,
and the first one after a damaged frame does not count. Frames of an earlier round of
the log have other salts. A transaction without its last frame is no commit.

**All or nothing.** A program relies on a transaction to be there as a whole or not at all.
The frames after a gap do not promise that. In a power cut that lost two blocks of an import
of 300 rows, 282 of its rows could still be read. When a process is killed while the disk
syncs its commit, the whole commit is in the log, but SQLite never showed it. So `Open` needs
a proof that these edits were synced before it brings all of them back. The proof is a number
that is higher than the counter of the file: the one that the agent recorded in this boot, or
the one that another node confirmed. The agent syncs an edit before it sends it.

| What `Open` finds | What comes back | The copy of the log |
|---|---|---|
| A number proves that synced edits are missing | Everything readable. A row without a checksum comes back as doubtful. | Stays when something is left out |
| The gap of a power cut | Nothing | Goes away |
| A gap that can be either, after a restart of the machine | Nothing | Stays |
| The leftovers of a killed commit | Only edits of other nodes, which have a checksum from there | Goes away |
| Other damage | The rows with a checksum | Stays when something is left out |

In each case, `Regained.LeftOut` has at least how many edits did not come back. It counts a
row once, because nothing shows how many edits it had.

**A row with a checksum comes back after damage.** The agent adds a checksum only after it has
seen the commit, and a row of another node has one from there. So somebody committed it. When
the disk damaged a commit, single rows of it can come back without the others. Losing them too
would be worse. All or nothing is the promise for a healthy disk, a killed process, and a
power cut.

**A power cut leaves the file as SQLite alone would leave it.** The kernel writes its cache in
blocks and in any order. So with `synchronous=NORMAL`, a cut can lose a block of a commit that
nobody synced, and keep whole commits after it. In a simulation with steady writes, that was so
after most cuts. A block that was never written has zeros, or a part of an earlier round of the
log. Nearly each block has the salts of a frame, which say of which round it is. Everything
else is damage: a wrong frame whose blocks are all of this round, or a block that the disk does
not give. Without a restart of the machine there was no power cut, so then it is damage too.
Three cases stay:

- A frame is 24 bytes longer than a block, so three blocks in 515 have no salts. When the log
  has another gap that is surely of a power cut, a gap there is one too. Otherwise nothing
  tells it from damage. So no row comes back, not even one with a checksum, because a part of a
  commit could. `Regained` says that the log is damaged, and the log stays for a person. When
  the block has only zeros, it was never written, and that is a power cut.
- A disk that gives zeros, or an older block, in the place of a synced one looks like a
  power cut. The two numbers find that, but they can be too low for the last edits before
  the cut. Those edits are then only counted, also when they have a checksum.
- Some disks promise to write only 512 bytes as a whole, and not a block. When a power cut
  tears a block and spares its salts, the frame looks damaged, and the rows with a checksum
  come back, perhaps a part of a commit. The sectors do not say of which round they are, so
  damage of a whole sector looks the same.

The rule depends on an order: after a restart of the machine, the agent opens the file before
any program does. A program that writes first goes over the start of the lost commits. What
stays behind its own commits then looks like damage, and a row with a checksum can come back
without the rest of its transaction. The CSI plugin keeps this order. A restart leaves no
mount, the plugin does not open the file when it reads its records, and it mounts a volume only
after the agent has answered that the copy is open. `startorder_test.go` holds the agent and
the plugin to it. A person with a shell on the node, or a pod with a `hostPath` volume, can
still break it.

**The sign of a killed commit.** The next commit goes over the first frames of the killed one,
and the others stay behind it with the same salts. The first of them is itself whole and
proves its neighbor, but it does not fit the commit before it. A damaged frame does not fit
either. The sum of the log is linear, so `Open` can compute whether the frame would fit with
one other word. Then it is damage. The sign also does not count in these cases:

- More than one commit ends after the gap. A process leaves one when it is killed.
- A block of the frame was never written, so it is a power cut. A tear inside a block can
  still look like a killed commit.
- An edit of this node has a checksum there, and no version in the table has its number. The
  agent had seen that edit. A lost seal of a single leaf does not show it, because nothing proves
  its first frame.

A mistake of the sign can put no wrong row into a table. It only decides whether the log stays
and what `Regained.NotShown` says. Damage looks like a killed commit when it is in the last
commit, changes more than one word in its first frame, spares the header of the frame, and
gives no error of the disk. With no number, `Open` cannot tell the two apart. So a report of
`NotShown` has to say that it can be edits that are lost.

A killed commit and a number that proves a loss can be in one log. Then rows of the killed
commit can come back as doubtful.

**A number that was given twice proves nothing.** A program can go on with the file after the
damage and before the next `Open`. It then gives the numbers behind the damage a second time. A
version of its own has those numbers in its run, but it was not built on the lost edits. The
numbers in doubt are those over `sealed_through`, which only the agent moves, and up to the
counter that `Open` found. For them, only the same version counts as known:

- Any other edit counts in `LeftOut`, and the log stays. It can also stay for an edit that was
  really replaced.
- When an older edit with a checksum comes back over a row of the table, `liken_lost` gets that
  row as `LostSameStamp`. This too can be a row that was really replaced.

**When that can happen.** While a pod has the copy mounted, the CSI plugin holds a connection.
No program then reads the log from its start, so damage in it cuts nothing off. After a restart
of the machine, no pod has the file before the agent. Two cases stay. One is a person with a
shell, or a pod with a `hostPath` volume. The other is a mounted pod while the agent and the
plugin are both down, as in each update of the `DaemonSet`, because they are in one pod. The
program must also have no connection open, and the last one must have ended without moving the
log into the database, because it was killed or was the one of the plugin. The disk has to
damage the log in just that time.

Two losses then stay without a sign. The merge takes the edit of another node for one that was
replaced when a program edited the same row again. And when the commits of the program cover
every frame of the lost ones and its counter goes over the recorded number, nothing in the file
shows the damage. Both are a limit of this version, because they need several rare faults in
the same minutes.

**The last commit is an exception.** When the damaged frame is in the last commit, nothing
in the file shows whether anybody had synced it. With no number that says so, `Open` reports
nothing. The rows that come back raise the counter of the copy, which can then hide that
others are missing. So `FoundCounter` has the counter that the file had before, until
`Settled`.

**Contents without a table.** The new page of a split leaf can be one that no other page leads
to. Its rows are surely of a table when no other table has as many columns. Otherwise only
`LeftOut` counts them. That is always so in a table `WITHOUT ROWID`, because its pages look
like those of an index.

The locks of the shared memory say whether anybody has the file open, so this also
works after a crash of the agent without a restart. When a connection is open that read
the log before the damage, it knows every frame, and nothing is lost. When the first
connection was one of the CSI plugin or of a program, the later frames are still there
until somebody commits. `Open` compares how many frames that connection knows.

**A second `Open` says the same as the first.** The agent can stop after `Open` and before it
has moved the copy of a log away. The rows that came back have raised the counter of the file
then, so it no longer shows that synced edits are missing, and the file has the new boot. The
damage would look like a power cut, and the only copy of the other edits would go away. So
four things are in the name of each copy before `Open` changes the file: the counter that the
file had, its `sealed_through`, the number that the agent had recorded, and whether the machine
had started again. A
copy without them comes from an `Open` that ended before that. Programs can have written
since, so it counts as damaged, and stays when some of its edits do not come back. When the
disk refuses to cut the log, the next `Open` finds that a copy with the same bytes is there,
and makes no other one.

**After a refill, the log is empty.** Whoever opens the file after a power cut
reads the log up to its first damaged frame, so a commit after that frame would be
gone. So `Refill` ends with a checkpoint that cuts the log. It waits for a
program that reads for 0.2 seconds at most. When the program goes on longer, or in
a power cut before the checkpoint ends, commits after the refill can still be
behind a damaged frame.

**One bad sector costs one page.** The kernel reads a file in blocks of up to
2 MiB. In a virtual machine whose disk had one bad sector, each of the 512 pages of
such a block gave an error. So after an error, every reader of the store drops the
block from the memory of the kernel, and reads page by page. That includes the
connections of the store. A program with its own SQLite still gets an error
for the good pages, until somebody has read them in this way. A write over a
bad block in the log has to cover the whole block, because the kernel reads the rest
of it first. `Refill` does that, and a program cannot.

**The count is in the row, and not only in `liken_state`.** The trigger could
also count the rows after `sealed_through` in `liken_state`, but it would
have to look up the row once more for that. In a bulk insert, this lookup
took about half as long again as the whole insert. The upsert reads the old
row anyway.

**The first check reads one snapshot.** The agent can start again while
programs write. `Open` compares the counter with the rows in one
transaction. With two, a commit between them looks like a counter that is
too low, and the agent would refill a healthy file.

**A lost record can have a checksum of any length.** SQLite stores what
it gets. `CheckLost` therefore goes on after the stored bytes, and
`DropDamagedLost` removes every record whose checksum is not a blob of 16
bytes when it gets the zero checksum.

**A merge updates the version in place.** `INSERT OR REPLACE` gives the
version another row ID, so SQLite writes its entries in the indexes of
the key and the leaf again. With an upsert, both stay.

**A guess for a lost schema.** Without its schema, SQLite does not know
where a table begins. `Salvage` then uses the schema pages of a new
copy with the same schema. They fit when the same release made every
table at once. A sealed row whose checksum matches shows that a table is
the right one, and until then no unsealed row is taken.

### Set aside

- **Triggers that only append to a log.** [Plan 09](../09-the-triggers-only-append.md)
  proposes them, with what they would cost.
- **The session extension or the preupdate hook.** Both see only the
  writes of their own connection.
- **A SQL function for the checksum.** Every program would have to load
  it. The agent seals the rows later instead.
- **Reading the log to find the changes.** It has pages and not rows.
- **`PRAGMA data_version` on a timer.** It polls.

## How it was proved

- A model test makes random statements in a copy and in a plain
  database, and computes the version of each change with
  `replica.Next`. The statements cover each conflict rule, upserts,
  swapped keys, savepoints, `recursive_triggers`, strange names, and
  every type of value. 300 seeds of 400 steps passed. A push runs 16.
- A conformance test, `store/storetest`, checks any `replica.Store`.
- The histories of the simulator run with a file of this package in
  each node. 200 histories of 150 steps passed, with 421 power cuts,
  383 kills, and 96 restored images. A push runs 12.
- A power cut at every write and sync of a history. Each sector of 512
  bytes that was not synced is lost or kept at random.
- Processes write while the store merges, and are killed at random
  times. 1,000 kills left every file intact.
- A test flips a bit in each column of each table of the agent, in the
  same boot and before another one. Another one flips bits in the pages
  of the file, also in those of the indexes and of the schema. After each
  one, the store reports the damage, or the copies agree again, or the
  daily check of the indexes finds it. The samples of a push pass, and so
  do 100 bits in each of the 12 tables and indexes. Before the triggers
  counted the edits, one bit in the index of the counter broke the rule for
  each of two seeds: an edit was called durable, and no other copy had it.
- A table of files that SQLite holds correctly and that the store would
  not write itself: rows that a `CHECK` refuses, every type of value in
  every type of column, row IDs at both ends, clocks at 1970 and 2262,
  and tables, functions, and modules of a program. The checks, the scrub,
  and a start in another boot call each one healthy, and `Salvage` takes
  every row.
- Every tree of a file, folded: each entry of four levels points at the
  same page of the next level, so a scan finds billions of entries. The
  store, the check, and `Salvage` end within seconds for each tree. Before
  the limit, `Salvage` ran until its context ended for 6 of 7 trees.
- `Salvage` of 1,000 files with random damage. Every one ended before the
  limit of 10 minutes, and no row came back with other contents.
- Planted faults: a shorter history, a clock that can stand still, a
  comparison without `typeof` or without `COLLATE BINARY`, a mark from
  the kind of trigger, a late seal, a missing sync of the log, and a
  watcher without the lock. A test failed for each one. The histories
  of the simulator alone did not find each fault in the history of a
  row. The model test did.

- Each way to change a key, 26 of them, with `recursive_triggers` on and off:
  `UPDATE`, an upsert, `UPDATE OR REPLACE`, a trigger of the program, a view
  with `INSTEAD OF`, and a renamed column among them. The same statements ran
  on SQLite 3.24.0 to 3.55.0, on 11 versions in C and 4 in
  `modernc.org/sqlite`.
- A link, a pipe, and a directory in the place of each of the three files,
  and a link that changes places with the file all the time. Without the
  protection, the store opened the other copy.
- A program with prepared statements from before a change of the schema, while
  the agent runs and at its start.

The power cuts, for a history of 25 commits:

| The program | Cuts | Refused as damaged | A promised commit missing |
| --- | --- | --- | --- |
| `synchronous = FULL`, no sync of the agent | 526 | 0 | 0 |
| `NORMAL`, and the agent syncs | 479 | 0 | 0 |
| `OFF`, and only the agent moves the log | 476 | 0 | 0 |
| `OFF`, and the program moves the log | 563 | 26 | not checked |
| `FULL`, on a disk that ignores a sync | 490 | 211 | not checked |

In the last two rows nothing can be promised. The test checks that each
file opens or is reported as damaged. No opened file had half of a
transaction or a row with a wrong checksum.

`Salvage`, from a file with 8,000 rows, 600 of them unsent. A page has
4 KiB, and each one was overwritten as a whole:

| The damage | Rows back | Unsent edits back |
| --- | --- | --- |
| Three pages of a table with row IDs | 7,901 | 591 |
| Three pages of its shadow table | 7,869 | 591 |
| Three pages each of them and of their four indexes | 7,592 | 566 |
| Three pages of a table with one `INTEGER` key | 7,867 | 589 |
| Three pages of its shadow table | 7,789 | 577 |
| Three pages each of them and of their two indexes | 7,733 | 573 |
| Three pages of any one index | 8,000 | 600 |
| The page of the sites | 8,000 | 600 |
| The first page, or every page of the schema | 8,000 | 600 |

A file can also lose its end. This cut the last tenth off a file with
4,000 sealed rows and 300 unsent edits, with the same rows and
statements in each layout. It is the mean of five sets of rows:

| The unsent edits | Layout | Unsent back | Rows back |
| --- | --- | --- | --- |
| Updates | First | 261 | 3,469 |
| Updates | [Plan 06](06-the-cost-of-a-write.md) | 232 | 3,043 |
| Deletes | First | 214 | 3,422 |
| Deletes | Plan 06 | 232 | 3,043 |
| Inserts | First | 92 | 3,760 |
| Inserts | Plan 06 | 5 | 3,380 |

So the layout of plan 06 mostly loses more here. A seal makes a version
longer, and a quarter of the pages of the versions split. In this test
the seal comes after all the inserts, so the new pages are at the end of
the file: 23 of 91, and 15 of 93 in the first layout. The versions of new
rows are also at the end, next to each other. In the first layout, random
keys spread them over the file. Damage in the middle of the file costs
about the same in both. With more tables in a file, the result depends on
which of them has its pages at the end.

`Salvage` cannot get these rows back. The key, the contents and the
counter of an updated row can still be there, but its time and its
history were only on the lost page. With an invented time, an old edit
could win over a later one of a peer. The sealed rows come from the
peers.

The first table is from single runs with random keys. When the schema had grown after
the copy was made and its pages were gone, no row came back. In 12 files
with up to 40 damaged places, no sealed row came back changed.

Other builds of SQLite, loaded as C libraries:

| SQLite | Result |
| --- | --- |
| 3.11.0 and 3.22.0 | Every statement fails with "malformed database schema" |
| 3.31.1, 3.37.2, and 3.46.1 | Correct versions |

3.31.1, 3.37.2, and 3.46.1 then wrote 4,000 transactions each to one
file while the store merged 2,044 rows. No statement failed, every
transaction was counted, and `integrity_check` found nothing.

## Measurements

Taken on a laptop with an Intel Core Ultra 7 165H, limited to four
cores, while other work ran on it. The load is the one-minute average at
the end of each benchmark, on a machine with 22 threads. "Plain" is the
same table in a file with no triggers. A row has a random key of 32
characters, a title, a number, and a note.

| What | Plain | Copy | Load |
| --- | --- | --- | --- |
| Commit of one row, the statement compiled each time | 48 µs | 260 µs | 17 |
| Commit of one row, the statement kept | 35 µs | 102 µs | 11 |
| Insert of 300,000 rows in one transaction, for each row | 5.1 µs | 38 µs | 16 to 18 |

| A copy with 1,000,000 rows | Time | Load |
| --- | --- | --- |
| Seal every row, in batches of 5,000 | 92 s | 10 |
| Fingerprints of all leaves, from the stored checksums | 0.39 s | 10 |
| Checksum of the contents of every row | 14 s | 10 |
| Read one leaf, about 15 rows, one sample | 0.4 ms | 10 |
| Start in the same boot | 29 ms | 10 |
| Start in a new boot, with `quick_check` | 1.3 s | 10 |

The scrub reads 256 lost records at a time. With 100,000 of them, the
longest page took 1.4 ms, and all 391 pages took 0.31 s, at a load of 5
on three cores.

What a write costs a program, as a multiple of a plain table with the same
schema. The program had one CPU for itself, and the agents had others:

| What | Without an agent | With the agents of three nodes |
| --- | --- | --- |
| Commit of one row with `FULL`, the statement kept | 1.04 to 1.13 | 0.8 to 1.2 |
| The same with `NORMAL` | 2.0 to 2.8 | 2.9 to 3.5 |
| Commit of one row with `FULL`, compiled each time: insert | 1.2 to 1.6 | 1.1 |
| The same: update | 2.0 to 2.4 | 2.8 |
| Insert of many rows in one transaction | 3.2, or 10.0 µs for each row | |
| Update of many rows in one transaction | 17, or 7.0 µs for each row | |

A copy that rests has 0.1 to 0.3 MiB of the store's memory, and 2.3 to 2.5 MiB
with its connections open and 5,000 rows. The first read after a rest takes
1.4 ms.

A program that keeps its statements saves most of the cost, because
SQLite compiles the triggers with each statement.

These are the numbers of the first layout of the shadow tables.
[Plan 06](06-the-cost-of-a-write.md) changed it, and has the cost of an
insert and a seal since then. Without a checkpoint between batches of
seals, the log grew to 13 GB.

`Salvage` of 200,000 rows took 240 µs for each row, at a load of 33.
It stops after 10 minutes, and the newest edits come first.

A watcher reported each of 298 commits. The slowest report came 6 ms
after the commit.

## What is left

- When a program changes a row with its triggers disabled, the row keeps
  its old version. The scrub reports that as damage, and a peer sends the
  old contents again. The change is gone.
- A damaged page of an index can hide a row from a query until the check
  of the indexes, which the agent runs about once a day. The index of
  the counter has its own check: see "Every edit is counted".
- One flipped bit can turn the definition of a table into another one that
  SQLite accepts. The copy then does not open, or a program cannot write,
  and the error says why. The agent does not refill the file, because a
  program could have changed the table. The same is true for the recorded
  schema when the agent has no accepted one.
- After the repair of the counter, an unsealed row has a new number, and its version the old
  one. Damage can look the same, so until the next seal `Salvage` brings these rows back as
  doubtful.
- A damaged value in an unsealed row is not found, by `Salvage` or by
  anything else.
- A file whose schema pages are gone gives nothing back when its schema
  had grown. A record of the root pages outside the file would solve it.
- The agent has to call `Checkpoint` between batches of seals.
