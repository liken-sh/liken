# Design

`sqlite-operator` gives the pods of a cluster a replicated SQLite
database. Every node that uses a database keeps a full copy in an
ordinary SQLite file. A pod reads and writes the file of its own node
through any SQLite library, and the nodes send each other the changed
rows. No node is a leader, and no central service holds the data. A
write succeeds as long as the node's own disk accepts it.

Proposed on 2026-12-24. The plans in `completed/` build it, and no drill
on a cluster has run.

## Why this exists

Kubernetes has no storage that every node can write while the nodes
are apart. A `PersistentVolume` belongs to one node or to a storage
service, and a database server is a central service.
`library-operator` uses Corrosion for this. Corrosion records which
versions a peer sent, and does not compare what each copy contains. A
peer that answers a request for an old version with only the cells it
still has makes the receiver record that version as complete. The rows
that were missing stay missing, and nothing reports them. This design
compares the contents of the copies instead.

## How a person uses it

```yaml
apiVersion: sqlite.liken.sh/v1alpha1
kind: Database
metadata: {name: progress, namespace: media}
spec:
  schema: |
    CREATE TABLE plays (
      id TEXT NOT NULL PRIMARY KEY,
      position INTEGER NOT NULL DEFAULT 0
    );
  durable:
    copies: 2
    nodeSelector: {matchLabels: {example.com/durable: "true"}}
```

A pod joins with an inline CSI volume of the driver `sqlite.liken.sh`
and the attribute `database: progress`. The volume contains
`database.sqlite` and the socket `notify.sock`.

## What comes from Linux and Kubernetes

- Linux and SQLite: file locks between the containers of a node,
  inotify, Unix sockets, bind mounts, `fdatasync`, file permissions,
  the boot ID, and TLS 1.3.
- Kubernetes: a `DaemonSet`, an ephemeral CSI volume, a headless
  `Service` and its `EndpointSlice`s for the list of peers, pod
  certificates, a `Deployment` and a `PodDisruptionBudget` for the
  durable copies, conditions, and `Event`s.
- This component: the triggers that stamp a changed row, the rule that
  merges two copies, the comparison that finds differences, and the
  answer to "is my write safe?"

## The parts

One Go module, with these packages:

- `replica/`: the replication logic. It has no goroutine, clock,
  socket, or file. It receives an event, reads and writes a store
  through an interface, and returns the messages to send. The same
  events always give the same result.
- `replica/simulate/`: the simulator and the planted bugs.
- `store/`: the SQLite implementation of that interface: the schema
  checks, the triggers, and the repair of a damaged row.
- `peers/`: the links between the agents, with mutual TLS and a queue
  for each node.
- `mounts/`: the protocol between the CSI plugin and the agent.
- `sqlite/`: the Go types of the API.
- `package main`: the agent, the CSI plugin, the operator, and the
  keeper, as subcommands of one program.

## The version of a row

A table is identified by its name, and a row by its table and its
primary key. The version of a row is:

- `at`: milliseconds since the Unix epoch. A new edit has
  `max(clock, at of the edit it replaces + 1)`.
- `site`: a random positive 63-bit integer that names one copy during
  one boot.
- `n`: the value of the copy's change counter at the edit. The counter
  increases with each local edit and each merged row, and never goes
  back.
- `lo` and `past`: the edits that this one was written on top of. The
  current run is the edits `lo` to `n` of `site` on this row. `past`
  is the earlier runs, oldest first, each as `site lo n;`. At most
  seven earlier runs are kept, and the oldest is dropped first. The
  run continues only when the edit below it has the same site and a
  lower `n`. A file that went back in time can give an edit a lower one,
  and that starts a new run.
- `dead`: whether the row is deleted. A deleted row has no contents.
- the contents: the value of each column that is not in the key.

A version never changes after it is written. A merge replaces a
version with another and never combines two. When versions are combined,
the history says that an edit was seen when nobody saw it.

Two versions compare by `at`, `site`, `n`, `dead`, and then the
checksum. The greater one wins, on every node, in any order of
arrival. The loser was seen if its `site` and `n` are inside a run of
the winner. If it was not seen, two nodes edited the row at the same
time, and the losing edit is recorded. A history that lost its oldest
run can report an edit as lost when it was seen. It never misses one.

### The encoding

The encoding is the input of the checksum and the format on the wire,
so it cannot change without a new protocol version.

- An unsigned integer is a varint, and a signed one a zigzag varint.
  A string or a blob is its length and its bytes.
- A value is one byte of type (null, integer, real, text, blob) and
  its payload. A real is the eight bytes of its IEEE 754 form,
  big-endian, and a negative zero is a zero. In a key, a real that
  equals a 64-bit integer is that integer, because SQLite finds the two
  keys equal.
