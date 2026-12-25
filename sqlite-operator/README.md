# sqlite-operator

`sqlite-operator` gives the pods of a Kubernetes cluster a replicated
SQLite database. Each node that uses a database keeps a full copy in
an ordinary SQLite file. A pod reads and writes the copy of its own
node with any SQLite library, and the nodes send each other the rows
that changed.

No node is a leader, and no central service holds the data. A pod can
read and write while its node is cut off from the others, and the
copies agree again after the nodes reconnect. When two nodes edit the
same row while they are apart, one edit wins on every node, and the
other is recorded for 30 days. The whole row wins or loses, so put
facts that have different writers in different tables. A write that
never left a node is lost if that node's disk is lost. A program that
needs to know when a write is on enough disks can wait for the answer
on a socket next to the database.

It does not replace a database server. A transaction can arrive on
another node in parts. The operator refuses a schema with a rule that
separated nodes cannot enforce, such as a foreign key or a `UNIQUE`
column outside the primary key.

The operator depends on no other component of `liken`. It needs a
cluster that serves pod certificates. For a directory on each node
that nothing replicates, use
[`per-node-csi-driver`](../per-node-csi-driver/).

## The kinds

- A `Database` is one database in a namespace. `spec.schema` is its
  SQL schema, and `spec.durable` says how many durable copies to keep
  and on which nodes.
- A `DatabaseCopy` reports the copy of one database on one node. The
  condition `SafeToRemove` says whether other durable nodes hold
  everything that the copy holds. The agent on the node writes the
  `DatabaseCopy`, and you only read it.

## A database and a pod that uses it

```yaml
apiVersion: sqlite.liken.sh/v1alpha1
kind: Database
metadata:
  name: progress
  namespace: example
spec:
  schema: |
    CREATE TABLE plays (
      id TEXT NOT NULL PRIMARY KEY,
      position INTEGER NOT NULL DEFAULT 0
    );
  durable:
    copies: 2
    nodeSelector:
      matchLabels:
        example.com/durable: "true"
---
apiVersion: v1
kind: Pod
metadata:
  name: player
  namespace: example
spec:
  containers:
    - name: player
      image: registry.example.com/player:1.0
      volumeMounts:
        - name: progress
          mountPath: /data
  volumes:
    - name: progress
      csi:
        driver: sqlite.liken.sh
        volumeAttributes:
          database: progress
```

The pod opens `/data/database.sqlite`.

The module also builds the `kubectl liken sqlite` plugin from
[`cli/`](cli/). It runs a query, writes a backup to your workstation, and
prints the edits that were lost.

The manual is at [liken.sh/sqlite](https://liken.sh/sqlite/), and
[`plans/00-design.md`](plans/00-design.md) is the design.

MIT. See [LICENSE](LICENSE).
