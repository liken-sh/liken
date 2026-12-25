---
title: Conflicts
weight: 20
---

# Conflicts

Any node can write at any time, so two nodes can edit the same row
before either one has seen the edit of the other. That is a conflict.
It can happen while the network is down, and also in the fraction of a
second that a row needs to travel.

## The newest version of the whole row wins

Each edit has the time at which it was made. When two edits of one row
did not know of each other, the edit with the later time wins on every
node. The versions are never combined: the whole row of the winner
stays, with every column.

For example, a table `settings` has the columns `volume` and
`language`. Node A sets the volume, and at the same time node B sets
the language:

| | `volume` | `language` | Time |
|---|---|---|---|
| Before | 50 | en | |
| Node A | **70** | en | 10:00:01 |
| Node B | 50 | **fr** | 10:00:02 |
| The result on both nodes | 50 | fr | |

The new volume is gone, although the two programs changed different
columns. To avoid this, put facts that have different writers in
different tables, or in different rows of one table.

An edit that was made on top of another one is no conflict. When node
B has already received the edit of node A, its edit replaces that row
as in any database. An edit also always counts as later than the edit
that it was made on top of, whatever the clocks say.

A deletion is an edit too. When one node deletes a row and another one
changes it, the later of the two wins. The row stays deleted, or it
comes back.

### The clocks of the nodes

The time comes from the clock of the node that makes the edit. Keep the
clocks of the nodes synchronized. A node whose clock is fast wins
conflicts that it should lose. When an edit has a time more than a day
in the future, the agent that receives it posts the `Event`
`FutureStamp`. It accepts the edit, and the edit then wins against every
edit that did not see it until that time has passed.

## A lost edit is recorded

When an edit loses to one that did not know of it, each node keeps a
record of the loser for 30 days, in the table `liken_lost` of the
database file. The record has the table, the key, the contents of the
row, and the time of the edit. A program or a person can read it, and
decide whether to write the contents again.

`reason` is one of these:

- `LostToLaterEdit`: another node made a later edit that did not know
  of this one.
- `LostDamaged`: the contents of the row did not match their checksum
  on a node, and
  [a whole version replaced them](/docs/guides/damaged-copy/#what-happens-to-a-damaged-row).
  Nobody knows whether the contents in the record are right.
  [After damage to a log](/docs/guides/damaged-copy/#a-damaged-log), such a record
  can also be about an edit that a later one had already replaced. The record names
  the node that found the damage. Its time is
  [below zero](/docs/reference/volume/#the-table-of-lost-edits), so that every
  edit wins against damaged contents.
- `LostSameStamp`: a database file went back in time, and the node used
  the number of an edit twice. See
  [The other Events of a DatabaseCopy](/docs/guides/damaged-copy/#the-other-events-of-a-databasecopy).
- `LostUnreadable`: the disk of this node damaged a record, and nobody can
  read here which edit it was. The row says only that there was a lost
  edit, and in which table, if that is known. When another node still has
  the record, it sends it again, and the record replaces this row.

A record contains one version of a row, not the history of it. When
three edits were made on top of each other on one node, and the last
one loses, the record has the row as the last one left it.

The `Lost` column of `kubectl get databasecopies` counts the records of
each copy. [The volume](/docs/reference/volume/#the-table-of-lost-edits)
describes the columns of `liken_lost`,
`kubectl liken sqlite lost` prints the records of all copies, and
[Troubleshoot](/docs/guides/troubleshoot/#an-edit-is-gone) shows how to
bring an edit back.

## A schema that avoids conflicts

- **Use a random key for a new thing**, such as a UUID in a `TEXT`
  column. Two nodes that both insert the key `42` make a conflict, and
  one of the two things is lost.
- **Give each writer its own rows.** A table with the key
  `(node, name)`, where a program writes only the rows of its own node,
  has no conflicts.
- **Insert facts, and compute the state.** Do not keep a counter in a
  row, because two nodes that both add 1 to the value 5 both write 6.
  Insert one row for each thing that you count, or keep one counter for
  each node, and add them up in the query.
- **Split a wide row** by who writes it. The position in a film, which
  the player writes every few seconds, does not belong in the row with
  the title, which a person edits.

## Data that does not fit

Some rules need all the nodes to agree before a write. No system can
keep such a rule and also accept writes on both sides of a broken
network. The operator refuses a schema that asks SQLite for one, and it
cannot help a program that depends on one. Use a database server, such
as PostgreSQL, for data like this:

- **A value that must be unique**, other than the primary key: a user
  name, an e-mail address, an invoice number without gaps.
- **A limit on a sum**: a bank balance that must not go below zero, or
  the last seat of a show. Each node can keep the rule in its own copy,
  and the merged result can still break it.
- **A lock, a lease, or a queue** in which only one worker may take a
  job. Two nodes can both take it.
- **Rows that must change together.** The rows of one transaction can
  arrive on another node at different times, and one of them can lose a
  conflict that the others win.
- **References that must always resolve.** A row can arrive before the
  row that it refers to.
- **Large values.** A row can have at most 1 MiB of text and blobs. Put
  a picture in a file or an object store, and its address in the row.
- **Data that one node must not read.** Every node that uses the
  database has all of it, and every pod that mounts it can read and
  write all of it.