- A row is the table's name, the key's values in the order of the
  key, `at`, `site`, `n`, `lo`, the runs of `past`, `dead`, and the
  columns as pairs of a name and a value, sorted by name.
- A column whose value is the same as its constant default is left
  out. So a new column does not change the encoding of an old row,
  and two nodes with different schemas still agree on it.

The checksum is the first 16 bytes of the SHA-256 of that encoding.

## Capture

For each table the agent makes a shadow table, `liken_sync_<table>`,
with the key's columns, `liken_seq`, `liken_at`, `liken_site`,
`liken_n`, `liken_lo`, `liken_past`, `liken_dead`, `liken_sum`,
`liken_sealed`, and `liken_leaf`. The prefix keeps them apart from the
key's columns. The table has an index on `liken_seq`, one on
`liken_leaf` for the rows that have a leaf, and one on `liken_at` for the
doubtful rows. It has a rowid, unless its key is one integer.
`liken_state` has one row, with the copy's `site`, `seq`,
`sealed_through`, `held_through`, and `whole`.

Generated triggers on insert, update, and delete stamp the shadow row in
the transaction of the app. An update that changes nothing makes no
version, unless the row is doubtful. Then it confirms the contents. It
compares with `IS NOT`, `COLLATE BINARY`, and `typeof`. A change of the
key deletes the old key and writes the new one. The triggers use only
what SQLite has had since 3.24, of 2018. A program with an older library
can neither read nor write the file. The clock is `julianday`, because
`unixepoch('subsec')` gives null before SQLite 3.42. The agent merges
rows on a connection that has its own triggers disabled.

A trigger cannot compute a checksum, so it marks the row as not sealed
and keeps the old checksum, which the fingerprints still contain. The
agent seals the new rows in batches: it writes the checksum, the leaf,
and the mark, and moves `sealed_through`. A
sealed row whose contents no longer match its checksum is damaged, or
was changed with the triggers disabled.

A checksum protects a row only against what comes after it. A program can
hold the write lock for long, so the agent cannot always seal an edit
before it sends it. It therefore computes the checksum of each row that
it sends, and tries to seal the row for 50 ms. When it does not get the
lock, it writes the checksum to a list beside the database, syncs the
list, and then sends. Each later write of the agent seals the rows on the
list first, with the checksum with which they left. So damage that comes
after an edit left is found, in every way in which a row leaves again.

- **Damage before the edit leaves** is not found. Nobody has seen other
  contents by then.
- **A lost list** raises the alert `Unchecked`, with the number of rows
  that have no checksum. The alert also comes when there are none; then
  the agent counts it and posts only the `Event` `ChecksumsLost`, which
  says that the list is lost. The agent seals the rows as they are. It does not
  make them doubtful, because a doubtful version loses to an older whole
  one, and the messages with these edits can be lost too.
- **An older file** can have rows whose checksum was in the newer one.
  They are sealed as they are, too.

A background scrub reads every row again, because two trees that agree
say only that the stored checksums agree.

**The index of the leaves** has the checksum of each row too, so that a
change of one row reads the other rows of its leaf from the index alone.
The index can then differ from its table. Before the agent changes a leaf,
it compares the leaf in the index with the fingerprint in memory. When
they differ, it reads the tables, repairs the index when the tables are
right, and treats a damaged row as above. The fingerprints at a start come from the tables. At the end of a
pass, the scrub compares the fingerprints with the tables, so a checksum
that is wrong in a table alone is found within about a day, also when
nobody writes near it.

**A damaged row becomes doubtful.** The agent gives the contents that it
found a new version with a time below zero, and that version has seen no
other one. The time of an edit is never below 1, whatever the clock
says. So every whole version of the row wins by the normal rule, from
any node and at any later time, and the damaged contents go to the lost
records. The agent compares with its peers at once to find such a
version. A row that a program wrote with the triggers disabled becomes
doubtful in the same way.

When no node has a whole version, the row stays doubtful on every node.
It ends when a program writes the row, or when a node comes back that
has a whole version. Because the version itself says so, the agent
counts the doubtful rows in SQL, and the count is right after a restart.

The true edit can have been newer than the whole version that wins.
Then an older value comes back, the program that made the edit gets
`SiteChanged` if it waits or asks, and the damaged contents are in the
lost records. Wrong contents never replace right ones.

These rules follow from it:

- The time is the time of the repair, counted down. When a disk damages
  a doubtful row again, the first doubtful version wins against the
  second one, so the damage does not spread.
- The copy takes a new site in the transaction that makes the row
  doubtful. The damaged row could be an edit that a program waits for,
  and the program must be told, also when the agent restarts before it
  asks. So the notice has to be on the disk together with the doubtful
  row. The new site also ends the runs of the old one: the next edit of
  the row cannot continue the run of an older version, and claim to have
  seen the damaged one. All the damage that one transaction repairs
  takes one new site. The next transaction takes another one, because a
  program can have read a row and its site in between.
