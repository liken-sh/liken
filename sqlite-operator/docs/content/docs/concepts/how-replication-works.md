---
title: How replication works
weight: 10
---

# How replication works

SQLite is a library that keeps a database in one file. It has no
server and no network protocol, so two pods can share a database only
when they open the same file on the same machine. `sqlite-operator`
keeps one such file on each node, and makes the files agree.

## A copy on each node

You declare a `Database` with its schema. A pod names it in an inline
CSI volume, and finds the file `database.sqlite` in the volume. The
first pod that mounts the `Database` on a node makes a copy on that
node. Every other pod on the node opens the same file, and SQLite's
own locks keep the pods from disturbing each other.

A copy has every row of the database. A read is a read of a local
file, and it sees what this node has at that moment. A write is a
commit to a local file, and it succeeds without asking any other node.
So a pod can read and write while its node has no network.

A copy stays on the node's disk after the last pod leaves, and the
node keeps it up to date. It goes when somebody deletes the `Database`,
or [removes the copy](/docs/guides/place-the-copies/#remove-a-copy-from-a-node-that-stays)
of that node. The node keeps the files of a removed copy for at least 30
days.

## From a commit to the other nodes

Each copy has triggers, which the operator's agent makes. When a
program inserts, updates, or deletes a row, a trigger records the
version of that row in the same transaction. The program needs no
extension and no special library for this.

The agent is a pod of a `DaemonSet`, so each node has one. After a
commit, this happens:

1. The kernel tells the agent that the file changed.
2. The agent reads the rows that changed since the last time.
3. It writes the file to the disk with `fdatasync`. A row never leaves
   a node before it is on that node's disk.
4. It sends the rows to the agent of every other node that has a copy
   of the database.
5. Each of those agents merges the rows into its own copy, writes the
   copy to its disk, and confirms the rows to the sender.

The other nodes usually have the row within about a second. When a
program waits for the confirmation, as
[Wait until a write is safe](/docs/guides/safe-writes/) shows, the
other agents merge the row at once.

An edit that no other node has confirmed is an *unsent* edit. The
`DatabaseCopy` of the node shows how many there are and how old the
oldest one is.

## The version of a row

The agents replicate rows, not SQL statements and not transactions. A
row is identified by its table and its primary key, so each table
needs a primary key that no two nodes give to different things.

The version of a row contains the time of the edit, the copy that made
it, and the edits that it was made on top of. When an agent receives a
row, it compares the two versions and keeps the newest one. Every node
makes the same choice, whatever the order in which the rows arrive.
[Conflicts](/docs/concepts/conflicts/) explains what happens when
neither edit knew of the other.

A deleted row keeps its version, without its contents, for the life of
the database. Without it, a node that was away would bring the row
back.

## Comparisons

A message can be lost, and a node can be away for weeks. So the agents
do not rely on a list of what they sent. Two agents compare what their
copies contain, and then send each other the rows that differ. They
compare checksums of groups of rows first, so a comparison of two
copies that agree needs little traffic, whatever their size.

Two agents compare when they connect, when a drain needs it, and as a
check every few minutes. An empty copy on a new node fills in the same
way: every row differs.

## Durable copies and keepers

Some nodes should have a copy even when no application pod runs there.
`spec.durable` of the `Database` says how many such copies to keep, and
on which nodes. The operator creates a *keeper* for each one, a small
pod that mounts the database and does nothing else.

Each node that matches `spec.durable.nodeSelector` and has a copy is a
*durable* node for that database. The word matters for two answers:

- A write is *durable* when as many durable nodes as
  `spec.durable.copies` have it on their disks.
- A copy is safe to remove when that many other durable nodes have
  everything that it has.

With no `nodeSelector`, every node that has a copy is a durable node.

## What the parts do

| Part | Where it runs | What it does |
|---|---|---|
| `operator` | One `Deployment` in `liken-system` | Checks each schema, creates the keepers, and signs the agents' certificates |
| `agent` | On every node, in the `DaemonSet` `sqlite-operator-node` | Owns the copies of its node, and exchanges rows with the other agents |
| `plugin` | In the same pods | Mounts a copy into a pod, as the CSI driver `sqlite.liken.sh` |
| keeper | On the durable nodes, in the namespace of the `Database` | Holds a mount, so that a copy exists there |

The agents talk to each other directly over mutual TLS 1.3 on port
8443. Each agent has a certificate from the kubelet, which the operator
signs, and it accepts only the pods of the `DaemonSet`.

An agent remembers the schema, the durable nodes, and the addresses of
the other agents on its disk. So the replication continues while the
API server or the operator is down, and a pod can still mount a copy
that its node already has. A new `Database`, a new schema, and the first
mount of a database on a node wait until the API server is back.

An agent that starts during such an outage mounts nothing until the API
server is back. A `Database` can have been deleted and made again while the
node was off, and the agent must not mount the old copy.
