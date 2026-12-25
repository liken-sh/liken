---
title: sqlite-operator
---

# `sqlite-operator`

`sqlite-operator` gives the pods of a Kubernetes cluster a replicated
SQLite database. A pod opens an ordinary SQLite file with any SQLite
library. Each node that uses the database has a full copy of it, and
the nodes send each other the rows that changed. No node is a leader,
and no central server holds the data.

Some things you can build with it:

* A web application whose pods each read and write on their own node,
  and keep working while the network between the nodes is down.
* A catalog that many pods read, and that a pod on any node can
  update.
* An application at a remote site that continues while its link to
  the other sites is down, and catches up when the link returns.

It does not replace a database server. When two nodes edit the same
row while they are apart, one edit wins on every node, and the other
is only recorded. A transaction can arrive on another node in parts.
Read [Conflicts](/docs/concepts/conflicts/) and
[What is promised](/docs/concepts/promises-and-limits/) before you
choose it for data that matters.

Start here:

* [Install](/docs/guides/install/) the operator.
* [Add a database to a Deployment](/docs/guides/add-a-database/).
* [Change the schema](/docs/guides/change-the-schema/).
* [Wait until a write is safe](/docs/guides/safe-writes/), and read it
  on another node.
* [Follow the changes](/docs/guides/follow-changes/) that other nodes
  make.
* [Place the durable copies](/docs/guides/place-the-copies/), and add
  or remove a node.
* [Back up and restore](/docs/guides/back-up-and-restore/) a database.
* [Monitor](/docs/guides/monitor/) the copies with Prometheus.
* [Troubleshoot](/docs/guides/troubleshoot/) a database, a copy, or a
  pod that does not start.
* [Look after a damaged copy](/docs/guides/damaged-copy/), and replace a
  failed disk.
* Reference: every field of a [`Database`](/docs/reference/databases/)
  and of a [`DatabaseCopy`](/docs/reference/databasecopies/).

`sqlite-operator` is one of the extension operators for
[mounting storage](https://liken.sh/docs/concepts/mounting-storage/).
For a directory on each node that nothing replicates, use
[`per-node-csi-driver`](https://liken.sh/per-node/).

* [The source](https://github.com/liken-sh/liken/tree/main/sqlite-operator)
* [The `liken` manual](https://liken.sh/docs/)
