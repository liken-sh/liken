---
name: damaged-copy
description: "Find out what is wrong with the copy of a replicated SQLite database on one node, what the agent of sqlite-operator repairs by itself, which edits can be lost, and what is left for a person to do: read the conditions Damaged and DiskFailed and the Events of a DatabaseCopy, get at the damaged file that the agent put aside, and replace a failed disk. Use when a DatabaseCopy shows Damaged True, Repairing, RowsDamaged, or FileDamaged, or DiskFailed True with ReadOrWriteFailed, when it has an Event such as DamagedRowsFound, CopyDamaged, LogDamaged, EditsPossiblyLost, EditsOfAPowerCut, ChecksumsLost, UncheckedRows, DamageNotConfirmed, DamagedFileNotKept, IndexesNotChecked, SavedFactsUnreadable, WrittenWithoutTriggers, LostRecordDamaged, WentBack, SameStamp, FutureStamp, or RowTooLarge, when the alert SQLiteDamaged, SQLiteRowsDamaged, SQLiteDiskFailed, or SQLiteSameStamp fires, when SQLite reports database disk image is malformed or a corrupt database, or when the disk of a node fails."
---

This skill is the guide at https://liken.sh/sqlite/docs/guides/damaged-copy/, emitted for agents. Before the first command that reaches a cluster, run `kubectl config current-context` and confirm that it names the cluster the person means. A `liken` command that takes a deployment directory reaches that directory's cluster, whatever the context is.

# Look after a damaged copy

A failing disk, a power cut, or a program can damage the copy of one node.
The other nodes have copies of their own. In most cases, the agent finds the
damage and repairs the copy by itself, with the rows of the other nodes.

Find the copy, and read its conditions and `Event`s:

    kubectl get databasecopies -A
    kubectl -n example describe databasecopy progress-node-1

