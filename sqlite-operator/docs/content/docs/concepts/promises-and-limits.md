---
title: What is promised
weight: 30
---

# What is promised

This page says what you can rely on, what can be lost and when, and the
limits that are known.

## The promises

**The copies agree.** When the nodes can reach each other and the
programs stop writing, every copy ends with the same rows. This does
not depend on how long a node was away.

**A write does not wait for the network.** A commit succeeds when
SQLite can write to the disk of the node.

**A durable edit survives.** When the agent answers that an edit is
durable, `spec.durable.copies` durable nodes have it on their disks.
The edit then stays in its row until a later edit replaces it, or it is
in the lost edit records for 30 days. The promise holds while fewer than
`spec.durable.copies` of the durable disks are lost. A program gets this
answer only when it asks, as
[Wait until a write is safe](/docs/guides/safe-writes/) shows.

**A lost edit is recorded.** When an edit replaces one that it did not
know of, every node records the loser for 30 days. The last section of
this page has the exceptions.

**`SafeToRemove` means that nothing is lost.** When this condition of a
`DatabaseCopy` is `True`, `spec.durable.copies` other durable nodes have
every edit and every lost edit record of that copy, and no pod mounts it. For a
durable copy, this is true for the moment at which the agent looked. While programs
write on other nodes, their edits can rely on this copy a moment later. So
[stop the programs that write](/docs/guides/place-the-copies/#before-you-erase-or-remove-a-disk)
before you take its disk away.
When another durable node loses its power, the condition can still
[count that node for about 30 seconds](/docs/guides/place-the-copies/#does-the-disk-come-back).
The condition `SafeToEvict` promises less, and
[is for a node that keeps its disk](/docs/guides/place-the-copies/#does-the-disk-come-back).

## What is not promised

**A commit is not durable by itself.** It is in the file of one node.

**Another node does not see a write at once.** A program that moves to
another node can find an older state there. It can ask the agent to
[catch up](/docs/guides/safe-writes/#read-your-writes-on-another-node)
first.

**A transaction does not arrive whole.** On the node of the program, it
is a normal SQLite transaction. On another node, its rows can arrive at
different times.

**Edits do not arrive in their order.** Another node can have a new row of a node
before an older one of the same node. See
[Follow the changes](/docs/guides/follow-changes/#the-rules).

**An edit can lose.** See [Conflicts](/docs/concepts/conflicts/).

## What a durable answer does not say

A durable answer counts disks. Its lists `overwritten` and `unnamed` say
which edits lost, with these exceptions:

- **The edit lost more than 30 days ago.** Its record is gone then, and the
  answer is `durable` with nothing in `overwritten`. Ask soon after the
  commit.
- **The edit has already lost on another node, and this node has not heard of it.**
  The answer names what this node knows. When the news arrives, the edit is in the
  [lost edit records](/docs/concepts/conflicts/#a-lost-edit-is-recorded).
- **`spec.durable.copies` is 1.** When the program runs on a durable node, the
  answer waits for no other node. It cannot know that the edit has already
  lost on one.
- **The program asked again after a change of the `site`.** The answer may not
  name an edit that lost to a later one in the meantime. See
  [When the site changed](/docs/guides/safe-writes/#when-the-site-changed).
- **The disk lost the row together with its version before the program asked.**
  Nothing on the disk says then that the row was there. Until the agent
  notices the loss, an answer neither names nor counts the row. Afterwards, the
  program gets `SiteChanged`. This can happen between the commit and the `wait`,
  or at any time before a late question. Ask soon after the commit.
- **The disk loses such a row while the program waits, and the `wait` is for more
  than 256 rows.** When the agent notices the loss first, the `wait` ends with
  `SiteChanged`. Otherwise the answer counts the row in `unnamed` only when it is
  one of the first 256 that were in the table when the program asked. An edit that
  lost to another one is named or counted for a `wait` of any size.
- **The transaction changed nothing, and the node has an older schema.** The
  answer does not name a row that lost to one which this node cannot take yet. See
  [While a node has the older schema](/docs/guides/change-the-schema/#while-a-node-has-the-older-schema).

When somebody wrote the row on top of your edit and that later edit lost, your
row is in the list too, on whatever node the later edit was made. A version is
a whole row, so your value is gone with it.

The list can also name too much:

- The later edit could have replaced your value on purpose before it lost.
- When many edits on top of each other lose together, a row can be named to
  programs that wrote other rows on this node at about the same time.

So read each row in the list again, and compare it with what you want it to be.

After damage to a row, there is no list. Everybody who waits for an edit that
this node made before gets the error
[`SiteChanged`](/docs/guides/safe-writes/#when-the-site-changed).

## What can be lost, and when

| What happens | What is lost |
|---|---|
| A node loses power | With `PRAGMA synchronous = FULL`, no commit. It is the default of SQLite, and some libraries change it. With `NORMAL`, the commits of the last moments that were not on the disk yet. No other node has those, because an agent sends an edit only after it is on the disk. |
| The disk of a node fails | The unsent edits of that node: the ones that no other node had confirmed. With a working network, those are the edits of the last moment. On a node that was cut off, they are all the edits since then. |
| As many durable disks fail as `spec.durable.copies` | The edits that only those disks had, even the ones that were reported as durable. |
| Two nodes edit one row at the same time | The older edit leaves the row. Its record stays for 30 days. |
| A program deletes or overwrites the wrong rows | Those rows, on every node, within about a second. Replication is not a backup. See [Back up and restore](/docs/guides/back-up-and-restore/). |
| Somebody deletes the `Database` | Nothing while a pod still uses it: the `Database` stays in `Terminating`, the copies go on replicating, and no new pod can mount it. When the last pod is gone, the copies go too. A `Database` that is created again with the same name is empty. Each node keeps the old files for at least 30 days, so that you can [bring the rows back](/docs/guides/back-up-and-restore/#a-database-that-was-deleted). |
| The disk of a node is full | Nothing that was committed. New writes on that node fail, and it stops taking the edits of the others. |
| A disk damages the database file, and the agent cannot keep a copy of the damaged file, for example because the disk is full | Nothing by itself. The copy stays closed, and the agent waits. The edits that only this file has are lost only when the disk cannot read them any more, or when a person deletes the file. [What to do](/docs/guides/damaged-copy/#a-damaged-file-that-cannot-be-kept). |
| A disk damages a row that no other node has yet | The true contents, because nobody else has them. If another node has an older version of the row, that one comes back, and the damaged contents go to `liken_lost`. If no node has one, the damaged contents stay and the row is doubtful on every node, until a program writes it or a node comes back that has a whole version. [What to do](/docs/guides/damaged-copy/#a-damaged-row-that-no-other-node-has). |
| A machine starts from an old disk image | The edits that only the replaced disk had. |
| An old database file comes back while the node runs: a snapshot of a virtual machine is restored with its memory, or somebody copies old files into the directory | The edits that only the newer file had. Also edits that programs on that node write *after* the old file came back, until an agent notices it. And edits that they made *before*, when the old file lacks them and a program on that node writes the same row again. All of these can be gone even after a durable answer, and without a record. [How to avoid this](/docs/guides/back-up-and-restore/#restore-the-disk-of-a-node). |
| A node is away for weeks | Nothing. It catches up when it returns. Its own edits from that time can lose conflicts, and are then recorded. |

A durable node that lost its disk and has not come back yet still
counts for the edits that it confirmed before. Another node learns of
the loss only when it reaches that node again. So while a durable node
is out of reach, a durable answer can count a disk that no longer has
the edit.

When a disk damages a database file, the agent keeps the damaged file
aside and makes a new one, and the other nodes send the rows again.
Only the unsent edits of that node depend on what can be read from the
damaged file. The agent reads the rows that are still whole, also when
the indexes are gone. It gets fewer of them back when the end of the file
is cut off and the write-ahead log is missing too.

While a connection to another node still catches up on older edits, it can
miss a row that damage to an index hides in that time, until the connection
has caught up, and at most until the daily check of the indexes.

## The limits

**A row** can have at most 1 MiB of text and blobs, its key included.
The statement that writes a larger one fails.

**A write does more work than in a plain SQLite file**, because the
version of each row is written too. How much you notice depends on the
write:

- With `PRAGMA synchronous = FULL`, a commit waits for the disk. A commit
  of one row then takes little longer than in a plain file, if the program
  [keeps its prepared statements](/docs/guides/add-a-database/#keep-prepared-statements).
  With a statement that is compiled for each commit, it can take twice as
  long or more.
- With `NORMAL`, a commit does not wait for the disk, and the extra work
  is a larger part of its time.
- A transaction that inserts very many rows takes several times as long as
  in a plain file. One that updates very many rows can take more than ten
  times as long.

**A program that writes without a break can be faster than the other nodes**, for
example during a large import. After some seconds, its own edits become durable only
when it slows down or stops. Nothing is lost by this, but until then the disk of its
node can be the only one that has them. So a large import should
[wait until its edits are durable](/docs/guides/safe-writes/) from time to time, for
example after each few thousand rows. Single edits of other programs still become
durable during the import, but later than usual.
[A wait during an import](/docs/guides/safe-writes/#a-wait-during-an-import) has the
exceptions.

**The agent needs memory on each node.** For normal work, plan for about 100 MiB with
one database. For each further database that gets edits, from this node or from
another one, expect about 25 MiB more. That is an estimate for small rows. Large rows
need more, so watch the memory of the agent when several databases get many edits at
the same time. A database that gets no edits needs hardly any. The size of a database
changes little.

The check and the repair of a damaged copy need more memory for a while. So set no
memory limit near these numbers: an agent that is killed during a repair has to start
it again. The memory of the container can look much larger in a metric, because it
includes the cache of the database files. The kernel takes that cache back when it
needs the memory.

**A schema** can have at most 128 KiB, and can only grow.
[Change the schema](/docs/guides/change-the-schema/) lists what it can
have.

**Deleted rows** keep their version, without the contents, for the life
of the `Database`. A table with many short-lived rows grows forever. To
start again, create a new `Database` and copy the rows that you need.

**A copy never leaves a node by itself.** A node on which a pod once
mounted a database keeps the copy and takes every edit, until the
`Database` is deleted or you
[remove the copy](/docs/guides/place-the-copies/#remove-a-copy-from-a-node-that-stays).
Limit the pods to a few nodes with a `nodeSelector` when the database is
large.

**A deleted `Node` or `DatabaseCopy` must be gone.** Delete one only when
the machine is off, or when its disk is erased. The exception is a node
that is `Ready`, whose agent
[removes its copy](/docs/guides/place-the-copies/#remove-a-copy-from-a-node-that-stays)
itself. Otherwise a `catchUp` on another node can miss a durable edit until
the machine is connected again.
[Power it off first](/docs/guides/place-the-copies/#power-it-off-first)
explains this.

**The pods of a node share one file.** A pod that keeps a write
transaction open blocks the writes of the others on that node, and the
edits that arrive from other nodes. A pod that writes into the file
without SQLite can damage the copy of that node. The other nodes then
repair it. Mount the volume read-only in a pod that only reads.

**Access is for the whole database.** Each pod that can mount a
`Database` can read all of it, and write all of it unless the mount is
read-only. A person who may create a pod in the namespace can mount it.
The agents trust each other for every database of the cluster, so a
person who controls one node can read and change all of them.

**A change with the triggers off is not an edit.** The agent finds it only
when it reads every row again, about once a day. It then treats the row as
[a damaged one](/docs/guides/damaged-copy/#what-happens-to-a-damaged-row).
When another node has a version of the row, that version comes back. When none
has one, as for a row that was added, every node gets the row as it is. The same applies to a program that writes to the file
with other means than SQLite, which can also damage the file.

## The exceptions of the lost edit records

A lost edit has no record in these cases:

- **A file that went back in time without notice.** Each edit has a
  number, and an old file makes the node use some numbers a second time.
  When another node made an edit on top of the first use, that edit seems to
  cover the second one too. So the later edit of this node is dropped with no
  record. A new edit of this node can also seem to cover an earlier one of the same
  row that the old file lacks. The earlier edit is then replaced with no record, on
  every node. No copy can tell these cases apart. The guide about
  [backups](/docs/guides/back-up-and-restore/#restore-the-disk-of-a-node)
  says what brings an old file back, and what to do.
- **A disk that ignores a sync.** Some disks report that data is
  written when it is not. After a power cut, such a disk can lack what
  the agent has already promised.
- **A damaged log, and a program that writes before the agent has read it.** While
  the agent and the CSI plugin do not run, for example during an update of them, a
  program can open the database after a disk damaged a part of its log. SQLite then
  leaves out the edits after that part, and new edits get their numbers. An edit of
  another node can then be dropped without a record. When the new edits cover all of
  the old ones, nobody notices the damage either. This needs a disk that damages the
  log in just that time, and a program that had closed the database.
- **A row that was damaged before the agent computed its checksum.** The
  agent does that before the edit leaves the node, normally moments after the
  commit. It takes longer while the agent does not run. Nothing can show that the
  contents were different before.
- **A row that lost its checksum again.** An old file, or a disk that ignores a
  sync, can bring back a row as it was before it had its checksum, although the edit
  has already left the node. When its contents are damaged after that, nothing in the
  row shows it. If another node still has the true contents, the `Event`
  [`SameStamp`](/docs/guides/damaged-copy/#the-other-events-of-a-databasecopy) comes.
  If no node has them, nobody is told.
- **An edit on top of a damaged row.** Each row has a history of the
  edits that it was written on top of. When the disk of a node damaged
  that history, and a program there writes the row before the agent finds
  the damage, the new edit takes the damaged history over. It can then
  claim to have seen an edit of another node that its writer never saw,
  and it replaces that edit without a record.
- **A row that disappears together with its version.** When a disk loses both, the
  agent finds that when it next writes to that part of the table or compares it with
  another node, and at the latest within about a day. Until then the row is missing on
  this node, also for a program that caught up. A program that catches up on another
  node can miss it too, when that node reaches this one but not a node that still has
  the row. The damaged copy then gets a new `site`, and the row comes back
  when another node has it.
- **A second damage to a doubtful row, in its time.** Normally the first
  doubtful version stays when a disk damages the row again. When the damage
  changes the time of the version too, and the clock of that node is behind,
  the second one can replace the first on every node. Nobody knew whether the
  first one was true.

A record can also appear a second time. A node that was away for more
than 30 days can notice a loss again that the others have already
forgotten, and the record then stays for another 30 days.