- A row with no version takes a new site too, because the disk can have
  lost the version of an edit. One pass of the scrub takes one site for
  all of them: a program that wrote a million rows with the triggers
  disabled would otherwise end every wait for hours.
- An answer never calls a doubtful row durable without a word. The number
  of a doubtful row is no edit of a program. A wait with one number for
  `from` and `through` names the rows that are doubtful at the answer. It
  also says when a doubtful row got other contents after that number. The
  copy keeps only the number of the last time in memory, and starts with
  the present number, so a wait from before a restart is told once with
  no need.
- A wait with two equal numbers covers the rows of other nodes too. A
  receipt says nothing about those, so a durable node counts for it only
  after a comparison that began after the rows came, or when no such row
  came since the last one. The wait begins that comparison itself. It
  takes one round trip when the two copies are equal.
- An open wait always has a next attempt. After every event, a comparison
  is due with each linked durable node whose proof is still missing and
  that no receipt under way can give. So it does not matter why the last
  proof failed, and a wait ends also while other nodes write all the
  time. The pause between two comparisons that prove nothing doubles from
  5 to 80 seconds.
- An answer counts the edits that left no trace. It reads the rows again
  that were in the table when the program asked. A row that is gone, or
  that has a version which did not see the edit, is counted with no name.
  Numbers that were gone before the question are not counted. In a healthy
  life most old numbers are in no row and no record: a version keeps 7
  runs, a lost record 30 days, and the number of a row from a peer goes
  with its next version.
- A copy that made a doubtful version is not whole, because the row could
  have had a durable edit. It does not count for a program that catches
  up until it has caught up itself. The answer to a comparison says it.
- When a node that has a doubtful version gets a whole one, it compares
  again, because the nodes that have the doubtful one do not know that
  there is a better one.

A program follows changes in SQL, with the rows of a shadow table
whose `liken_seq` is greater than the last one it read. It reads
the rows and its next cursor in one transaction. `liken_seq`
and `liken_dead` are public. The other columns are not.

## The schema

The agent runs the schema in an empty in-memory database and reads the
result from SQLite, so it has no parser of its own. It refuses what
two separated nodes cannot enforce or what replication cannot carry:

- `UNIQUE` outside the primary key, and foreign keys
- a table with no primary key, and a key column that can be null or
  that has a collation other than `BINARY`
- `AUTOINCREMENT`, and an `INTEGER PRIMARY KEY` in a table that is not
  `WITHOUT ROWID`, because SQLite numbers those rows by itself
- generated columns, virtual tables, and triggers
- a name that starts with `liken_` or `sqlite_`

A row has at most 1 MiB of text and blobs, its key included. A trigger
refuses a larger one, so the program learns of it when it writes. Without
the limit, a row that no message can carry would stay on one node and
look like a slow peer.

A new schema can add a table, add a column with a constant default,
and add or remove an index. The operator checks `spec.schema` against
the last accepted schema and writes the accepted one to status. Agents
apply only the schema in status, and each agent checks again that it
only adds. A row that has a table or a column that a copy does not
know stays out of that copy, is counted, and arrives after the schema
does.

## Replication

Nothing leaves a node before it is on that node's disk. The agent
reads the changed rows, runs `fdatasync` on the write-ahead log and
the database, and then sends.

**Push.** The agent sends each local edit to every peer. The last
message of a push has `through`, the change counter in the read
transaction that found no more rows. An edit that lost on this copy
before any peer had it is no longer in its row, so its lost record goes
to the peer before that `through`. A push that stops early has no
`through`, because a row that was edited again has moved to a later
counter and might not have been sent.

**Extra push.** A program that waits for its own edits does not wait
behind an import. The agent sends the rows of open waits again in a push
outside of the stream and its limit. The receipt proves these waits at
that peer, and nothing else: `held_through` stays where the stream has it.
An edit counts by the row in which it was when the program asked, and
never by its number alone, because a version names only numbers of its own
row. So four kinds of waits stay with the stream: a row that the program
wrote two times in the edits that it waits for, a row that another edit
replaced before the push (also a later one, when it never saw the edit),
more than 256 edits, and several rows that do not fit together into one
message of 124 KiB. [Plan 11](completed/11-a-wait-ends-beside-an-import.md)
has the rules. A peer can show such a row before older rows of the same
node. The order of rows between nodes was never promised.

**Receipt.** The peer merges the rows in one transaction, syncs it,
and answers with `through` and the result of each row: held, lost, or
not held. The agent syncs before every message that says what is on its
disk, also when nothing seems new, because a program can commit or run a
checkpoint without a sync and only the kernel knows what is not on the
disk yet.

