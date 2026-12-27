---
name: add-a-database
description: "Declare a Database with its schema, mount it into the pods of a Deployment as an inline CSI volume, and open it from a program with any SQLite library: a complete example, the settings that a connection needs, what an empty copy on a new node looks like, and what a program must not do with the file. Use when an application should keep its data in a replicated SQLite database, when moving an application from its own SQLite file to one, when a program gets SQLITE_BUSY, database is locked, or malformed database schema, or when choosing the keys of a table."
---

This skill is the guide at https://liken.sh/sqlite/docs/guides/add-a-database/, emitted for agents. Before the first command that reaches a cluster, run `kubectl config current-context` and confirm that it names the cluster the person means. A `liken` command that takes a deployment directory reaches that directory's cluster, whatever the context is.

# Add a database to a Deployment

This guide declares a `Database`, and runs two pods on two nodes that
write to it and read each other's rows. You need the
[operator](https://liken.sh/sqlite/docs/guides/install/) and a cluster with at least two
nodes.

## Declare the database

```yaml
apiVersion: v1
kind: Namespace
metadata:
  name: example
---
apiVersion: sqlite.liken.sh/v1alpha1
kind: Database
metadata:
  name: visits
  namespace: example
spec:
  schema: |
    CREATE TABLE visits (
      id TEXT NOT NULL PRIMARY KEY,
      node TEXT NOT NULL,
      at INTEGER NOT NULL
    );
    CREATE INDEX visits_by_node ON visits (node);
```

The schema is ordinary SQL, with `CREATE TABLE` and `CREATE INDEX`
statements only. The operator creates the tables, so the program does
not. Each table needs a primary key that two nodes never give to two
different things, such as a random UUID.
[Change the schema](https://liken.sh/sqlite/docs/guides/change-the-schema/) lists what a schema
can have.

Without `spec.durable`, the operator keeps two durable copies on any
two nodes. [Place the durable copies](https://liken.sh/sqlite/docs/guides/place-the-copies/)
chooses the nodes, which you should do for data that matters.

Apply the file, and look at the result:

    kubectl -n example get databases.sqlite.liken.sh

The full name matters when another operator in the cluster, such as CloudNativePG,
has a kind `Database` too. See
[kubectl does not find the `Database`](https://liken.sh/sqlite/docs/guides/troubleshoot/#kubectl-does-not-find-the-database).

`SchemaAccepted` is `True` when the schema is accepted. `Keepers` counts
the durable copies that are ready, and `Ready` is `True` when all of them
are.

## Mount it into the pods

The pod names the `Database` in an inline volume. The `Database` must
be in the namespace of the pod.

```yaml
apiVersion: v1
kind: ConfigMap
metadata:
  name: visits
  namespace: example
data:
  visits.py: |
    import os
    import sqlite3
    import time
    import uuid

    db = sqlite3.connect("/data/database.sqlite", timeout=10, isolation_level=None)

    while True:
        db.execute(
            "INSERT INTO visits (id, node, at) VALUES (?, ?, ?)",
            (str(uuid.uuid4()), os.environ["NODE_NAME"], int(time.time())),
        )
        counts = db.execute("SELECT node, count(*) FROM visits GROUP BY node ORDER BY node")
        print(", ".join(f"{node}: {count}" for node, count in counts), flush=True)
        time.sleep(10)
---
apiVersion: apps/v1
kind: Deployment
metadata:
  name: visits
  namespace: example
spec:
  replicas: 2
  # The two pods cannot share a node, so an old pod has to leave before
  # a new one can start.
  strategy:
    rollingUpdate:
      maxSurge: 0
      maxUnavailable: 1
  selector:
    matchLabels:
      app: visits
  template:
    metadata:
      labels:
        app: visits
    spec:
      # Two pods on one node share one copy. This example puts them on two
      # nodes, so that you see the rows travel.
      affinity:
        podAntiAffinity:
          requiredDuringSchedulingIgnoredDuringExecution:
            - topologyKey: kubernetes.io/hostname
              labelSelector:
                matchLabels:
                  app: visits
      containers:
        - name: visits
          image: python:3.14.11-slim-trixie
          command: [python, /app/visits.py]
          env:
            - name: NODE_NAME
              valueFrom:
                fieldRef:
                  fieldPath: spec.nodeName
          securityContext:
            runAsNonRoot: true
            runAsUser: 10001
            allowPrivilegeEscalation: false
            readOnlyRootFilesystem: true
            capabilities:
              drop: [ALL]
          volumeMounts:
            - name: data
              mountPath: /data
            - name: app
              mountPath: /app
            - name: tmp
              mountPath: /tmp
      volumes:
        # SQLite needs a place for temporary files, because the root file
        # system is read-only.
        - name: tmp
          emptyDir: {}
        - name: data
          csi:
            driver: sqlite.liken.sh
            volumeAttributes:
              database: visits
        - name: app
          configMap:
            name: visits
```

The volume contains the file `database.sqlite`, and other files that
belong to it. So mount the whole volume as a directory, and never the file
alone with `subPath`. The API server refuses a pod that does, because the
program would lose its commits, and could
[damage the file](https://liken.sh/sqlite/docs/reference/volume/#the-files).

Read the log of both pods:

    kubectl -n example logs -l app=visits --prefix --tail 3

Each pod prints the counts of both nodes, although it writes only its
own rows and reads only its local file. Then look at the copies:

    kubectl -n example get databasecopies

There is one line for each node that has a copy: the nodes of the two
pods, and the nodes of the keepers, which can be the same ones. `Unsent`
is 0 when another node has every edit of that node.

Delete the example with `kubectl delete namespace example`. A `Database`
that a pod still uses waits for that pod before it goes.

## Open the file

A program opens the file as any SQLite database. It needs no extension
and no setting of the operator, but these settings of SQLite matter:

- **Set a busy timeout**, such as 10 seconds. The agent writes the rows
  of the other nodes into the same file, and SQLite lets one writer in
  at a time. Without a timeout, a write that meets another one fails at
  once with `SQLITE_BUSY` or `database is locked`.
- **Start a transaction that writes with `BEGIN IMMEDIATE`.** A
  transaction that starts with a read and then writes fails with
  `SQLITE_BUSY` when somebody else wrote in between, and the busy
  timeout does not help. Many libraries have an option for this, such
  as `_txlock=immediate`.
- **Leave the journal mode as it is.** The file is in WAL mode, so
  readers do not block the writer, and the writer does not block them.
  A program does not need to set it, and must not set another one.
- **Give SQLite a place for temporary files** when the root file system of the
  container is read-only. Otherwise writes fail with `disk I/O error`. The example
  mounts an `emptyDir` at `/tmp`. See
  [Temporary files](https://liken.sh/sqlite/docs/reference/volume/#temporary-files).
- **Name the columns in each `INSERT`.** A later schema can add a
  column, and `INSERT INTO visits VALUES (...)` then fails.

The library needs SQLite 3.24 or later, which is from 2018. An earlier
one reports `malformed database schema` for every statement.

A pod that only reads should mount the volume read-only, so that a bug
in it cannot change the data. [The volume](https://liken.sh/sqlite/docs/reference/volume/#the-attributes)
says which libraries can open the file then.

## Keep prepared statements

Keep the statements that write to the database prepared, and use them again.
Each edit of a replicated table runs the triggers of `sqlite-operator`, and
SQLite compiles them again each time that it compiles such a statement. A
program that prepares its statement again for every row can spend many times
as long on each write, also inside one large transaction. When the schema
changes, SQLite compiles a kept statement again by itself.

In Go, `db.ExecContext` compiles the statement at each call. Call
`db.PrepareContext` once, when the program starts, and use the `*sql.Stmt`
for as long as the `*sql.DB` is open. In a transaction, use
`tx.StmtContext(ctx, stmt)`. A statement of `conn.PrepareContext` belongs
to that `*sql.Conn`, and cannot be used after `conn.Close()`. Put one SQL
statement in each `Prepare`, because `modernc.org/sqlite` compiles a text
with several of them again at each call.

In Python, each connection of `sqlite3` keeps the last 128 statements, and
finds them by the text of the SQL. `cached_statements` of
`sqlite3.connect` changes the number. To use this cache:

- Keep one connection open, and do not connect for each write.
- Give the values as parameters, as `visits.py` does. A text with the
  values in it is a new statement each time.

[The limits](https://liken.sh/sqlite/docs/concepts/promises-and-limits/#the-limits) say what a
write costs.

## Choose the size of the pages

SQLite writes whole pages, and one edit changes several: one of the table, one
of each index with a changed column, and a few of the tables that
`sqlite-operator` adds. Each node with a copy writes them. For a program that
saves a small row all the time, set `spec.pageSize` to 1024, and each edit writes
less than half as much to each disk:

```yaml
spec:
  pageSize: 1024
```

Leave it at the default of 4096 for a database with large rows, or with
large tables that programs read whole.

You can change the size later. SQLite cannot change the pages of a file that a
program has open, so each agent writes its file again when no pod on its node
mounts the database. The keepers mount it too. So on a node with a keeper or
another pod that stays, this happens after the next restart of the node, or when
these pods are deleted and no new one has mounted the copy yet. A pod that starts in
the meantime waits a moment. The other nodes go on, and nodes with different sizes
exchange edits as usual. This command shows which nodes are done:

    kubectl -n example get databasecopies \
      -o custom-columns=NODE:.spec.node,PAGES:.status.pageSize

The agent needs room on the disk for a second file of the same size.

**An earlier release of `sqlite-operator` without this field cannot repair a file
with other pages than 4096.** Before you go back to one, remove `pageSize`, and
wait until each copy has 4096 again.

## A new node starts with an empty copy

When a pod starts on a node that never had a copy of the database, the
file is there and its tables are empty. The rows arrive while the
program runs. A program must not take "no row" for "nothing exists". For
example, it must not write default settings because it found none.

There are three ways to deal with this:

- Set `waitForData` in the `volumeAttributes`, such as `waitForData:
  2m`. The pod then waits until the copy is filled, and starts anyway
  when the time ends.
- Ask for [`ready`](https://liken.sh/sqlite/docs/reference/notify-socket/#ready) on
  `notify.sock`, in the program or in the pod's readiness probe.
- Ask for
  [`catchUp`](https://liken.sh/sqlite/docs/guides/safe-writes/#read-your-writes-on-another-node)
  when the program has to see its own earlier writes.

A row that a program inserts early does no harm by itself. When it has
the key of a row that arrives later, the two are a
[conflict](https://liken.sh/sqlite/docs/concepts/conflicts/).

## What a program must not do

- **Create, change, or drop a table.** The schema belongs to the
  `Database`. Turn off the automatic migrations of a framework, and
  [change the schema](https://liken.sh/sqlite/docs/guides/change-the-schema/) in the
  `Database`.
- **Write to a table whose name starts with `liken_`.** Those tables
  have the state of the replication.
- **Turn off triggers**, for example with
  `SQLITE_DBCONFIG_ENABLE_TRIGGER`. The triggers record each edit. The
  agent can take an edit without a record for damage, and undo it.
- **Copy, replace, or delete the file.** To copy the database, use
  `VACUUM INTO` or SQLite's backup function, as
  [Back up and restore](https://liken.sh/sqlite/docs/guides/back-up-and-restore/) shows. A
  copy that is made with `cp` lacks the edits in the log, and can be
  damaged. A program that puts an old file in the place of the new one
  can lose edits with no record.
- **Set `PRAGMA synchronous = OFF`.** A power cut can then damage the
  file. `NORMAL` and `FULL` are both safe for the file.
- **Set `PRAGMA locking_mode = EXCLUSIVE`, or open the file with
  `immutable=1`.** Both assume that nobody else uses the file.
- **Keep a transaction open for a long time.** An open write
  transaction blocks every other writer on the node, the agent
  included. An open read transaction
  [lets the log grow](https://liken.sh/sqlite/docs/guides/troubleshoot/#the-log-of-a-copy-is-large)
  until it ends.
- **Commit one large transaction right after the other.** Another program
  can then wait for seconds until it gets the write lock, as with every
  SQLite file. Use short transactions with a pause between them, for
  example during an import. Every program also needs a
  [busy timeout](#open-the-file) of some seconds.
- **Run as root.** Root can delete the log of the database, which
  damages the copy of the node.

## Design for conflicts

Two nodes can edit one row at the same time, and then the whole row of
the later edit wins. The example has no such conflict, because each
pod only inserts rows with random keys, and computes the counts with a
query. A table with one row for each node and a column `count` that
each pod increases would lose counts if two pods wrote one row.
[Conflicts](https://liken.sh/sqlite/docs/concepts/conflicts/) has the rules, and the kinds of
data that need a database server.