The column `Damaged` is `True` when the agent could not repair the damage
yet. The `Event`s stay for an hour, and the
[agent's log](https://liken.sh/sqlite/docs/guides/troubleshoot/) has more detail.

Whatever the cause, check the disk of the node. Do not replace the file by
hand while the agent runs. The only exception is
[a damaged file that cannot be kept](#a-damaged-file-that-cannot-be-kept).

## The condition `Damaged`

- **`RowsDamaged`**: the contents of some rows can be wrong, and no other
  version replaced them yet. A disk damaged them, or no trigger saw them. The
  message has the number of rows in each table. Every copy that has these rows
  shows it, not only the one with the bad disk. See
  [A damaged row that no other node has](#a-damaged-row-that-no-other-node-has).
- **`FileDamaged`**: the file was damaged, and the disk does not let the agent
  finish the repair. Either SQLite cannot read the file and the agent could not make
  it again, or the agent made it again and cannot read the rows back into it. The
  message has the error or names the condition that has it, and says what to do about
  the disk. When it names a damaged file, do not delete that file: the rows are
  only there. When the disk works again, the agent goes on by itself, within
  about 10 minutes. Meanwhile, the copy
  [waits for you](https://liken.sh/sqlite/docs/guides/place-the-copies/#when-a-copy-waits-for-you).
- **`DamagedFileNotKept`**: SQLite cannot read the file, and the agent cannot
  keep a copy of it. It waits for you. See
  [A damaged file that cannot be kept](#a-damaged-file-that-cannot-be-kept).
- **`NoDamageFound`**: no damage is known.

While the agent repairs a file, the conditions `Ready`, `SafeToRemove`, and
`SafeToEvict` have the reason `Repairing`. This takes at most about 10
minutes, and the programs on the node can have to wait. Do not drain another node
of the database in that time, because this copy needs the rows of the others.

An edit that a program commits during the repair is not lost. The agent adds it to
the copy of the damaged file in `kept/`, and reads it back from there with the other
edits. Until then, the program may not find it in the database. The copy gets a new
`site`, so a program that asks about the edit does the steps in
[When the site changed](https://liken.sh/sqlite/docs/guides/safe-writes/#when-the-site-changed). When
something does not come back, the file
[stays on the node](#the-damaged-files-that-stay), and `SafeToRemove` names it.

### What comes back from the file

The agent reads the rows from every page of the database that is whole, also when
the page of the table that leads to them is damaged. What a damaged page had itself
comes from the other nodes. An edit that no other node has yet can fail to come back,
for example in these cases:

- **The row was on the damaged page.** A table with a few small rows has only one
  page, so damage to that page takes all its rows.
- **The row had no checksum yet, and a page that leads to it is damaged.** The agent
  adds the checksum shortly after each commit, so this can happen to the last edits
  before a crash. The agent does not take such a row, because nothing proves its
  contents. It stays in the
  [damaged file on the node](#the-damaged-files-that-stay).

## A damaged file that cannot be kept

A damaged file can have edits that no other node has. So the agent copies it to
`kept/` before it repairs the database. When it cannot do that, for example
because the disk is full, it changes nothing and waits without a limit. The
condition `Damaged` is `True` with the reason `DamagedFileNotKept`, and an
`Event` has the same reason and text. The message has the error, and how many
MiB the disk needs if that is the problem.

Until then, the copy stays closed:

- No new pod on this node can mount the database. It can run on another node,
  where everything goes on.
- A program that already has the file open goes on as far as SQLite lets it, but
  its edits do not reach the other nodes.
- Another node can get a durable copy, so that you can still drain a node. See
  [When a copy waits for you](https://liken.sh/sqlite/docs/guides/place-the-copies/#when-a-copy-waits-for-you).

Do one of these:

- **Keep the edits.** [Make room on the disk](https://liken.sh/sqlite/docs/guides/troubleshoot/#the-disk-is-full),
  or repair the disk or its file system. The agent then goes on by itself, and
  nothing is lost by the wait. It sees free space within about 10 seconds.
  After another repair, it can take up to 10 minutes.
- **Give up the edits that only this node has.**
  1. End the pods of this node that use the database.
  2. If somebody might need the edits later, copy the files to another disk.
  3. Delete the files of the database, `database.sqlite` and the files `-wal` and
     `-shm` next to it, in the directory that the message names.

  The copy then fills from the other nodes, and the `Event`
  [`WentBack`](#the-other-events-of-a-databasecopy) says that the files are gone.

## The condition `DiskFailed`

`DiskFailed` is `True` with the reason `ReadOrWriteFailed` when SQLite got an
error of the disk for a file of the copy. A Warning `Event` has the same reason,
and both messages have the error. The condition becomes `False` with the reason
`NoDiskError` when 25 hours have passed without another error. The agent reads
every table about once a day, so a part of the disk that stays bad shows up
again in that time.

A restart of the node does not end the condition, because it does not repair the
disk. When the disk could not keep the time of the last error, the 25 hours begin
again at the restart.

The agent keeps the file, because an error of the disk does not say that the
rows are damaged. It closes the copy, and opens it again after at most 30
seconds. When the copy can open and fails again later, the pause grows to at most
10 minutes. While the copy is closed, `Ready` is `False` with the reason
`NotOpen`. When the error stays, the copy
[waits for you](https://liken.sh/sqlite/docs/guides/place-the-copies/#when-a-copy-waits-for-you). When
only one small part of the disk is bad, the copy can be `Ready` most of the time,
and `DiskFailed` is still `True`.

Look at the kernel log of the node. On a `liken` machine, and on every other
node on which you may run a privileged pod:

    kubectl debug node/node-1 -it --profile=sysadmin --image=busybox:1.38.0 \
      -- sh -c "dmesg | grep -iE 'I/O error|medium error'"

A line such as `I/O error, dev sda, sector 123456` names the device. The log
starts again at each boot. `kubectl debug` leaves its pod behind, so delete the
pod afterwards. An OS that you can log in to may also have `smartctl`, which
shows what the disk says about itself. A `liken` machine does not have it.

- **The error passed**, for example after a loose cable or a short failure of a
  network disk: do nothing. The condition ends by itself.
- **The error comes back**, or the kernel log names a bad sector:
  [replace the disk](#replace-a-failed-disk) soon, while the copy can still
  send its edits to the other nodes.

## What happens to a damaged row

The agent reads every row again about once a day, and compares its contents
with their checksum. When they do not match, nobody can tell which part is
wrong. The agent then marks the row as *doubtful*, and asks the other nodes
for a whole version of it.

So the agent finds damage within about a day, also in a row that nobody reads or
writes. This includes a row of which only the checksum changed, and a row that is
gone from the table. When the version of the row is gone too, the `Event` is
[`WentBack`](#the-other-events-of-a-databasecopy), and the row comes back when
another node has it.

A whole version from any node replaces the doubtful one on every node, often
at once. This also works when the node that has it comes back much later. It
never happens the other way round: doubtful contents replace no whole
version.

The whole version can be older than the damaged one, when no other node had
the last edit yet. An older value is then back in the row. The damaged
contents are in the [lost edit records](https://liken.sh/sqlite/docs/guides/troubleshoot/#an-edit-is-gone)
with the reason
[`LostDamaged`](https://liken.sh/sqlite/docs/concepts/conflicts/#a-lost-edit-is-recorded).

The agent also gives the copy a new `site` when it finds the damage, because the
damaged row can be an edit that a program still waits for. So every program that
waits on this node gets the error `SiteChanged`, and so does one that asks later
about an edit from before. They then do the steps in
[When the site changed](https://liken.sh/sqlite/docs/guides/safe-writes/#when-the-site-changed).

The agent treats a row that has no version in the same way. A program wrote it with
the triggers disabled, or the disk lost the version. The `Event` is then
[`WrittenWithoutTriggers`](#the-other-events-of-a-databasecopy).

The copy whose disk damaged the row gets the `Event`
[`DamagedRowsFound`](#the-events-about-damage), also when a whole version
replaced the row at once. So check the disk of that node.

The agent's log names the table and the key of each damaged row. This command
searches the logs of all nodes, and prints the pod in front of each line:

    kubectl -n liken-system logs -l app=sqlite-operator-node -c agent --prefix --tail=-1 \
      | grep 'The copy has an alert.*kind=Doubtful '

### A damaged log

SQLite writes new edits to the log `database.sqlite-wal` first. When a part of the
log is damaged, SQLite stops reading there. It ignores every edit after that place,
and gives no error. The agent reads those edits when it opens the file:

- **An edit with a right checksum** comes back whole, with one exception below.
- **An edit without one** comes back only when the agent knows that edits are
  missing that were already safe on the disk. Otherwise it stays out, because nobody
  can tell whether the program finished its commit. The agent adds the checksum about
  a second after the commit. So this is about the last second before the agent
  stopped, and about edits that programs made while it did not run.
- **A deletion without one** does not come back.
- **An edit in the damaged part itself** can only come from another node.

After a restart of the machine, the agent cannot always tell damage from a power cut.
When it cannot, and does not know that edits are missing that were already safe on the
disk, no edit from after that place comes back, not even one with a right checksum.
The log then normally stays on the node.

When the `Event` [`LogDamaged`](#the-events-about-damage) is there, some rows of a
commit of this node can be back without the others. A power cut can cause this too, in
rare cases, because the agent cannot always tell it from damage. Without that `Event`,
a power cut or the end of a program leaves each commit there with all its rows or not
at all.

`LogDamaged` also says how many edits are back. After a power cut or the end of a
program during a commit, the `Event` is normally
[`EditsOfAPowerCut` or `EditsPossiblyLost`](#the-other-events-of-a-databasecopy), or
there is none.

Without a right checksum, the agent cannot always tell whether the contents of a row
and its version are from the same edit. So such a row comes back as doubtful, and any
whole version from another node replaces it. This is the same after the repair of a
damaged database file.

The table `liken_lost` can then have too much. When the agent found two contents of
one row, the one with the latest change number is in the row, and the other one is in
`liken_lost` with the reason `LostDamaged`. It can be an edit that a later edit had
already replaced, and the agent cannot tell this from a real loss. So do not read
these records as a list of real losses. Compare them with the rows.

The time of these rows and records is below zero, as for all doubtful contents. Its
absolute value is normally the time at which the agent found the damage. Here it is
the time of the newest edit that the agent found among them, or the time of the
repair when none of them has a time that can be right.

## A damaged row that no other node has

A disk can damage a new row before any other node has it. Nobody has the true
contents then. The damaged contents stay in the row, every node gets them, and
the row is doubtful on every node. The condition `Damaged` of every copy is
then `True` with the reason `RowsDamaged`. A program that reads the row is not
told.

The row stays doubtful until a program writes it, or until a node comes back
that has a whole version. So when a node is away, bring it back first. Then
look at each row that is still doubtful. This query lists those of the table
`plays`. Run it for each of your tables, on any node that is connected to the
others, also when the log no longer has the line:

```sql
SELECT id, liken_dead AS deleted,
  datetime(abs(liken_at) / 1000, 'unixepoch') AS repaired
FROM liken_sync_plays
WHERE liken_at < 0;
```

`id` is the primary key of `plays`, and `repaired` is when the agent found the
damage, except after [damage to a log](#a-damaged-log). A program can run the query, and so can the
[`kubectl` plugin](https://liken.sh/sqlite/docs/guides/install/#the-kubectl-plugin). For each row:

1. Read the row, and decide whether its contents are right.
2. If they are right, write the same contents again, for example with
   `UPDATE plays SET position = position WHERE id = 'film-1'`. This makes a
   normal edit of them, and the row is no longer doubtful.
3. If they are wrong, write the right contents, or delete the row. Take them
   from the program, from the
   [lost edit records](https://liken.sh/sqlite/docs/guides/troubleshoot/#an-edit-is-gone), or from a
   [backup](https://liken.sh/sqlite/docs/guides/back-up-and-restore/#copy-the-rows-into-a-database).
4. When `deleted` is 1, the damaged version is a deletion. Insert the row with
   its right contents. If it should stay deleted, then delete it again.

## The Events about damage

* **`DamagedRowsFound`**: the contents of some rows did not match their
  checksum. The message has the table and the number of rows. The agent
  [looks for a whole version of each](#what-happens-to-a-damaged-row). Check the
  disk of this node.
* **`CopyDamaged`**: SQLite found that the file is damaged. The agent put a
  copy of it into `kept/`, saved the rows that it could read, the newest
  edits first, and takes the others from the other nodes. The message has the
  number of rows that are back, and of those that were found and not taken.
  It also says when the damaged file stays on the node, because it can have
  edits that did not come back. See
  [The damaged files that stay](#the-damaged-files-that-stay). When it says that
  the agent stopped after 10 minutes, the rest was not read. Check the disk of
  the node. When it
  happens again, replace the disk.
* **`LogDamaged`**: a part of the log was damaged, and the agent read the edits after
  that place. The message says how many are back whole, and how many are back as
  [doubtful](#a-damaged-log). These edits can be missing:
  - The edits in the damaged part, when no other node has them. The agent cannot count
    all of them, so some can be missing also when the message names no number.
  - The edits after it that did not come back. The message has a number when there are
    some. There can be more, so it says "at least".

  When the damaged log can still have some of them, it stays on the node. When the
  message has a path in `kept/`, `SafeToRemove` is `False` while the log is there. See
  [A log without a database](#a-log-without-a-database). When the message says that the
  agent could not read all of the log, it reads the log again later. Check the disk of
  the node.
* **`ChecksumsLost`**: the agent could not read its list of the checksums of the last
  edits. It needs the list only for edits that left this node before their checksum
  was in the database. When a power cut or the disk damaged one of these rows,
  nobody can notice it. Check the disk of the node. When no `UncheckedRows` follows,
  no row needed the list, and nothing is unchecked.
* **`UncheckedRows`**: this comes after `ChecksumsLost` when there were such rows. The
  message has the table and their number. The copy goes on with them as they are, and
  sends them to the other nodes. The agent finds damage that comes after this, but
  not damage from before it. Compare the last edits of the programs on this node
  with what the programs know.
* **`DamageNotConfirmed`**: SQLite reported damage, and a second read of the
  whole file found none. The copy keeps its file. When SQLite reports
  damage again within an hour, the agent repairs the file. Check the disk
  of the node.
* **`DamagedFileNotKept`**: the file is damaged, and the agent cannot keep a copy
  of it. It changes nothing, and waits for you. See
  [A damaged file that cannot be kept](#a-damaged-file-that-cannot-be-kept).
* **`IndexesNotChecked`**: three
  [checks of a table and its indexes](https://liken.sh/sqlite/docs/reference/metrics/#lost-and-damaged-rows)
  in a row did not reach their end. The table waits for its next turn, about a
  day later, and until then nobody looks for damage in its indexes. A query that
  uses a damaged index can miss rows. The message has the table and the last
  error. Look whether the agent has enough memory, and check the disk of the node.
* **`LostRecordDamaged`**: a lost edit record was damaged. Another node that
  has the record sends it again. Until then, a row with the reason
  [`LostUnreadable`](https://liken.sh/sqlite/docs/concepts/conflicts/#a-lost-edit-is-recorded) is in
  its place. When no node has the record, nobody can read the lost edit any
  more, and that row stays for 30 days. Check the disk of the node.
* **`SavedFactsUnreadable`**: the agent could not read the small file in
  which it saves what it knows about the copy, and makes it again. The rows
  are not affected. Until the copy has compared with the other nodes, it
  does not count for a `catchUp` of any node. Check the disk of the node.

### The damaged files that stay

A damaged file that the agent put aside is in `kept/` in the
[directory of the copies](https://liken.sh/sqlite/docs/guides/install/#choose-the-directory-of-the-copies),
in a directory with the name `<time>.<uid>.<ending>`. `<uid>` is the UID of the
`Database`. The ending says what the agent knows about the file:

| Ending | What it means | When it goes |
|---|---|---|
| `unread` | The agent has not read the whole file yet. It tries again after an hour, then after twice as long each time, up to a day, and after each reboot. | The agent does not delete it before it has read it. |
| `incomplete` | The agent read the file, and some edits in it may not have come back. Or the file was older than the last one here, so other edits are missing. | The agent never deletes it. |
| `damaged` | Everything in the file came back. | After 30 days, or earlier when the disk is short of space. |

When the `Database` is deleted, all three go with its copies
[after 30 days](https://liken.sh/sqlite/docs/guides/back-up-and-restore/#a-database-that-was-deleted).

While a file with the ending `unread` or `incomplete` is on the node,
`SafeToRemove` of the `DatabaseCopy` is `False` with the reason
`DamagedFileNotRead`, and the message names the directories. It can also name a file
`database.sqlite-later-` with numbers, next to the database. That is a damaged log
that the agent has not read to the end. Leave it there, because the agent reads it
again. For a directory, decide whether somebody needs the edits. When it has no
`database.sqlite`, go to [A log without a database](#a-log-without-a-database).
Otherwise:

1. Look for the rows that did not come back. Copy the directory out of the node,
   and keep one copy of it that you never open, because SQLite can delete the log
   when it closes a database. Write the rows that are still readable to a new file,
   as below. Edits can be missing there too. Take those from what the program knows.
2. Write the rows that you need to the database.
3. Delete the directory on the node. `SafeToRemove` can then be `True` again.

This is the command for step 1, with the `sqlite3` shell:

```sh
sqlite3 <damaged file> .recover | sqlite3 recovered.db
```

Some builds of the shell don't have `.recover`. The `sqlite3` package of
Debian has it.
The output `defensive off` is normal.

**A table in `recovered.db` can be empty although its rows are there.** When a page
that leads to the rows is damaged, SQLite does not know which table they belong to.
It then puts them into the table `lost_and_found`:

- `nfield` is how many columns the row has. No column has the name of the table, so
  tell two tables with the same number of columns apart by their contents.
- `c0`, `c1`, and so on are the columns in the order of the `CREATE TABLE` statement.
  In a table `WITHOUT ROWID`, the columns of the primary key come first.

For the table `plays` with the two columns `id` and `position`, this query shows them:

```sql
SELECT c0 AS id, c1 AS position FROM lost_and_found WHERE nfield = 2;
```

A row in `recovered.db` can be an older version, or one that a program deleted
later, because the last edits in the log can be missing. So compare each row with the
database and with what the program knows before you write it back.

#### A log without a database

A directory with the ending `incomplete` can have only the file
`database.sqlite-wal`. It is a [damaged log](#a-damaged-log) from which some edits did
not come back. `.recover` does not help here, because it needs the database.

Nothing on the node says which edits these are. So compare the rows that the programs
of this node wrote before the damage with what the programs know, and write the
missing ones again. `<time>` in the name of the directory is when the agent put the
log there, in seconds since 1970. The contents of an edit can still be readable in
the log. This searches it for the key `film-1`:

```sh
LC_ALL=C grep -a -o '.\{0,80\}film-1.\{0,80\}' database.sqlite-wal | cat -v
```

The log also has older edits, and ones whose commit never finished. When nobody needs
the edits any more, delete the directory on the node. `SafeToRemove` can then be
`True` again.

A directory with a database can also have files with the name `database.sqlite-later-`
and numbers. Each is a copy of a damaged log, and can have edits that are nowhere
else. Keep them as long as the rest of the directory.

### Look at the file of a copy

While the agent runs, read the copy with the
[`kubectl` plugin](https://liken.sh/sqlite/docs/guides/install/#the-kubectl-plugin), or in a pod that
mounts the database.

**Do not open `database.sqlite` on the node with another program while neither the
agent nor the CSI plugin runs there.** That program is then the only one that has
the file open. When it closes the file, SQLite moves the log into the database and
deletes the log. If the log is damaged, this can replace newer pages of the database
with older ones, and committed edits can be lost.

Copy `database.sqlite` and `database.sqlite-wal` together to another directory
instead, and open the copy.

## The other Events of a `DatabaseCopy`

* **`WentBack`**: the file is older than the last one on this node, for
  example because a snapshot of a virtual machine was restored. The copy got a new
  `site`, and takes the newer rows from the other nodes. Edits that only
  the newer file had are lost. If the node ran with the old file for a
  while, edits that its programs wrote in that time can be gone too, even
  after a durable answer and without a record. So can earlier edits that the old file
  lacks, when a program on this node wrote the same row again. Compare the rows that
  the programs wrote since the old file was made with what they know. See
  [An old file came back while the node runs](https://liken.sh/sqlite/docs/guides/back-up-and-restore/#an-old-file-came-back-while-the-node-runs).
  The message "The copy lacks a row that it had" can also mean that the disk
  lost a row together with its version. The row comes back when another node has it,
  and is lost when none has. Check the disk of the node.
  When a damaged log is the reason, the `Event` is
  [`LogDamaged`](#the-events-about-damage) instead. This is also so when somebody put
  an old file there and its log is damaged. So after you restored a file, do the steps
  for [an old file](https://liken.sh/sqlite/docs/guides/back-up-and-restore/#an-old-file-came-back-while-the-node-runs)
  also when only `LogDamaged` comes.
  Damage to the history of a row can look the same. The new `site` does no
  harm then, and nothing is lost by it. In all these cases, a program that
  waits gets
  [`SiteChanged`](https://liken.sh/sqlite/docs/guides/safe-writes/#when-the-site-changed). If nobody
  restored an old file, check the disk of the node.
  The message is another one when somebody deleted the files under `copies/`:
  "The files of the copy are gone". The copy then fills from the other nodes,
  and edits that only the old files had are lost.
  A third message says that another node has edits of this copy that the copy
  lacks. That usually means that the file is an older one too.
  A fourth one comes after the repair of a damaged file that had fewer edits than
  the agent had already seen, such as a file without its log. Edits that only the
  newer file had are lost. After a power cut or a crash of the node, the agent may not
  notice that the edits of the last 10 minutes before it are missing.
* **`PageSizeNotChanged`**: the file kept the size of its pages, although
  `spec.pageSize` of the `Database` is another one. The message has the reason, such as a
  full disk. Nothing is lost, and the copy works as before. The agent tries again after the
  next pod that mounts the copy, and when it restarts.
* **`EditsPossiblyLost`**: the end of the log has edits that are not in the copy. It
  looks as if a program ended during a commit, and then nothing is lost, because that
  commit never finished. A damaged log can look the same. Then edits that no other
  node has can be missing. So when no program ended before the agent opened the file,
  compare the last edits of the programs on this node with what the programs know. The
  number in the message can be too low.
* **`EditsOfAPowerCut`**: the machine stopped before the last edits were on the disk,
  and they are gone. A program that
  [waited until its edits were durable](https://liken.sh/sqlite/docs/guides/safe-writes/) lost nothing. A
  program that did not wait can have lost its last commits, and nothing tells the
  program. The number in the message can be too low.
* **`SameStamp`**: two different edits have the same number. This
  happens when a file went back in time and the agent did not notice it
  at first. One edit won on every node, and the other one is in
  `liken_lost` with the reason `LostSameStamp`. Look at the row, and
  decide which contents are right.
* **`FutureStamp`**: a row has a time more than a day in the future.
  Correct the clock of the node that wrote it. Until that time has
  passed, the row wins against every edit that did not see it. To
  replace it, write the row again on a node that has it.
* **`WrittenWithoutTriggers`**: a table had rows that no trigger saw. A
  program added them with its triggers off, or the key of a row was
  damaged. The agent makes each of them a
  [doubtful row](#what-happens-to-a-damaged-row). Every node gets them, and
  any other version of the same row wins against them. The condition `Damaged`
  is `True` until a program writes the rows or another version replaces them. The
  message has the table and the number of rows. Find the program, and
  leave the triggers on. Then write the rows that are right again. When no program does this, check the disk.
* **`RowTooLarge`**: a row is too large to be sent, so it stays on this
  node. The statement that writes such a row normally fails, so this
  needs a program that turned off the triggers. Make the row smaller.
* **`SchemaRefused`**: see
  [A copy is not ready](https://liken.sh/sqlite/docs/guides/troubleshoot/#a-copy-is-not-ready).

## Replace a failed disk

1. Drain the node, and check `SafeToRemove`, as in
   [Before you erase or remove a disk](https://liken.sh/sqlite/docs/guides/place-the-copies/#before-you-erase-or-remove-a-disk).
   When it does not become `True`, some edits can be only on this disk, and are
   lost with it. The column `Unsent` has their number, as far as the agent
   knows it. While the copy is closed, `SafeToRemove` stays `False`. So if the
   disk still works at times, wait until the copy was open long enough to send
   its edits.
2. Power the machine off, and replace the disk.
3. Start the machine, and uncordon the node. The first pod that mounts the
   database makes a new copy, and the other nodes fill it.

`DiskFailed` can stay `True` for about 25 hours on the new disk, because the
`DatabaseCopy` still has the error of the old one. That is no new error.

To replace only the copy, for example when you cannot change the disk now, make
a new file on the same disk. Deleting the `DatabaseCopy` is not enough on a
durable node, because the agent makes the object again and keeps the copy.
Follow the steps for
[an old file](https://liken.sh/sqlite/docs/guides/back-up-and-restore/#an-old-file-came-back-while-the-node-runs),
which also need `SafeToRemove`. The old file stays under `kept/`, so the new one
does not get its bad sectors. A disk with bad sectors often gets more of them,
so replace it when you can.