**A disk can lose a row together with its version.** Nothing in the file
says so, but the fingerprints in memory still have the row. The copy
compares each leaf with them before a transaction changes it, in a
comparison, and after `Rest`. When the checksums are not the same, and not
only in another leaf, the copy takes a new site and is not whole. A row
that is lost while no agent runs leaves no evidence. Another node brings
it back in the next comparison, if one has it.

**Comparison.** Each copy keeps in memory a tree of fingerprints: 256
branches with 256 leaves each. A row belongs to the leaf of the first
two bytes of the SHA-256 of its table and key. A leaf is the exclusive
or of its rows' checksums. Two peers compare the root, then the
branches, then the leaves, then the version of each row in the leaves
that differ, and send the rows that the other side needs. An empty
copy uses the same exchange. Peers compare when they connect, before a
drain, and on a timer. The timer is a backstop for a push that a peer
never received.

[Why a complete comparison has every
row](#why-a-complete-comparison-has-every-row) goes through each way in
which a row could be missed.

**Unsent edits.** An edit counts as unsent until a peer has confirmed
it. `held_through` is the greatest counter through which one peer
confirmed every local edit. It is stored, and it does not depend on
the site, so an edit made before a reboot is still unsent after it.

**Lost records.** A lost record contains the losing version. Its
identity is the checksum of the row and its version, so every node that
finds the loss writes the same record, and a damaged copy of an edit
does not hide the undamaged one. It is stored as the encoding, because
the copy might not know its table yet. It also has the day it was
noticed, and the earliest day wins. Records are compared by day, and
each node drops a day after 30 days. So their removal needs no marker,
and a peer cannot bring back an old one. A node that was away can
notice the same loss again when it returns, which makes a new record
for another 30 days.

One loss has no record. When a program writes on top of a row whose
version was damaged on the disk of its node, the trigger copies the
damaged history into the new edit, because it cannot check a checksum.
The new edit can then claim to have seen an edit that its writer never
saw, and it replaces that edit with no lost record. This can only happen
before the agent finds the damage.

**Deleted rows** keep their version forever.

### Messages that arrive late

The answers of a comparison wait behind the other messages on a link, so
an older message can arrive after a later one. For each thing that a
message changes at its receiver, this is why the order does no harm:

- **The site of the sender** says how the sender is now, so the last one
  has to win. Each message has a number that rises within a session, and a
  message with a lower number than the last one does not change it.
- **The session of the sender.** It names one life of an agent, and the
  mesh promises that no message of an earlier one follows a new hello,
  also when the connection is another one. The number above relies on that
  promise, because it starts again with each session.
- **The rows and the lost records.** The greater version wins in any
  order, and a record is only ever added.
- **What the peer confirmed.** A receipt names its push, and an answer
  its question, and each counts once. Both speak of the disk at the time
  when they were sent. What the peer confirmed only rises, and it goes
  back to nothing with a new session.
- **A row that the peer refused.** The credit stops until a comparison is
  complete. A refusal from before the peer got its new schema costs one
  comparison.
- **Whether the peer is whole.** One question is open at a time, and the
  last question of a comparison asks for this again, with the number of
  losses. So a loss during the comparison shows, also when the peer is
  whole again by then. A later loss takes nothing back that this copy
  received.
- **An announcement** proves that the peer had everything that is here
  now, at the time when it was sent. That is the claim of a comparison.

What a peer had, it can lose later. No order of messages changes that,
and the number of copies is there for it.

### Why a complete comparison has every row

A answers and B asks. T1 is the first `TellRoot` of A. r is a row that the
store of A had at T1, with its checksum, because A seals its rows before
it answers. The tree is the tree of fingerprints in memory. The place of a
row is the leaf that the store has for it.

The claim: when the comparison of B ends as complete, B has r, or a
version that replaced it, or a version that won over it and the lost
record of r.

1. The branch of r is equal in the tree of A at T1 and in the tree of B.
   Then the tree of B has the checksum of r, so B got r.
2. The branch differs, and B asks for its leaves. The leaf of r is equal
   in both: as in 1.
3. The leaf differs. A lists it from its store, and compares the sum of
   the list with its tree. Either r is in the list, or A counts a move.
4. B asks for each listed row that it lacks, and sees when A sends fewer
   than it asked for.
5. B asks the last question after A confirmed every row that B sent. When
   the version of B won over r, A has the lost record of r by then, and
   the last answer lists its day. The last `TellRoot` comes after all lists
   and rows. When its count of moves is not the one of T1, the comparison
   is not complete.

When all branches are equal at T1, there is no second `TellRoot`, and only
step 1 counts.

So r can only be missed when its place in the tree or in the store changes
between T1 and the last list. These can change it on the side of A:

- **Damage that an answer notices**, in a table or in the index of the
  leaves. The sum of the list differs from the tree, and A counts a move.
- **Damage that nobody noticed, with the leaves in memory.** The tree still
  has r in its old leaf, so step 2 leads B there, and A notices it.
- **The same after a rest, and r went to another branch.** A loads the old
  branch, finds another sum, and counts. Loading the new branch finds it
  too. When B never asks for the old branch, it was equal, and step 1 holds.
- **The same, and r moved inside its branch.** The sum of the branch is
  right. The copy keeps a digest of the 256 leaves of each branch when it
  rests, and compares it when it reads them again. The digest depends on
  the order, so A finds the move and counts. A rest alone counts nothing.
- **The scrub and the repair.** Each row that they move counts after the
  commit.
- **A seal.** The leaf is the same, with a new sum. A row in the wrong
  place counts as for the repair.
- **A merge from a third node, or an edit of a program.** The leaf comes
  from the key, so the new version is in the same leaf, and it replaced r.
- **A deleted row** stays as a version, and nothing takes it out of the tree.
- **A restart of the agent of A** is another session, and B drops the
  comparison. Two counts of two sessions are never compared.
- **An update that fails halfway.** The agent has to open the copy again,
  as after a restart.

And on the side of B:

- **A row that the list of B has, and its store does not give any more.** B
  does not send it, and the comparison is not complete.
- **A move of a row, or a leaf whose list differs from the tree.** The
  comparison is not complete.
- **A rest of B in its own comparison.** The digest finds a move here too.
- **A merge, an edit, or a seal.** The new version is greater or later, and
  B sends it on.
- **A restart of the agent of B.** The comparison is gone.

These limits stay:

- A reload in the middle of a write skips the leaves that the write
  touched. A row that damage moved from one of them to another one is not
  counted.
- The disk of B lost r together with its version, and the tree of B still
  has it. Then step 1 is wrong. The next write to that leaf, the next list
  of it, the end of the next scrub, or the next start finds it.
- The contents, the key, or the checksum of r is damaged. Then r is listed,
  asked for, and not sent, and the comparison is not complete. A row with
  an impossible time is not listed, and counts as a move.
- The time of r is damaged to a possible, lower one, and B has an older
  version. B takes its own for the later one, and does not ask. A finds the
  damage when the row of B arrives, and says in the last `TellRoot` that it
  is not whole. A program that catches up does not count this comparison.
- A row over the limit of a message never leaves the node, and has its own
  alert, `TooLarge`.
- Two rows with one checksum in one leaf by chance, with 128 bits, are not
  considered.

## Safe writes

A program that needs to know when its write is safe sends `{"wait":
{"site": "...", "from": 41, "through": 42}}` to the socket after it
commits. The values are those of `liken_state`, read inside the
transaction before and after its writes. When the copy has another
site by then, the answer is `{"error": {"reason": "SiteChanged"}}`,
because the counter alone could name another edit, and the program
reads its row again. A program gets this after damage to any row of
the copy too. The answer comes when enough durable copies confirmed
the counter: `{"durable": 42, "overwritten": []}`. An edit that lost
to another is listed in `overwritten`, whether a peer or this copy
found the loss, and `unnamed` counts those that do not fit in the
list. The list has what is known at the time of the answer: a node
that is away can hold a later edit that nobody has seen. The program
sets its own deadline.

Any request can have an `id` of at most 64 bytes, as in `{"id": "7",
"wait": {...}}`. Every line that answers it has the same `id`, also an
error, so a program can have many open requests on one connection. A
program can close its side of the connection after its last request, and
still gets the answers. The agent closes the connection when it cannot
write, or when the program closed both sides.

A durable answer means that `copies` durable disks have the edit. The
edit then stays in its row, or a later edit that saw it replaces it, or
it goes to the lost records for 30 days. When a later edit that saw it
is itself lost, the record has the later edit, not the first. The first
one is gone with it, because a version is a whole row, so its row is in
`overwritten` too, on whatever node somebody made the later one. Each
durable node counts once. The number is always `spec.durable.copies`,
also when fewer nodes match, so a wait on a cluster with one durable
node needs `copies: 1`.

A program that has to see such a write on another node sends
`{"catchUp": {}}` there. The answer `{"caughtUp": true}` means that this
copy has every edit that was durable when the program asked, or a later
edit that replaced it. The agent compares with the other durable copies,
in comparisons that began after the question. With D durable copies and
`copies` = C, it needs D − C + 1 of them, and it counts itself when it is
durable. Any D − C + 1 copies and the C copies that confirmed an edit
have at least one in common, because together they are more than D. So
one of them has the edit, and the comparison brings it.

That holds only for a copy that still has what it confirmed. So a copy
counts only when it is whole: it caught up once since its file was new,
refilled, or older than before. A copy that is not whole catches up in
the same way, or by a comparison with every other durable copy. The
mark is on the disk, tied to the file. It is cleared before a repair
empties the file, and set only after the rows are on the disk. A reboot
does not clear it.

A node that is away can have confirmed an edit, so it counts in D when a
`DatabaseCopy` of this `Database` exists for it. An agent makes that
object before it confirms a row to any peer and before it tells a peer
that it has the copy. So a node without one confirmed nothing, and a
machine that is off does not hold up a new `Database`. The agent lists
the objects after each question, because an older list can lack a node,
and also a durable one that this agent has never heard of. Two questions at
the same time share a list, and a `Database` has at most one a second.
Without an answer of the API server, every node of the peer list counts,
and no copy becomes whole. An agent that could not read the peer list
answers nothing, because a list that is missing does not say that nobody is
there. The writes of programs never wait for the
object. A person says that a machine is gone by deleting its `Node` or
its `DatabaseCopy`.

Do that only when the machine is off or its disk is erased. After a boot,
an agent links to no peer before it has read its `DatabaseCopy`, so it
confirms nothing that nobody waits for, and [it decides about the
copy](#kubernetes-lifecycle). An agent that runs cannot tell the deletion
from an outage of the API server, and it goes on through an outage. So when
the object is deleted while the machine runs without the API server, the
copy still confirms edits, and a `caughtUp` on another node can miss them.
The force deletion of a pod has the same limit. A machine that was suspended
was not off.

When too few durable copies are in reach, the question stays open, the
condition `CaughtUp` of the `DatabaseCopy` names the nodes, and the
program sets its own deadline. The question also stays open when rows of
a durable node wait for a schema that has their table and their columns.
`CaughtUp` then has the reason `WaitingForSchema`. An answer without the
rows would only make the program ask again on a timer.

After `copies` or the label of a node changes, an edit that was durable
under the old rule can be on fewer copies than the new rule expects, and
a question can miss it. This ends when the normal push has brought the
edit to every durable copy.

A peer that confirmed an edit and then lost its disk counts for that edit
until this node reaches it again. So while such a peer is out of reach, a
durable answer can count a disk that is empty.

The socket also sends `{"changed": 42, "site": "..."}` when a program
connects and after each change. A slow reader receives only the
latest number. When `site` changes, the program reads everything
again.

## The identity of a copy

A file can go back in time: a restored image, or a disk that lost
writes that it reported as saved. A copy that then reuses `site` and
`n` makes two versions with one stamp. The agent gives the copy a new
site before any program can open it when:

- the boot ID differs from the one that the copy recorded
- the file's inode differs from the recorded one
- a peer has a greater `n` from this site than the copy's counter
- the counter is lower than the one that the agent recorded in `/run`
  for this boot before it last sent

The last one finds an older image that was copied over the file, and
it costs no write to the disk because `/run` is in memory. An image
that is restored while programs write, or under a running agent, can
still escape these checks. The manual says to stop the node's pods
first.

If two versions still have one stamp and different contents, both
pass their checksums. The order above picks one on every node, the
other goes to the lost records, and an alert fires.

A copy is keyed by the UID of its `Database`, on disk and on the wire.
A `Database` that is deleted and created again never reads the old
rows.

## The agent on each node

A `DaemonSet` pod has the CSI plugin, which is privileged, and the agent,
which is not. The plugin listens only for the probes of the kubelet. The agent uses one
build of SQLite, `ncruces/go-sqlite3`, because its locks work with the
C library that programs use.

The copies are on the node under `/var/lib/liken/pod-storage/sqlite`,
the disk that `liken` gives to pod storage. The root file system of a
`liken` machine is in memory, so any other path would lose every copy
at a reboot. A cluster that runs another OS patches the `hostPath`. The
agent refuses to start when that directory is on `tmpfs`, `ramfs`, or
an overlay whose upper layer is in memory, because a durable answer
would then be false.

The files of a copy are in a directory that only root can write, and
the files themselves can be written by every user. Without the
directory permission a program cannot delete the write-ahead log. So
the log and its shared memory must always exist: the agent makes both
before a pod mounts them, sets `SQLITE_FCNTL_PERSIST_WAL`, and the CSI
plugin holds a second connection while the agent restarts. A container
that runs as root can write the directory, and the manual says so.

The agent notices a commit with inotify on the write-ahead log. The
log is written before the commit is visible, so the agent then takes
and releases the write lock, and reads after that.

The agent merges a row at once when it has not merged for a second,
or when the sender's program waits for it. Otherwise it collects rows
until the second ends. This limits the writes to flash storage.

Peers are the ready and not ready addresses of the headless `Service`,
watched once per agent and stored on disk for a start without the API
server. Each agent dials every peer and sends on the connection it
dialed. All connections use mutual TLS 1.3 with pod certificates of
this operator's signer. An agent refuses a certificate that does not
name exactly one node, or a node that is not in the peer list. It does not
compare the pod. The first message has the protocol version and
the databases that the node holds, and for each one whether the copy is
durable, whether it is whole, and which schema it uses. An agent whose
copy gets a new schema says so, and its peers compare again, because the
rows that it refused before count as safe only after that.

When SQLite reports a damaged file, a second read of the whole file has to
find damage too. Then the agent copies the file aside, empties it in
place, and reads what it can from the copied one. The other nodes send
the rest. The file keeps its inode, so a program that has it open goes
on. The damaged file stays for 30 days if the disk has room. When it
cannot be kept, the agent changes nothing, and the copy stays closed until
the disk has a place for the file or a person deletes it. A person or
another node can help with a closed copy, and nobody can bring back an
edit.

The scrub reads rows and not indexes. So about once a day the agent also
runs SQLite's `integrity_check` on each table, on a connection of its
own, and one at a time on a node. Damage that it finds is repaired like
the damage that a read finds. A check that did not reach its end is
repeated within a minute, at most twice.

A disk that fills up stops writes. The agent keeps a reserve file, and
warns before the disk is full.

## Kubernetes lifecycle

**Keepers.** For each `Database` the operator makes a `Deployment` of
keepers, pods that only mount the volume. Each runs on its own node from
`durable.nodeSelector`, whose taints it tolerates by
`durable.tolerations`. A keeper is ready when its copy has caught up with the
durable copies once since it opened, was filled again, or lost something, and no
row was left out because its table or column was unknown. A node that is away
later does not make it unready. The `PodDisruptionBudget` lets one keeper go at a time. When a copy
waits for a person, because its damaged file cannot be kept or its disk takes
nothing, another node that matches gets a keeper and a durable copy in its place,
and the budget does not count the one that waits. One full disk would hold up the drain of every other node otherwise. With
fewer matching nodes than `copies`, the operator makes as many keepers
as there are nodes and sets a condition. A cordoned node still counts,
so a drain does not lower the number. A keeper on a node that no longer
matches is evicted through the budget, and does not count before. A new
selector gets new keepers, which can run beside the old ones. A drain
moves a keeper and does not erase its disk. When every durable node is
cordoned at the same time, the last drain waits until one returns,
because only that keeps a running copy.

**Start.** For at most 5 minutes after its keepers were made, a new
`Database` has the reason `Starting`, and its `Event` is no warning.

**Mounting.** `NodePublishVolume` answers after the copy has its site
and the accepted schema. With the attribute `waitForData`, it also
waits for the first comparison with a durable copy that is whole, up to a
deadline. One proves only that the copy has what the peer had at its begin. So
when it took longer than a minute, a second one follows, which began after the
end of the first. A row that the peer can never send, or never take, does not
hold up the copy: when two in a row left out rows, the second counts, and
`status.comparisons` says how many rows differed. An existing copy
mounts with no peer. It mounts with no API server too, after the agent has
read the `Database` objects once since its start. Before that, the copy can
be the one of a `Database` that was deleted and made again.

A pod must mount the whole volume. With `subPath` a container gets the
database file without its log beside it, SQLite makes another log, and the
file breaks. A `ValidatingAdmissionPolicy` refuses such a pod.

**In use.** A directory or a socket that somebody can have open is never
moved, emptied, or removed. The plugin holds a shared lock for each copy
that is mounted, in a file that no pod sees, and the agent takes an exclusive
one before it moves the directory. A
copy whose `Database` is gone stays in its place until the last pod has
unmounted it, and the pod gets an `Event`.

**Leaving.** On a cordoned node, `NodeUnpublishVolume` unmounts the
volume and then waits up to 4 minutes for the unsent edits. After
that, the edits stay on the node's disk.

**Status.** A `DatabaseCopy` for each node and database, which the agent
makes before the first row leaves the node, reports the
unsent edits, the last comparison with each peer, and the condition
`SafeToRemove`, which is true when no pod mounts the copy and `copies`
other durable nodes hold everything that it holds, its lost records
included. While a pod can write, the answer could be out of date before
a person reads it. So before the first mount of a copy that the object calls
safe, the agent waits until the API server has `SafeToRemove` as `False`, and
while the API server is away it refuses such a mount, because a wrong "safe to
remove" destroys data and a late mount does not. Writes go on all the same:
programs that have the copy open are not affected, and a pod that comes back to
a copy that was in use mounts it. The condition `SafeToEvict` is about a node that goes
offline and keeps its disk. It is true when `copies` other durable copies
have every edit of this one, and every row of another node is there too or
its author is linked and sends it. A mount does not matter for it. It does
not wait for the lost records of what other nodes wrote, because these
edits lost to later ones. With them, it would never be true while two nodes
write. When the author of a row is not linked, for example after it started
again with a new site, a comparison starts after a quiet moment, and after
30 seconds at the latest. The agent writes it when a condition changes,
not on each write.

**Metrics.** The agents and the operator serve them over plain HTTP, as
every liken component does. They have names and counts, and nothing from a
row. The links between the agents always use mutual TLS.

**Removing a copy.** The labels alone say which copies are durable, so a
durable copy goes by a change of `durable` or of the label. A deleted
`DatabaseCopy` says that this copy is gone. The agent of the node moves
the files away for 30 days when no pod mounts the copy, the node is not
durable, and the copy is `SafeToRemove`. Otherwise it makes the object
again and posts the reason as an `Event`. A copy that only could not show in time
that its edits are elsewhere goes later by itself, when it can, unless a pod
mounted it since.

**Deletion.** A finalizer keeps a deleted `Database` until no scheduled
pod mounts it, as for a `PersistentVolumeClaim`, and the agents make no
new copy of it. The keepers do not count. Then each agent renames its
copy and removes it 30 days later.

## Tradeoffs

- Two nodes can edit one row while apart. One edit wins, and the other
  is recorded. The alternative is to refuse writes.
- The whole row wins or loses. Facts with different writers belong in
  different tables.
- A transaction can arrive in parts on another node.
- A write that never left a node is lost with that node's disk.
- One file is shared by the pods of a node, so one pod can block or
  damage that copy. A pod that only reads mounts it read-only.
- An agent can read every database of the cluster.
- After damage to a row that was newer on one node than anywhere else, an
  older value comes back. The alternative is to keep contents that
  nobody knows to be true.
- Damage can spread when a disk damages a doubtful row again, the bits
  that it flips are also in the time of that row, and the clock of the
  node is behind. The second doubtful version can then win against the
  first one. Both have contents that nobody knows to be true.

## Alternatives set aside

- **Repair Corrosion.** The fault is in the way it records progress,
  and the merge per cell needs an extension in every program.
- **A leader or a quorum.** Writes stop on the smaller side of a
  partition.
- **Gossip.** Kubernetes already knows the members.
- **Live queries.** A program needs only a signal and an index.
- **A sidecar or a webhook.** A volume needs neither.
- **A volume of `per-node-csi-driver`.** It mounts a copy at once. Here
  the agent must first check that the file did not go back in time, give
  the copy its site, and put the schema and the triggers in place. A
  program that writes before that makes edits that are never sent, or
  that reuse a stamp. An init container could do it, but a pod without
  one would lose data. Hooks in that driver would serve only this
  component, and each mount would need two drivers.
- **Combining the histories of two versions, or one greatest `at` for
  each site.** The simulator lost edits with no record in both.
- **Expiry of deleted rows.** A node that returns after the expiry
  brings the rows back. Each safe rule needs an agreement of all
  copies. The protocol has a reserved field for one.
- **Quarantine of a row whose copies disagree.** Such a row never
  agrees again.
- **A new edit of the damaged contents, once no node has the true ones.**
  The first design asked every peer for the true version, and made the
  contents a normal edit when none had it. That question has no safe
  answer while messages are on their way: a push can arrive after the
  answer, a receipt can be lost, and a peer can start again in between.
  The simulator found six ways in which the damaged contents replaced
  true ones, and each rule against one of them left the next. The agent
  also had to wait for every listed peer, so one node that was off held
  up the removal of another.
- **One lowest time for every doubtful version.** The second damage of
  the row then wins against the first, by the number of the version.

## How it is proved

Every push runs, with only the Go toolchain:

- the simulator, with fixed seeds and the saved histories. A history
  has lost and repeated messages, partitions, kills, power cuts, wiped
  and restored copies, wrong clocks, flipped bits, and changed
  schemas.
- the planted bugs. The check fails when the simulator misses one, or
  when a kind of event happens less often than its floor.
- a sample of the same histories on `store/`, and the generated
  triggers against a model.
- power cuts at each write of an in-memory file system.

The simulator checks that:

1. After faults stop, all copies agree in a fixed number of
   comparisons.
2. An edit that was reported durable is in a row or in a lost record
   that has not expired, or one of those descends from it, when fewer
   than `copies` durable disks were wiped.
3. A row that replaces an edit it never saw leaves a lost record.
4. A copy never goes back to a version that its own version replaced.
5. A reader that follows `seq` ends with the same rows as the table.
6. A copy that reports `SafeToRemove` can be wiped with no loss.

Every push has a budget of three minutes, so it runs small and fixed
samples, and each history that ever failed. The deep versions of the
same checks are make targets that a person or an agent runs before a
release and after a change to the parts that keep data safe. They search
new seeds, and kill real processes at random. `AGENTS.md` says how to
run them, and how a failure becomes a history that every push runs.
Before the first release: 10 million
histories, 10,000 kills, and 500 power cuts of virtual machines on the
`lab` fleet, with disks that ignore a sync, and drills of drains,
partitions, an API server outage, and the renewal of certificates. A
virtual machine does not prove how a real flash device behaves.
