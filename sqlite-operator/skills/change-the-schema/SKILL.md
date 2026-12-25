---
name: change-the-schema
description: "Change spec.schema of a Database while programs use it: add a table, a column, or an index, roll the change out in the right order with the program, move data when a table or a column must be removed or changed, and see which SQL a schema can have. Use when an application needs a schema migration, when a Database shows SchemaAccepted False or has a SchemaRejected Event, when a DatabaseCopy waits with WaitingForSchema or SchemaRefused, or when adapting an existing SQLite schema to sqlite-operator."
---

This skill is the guide at https://liken.sh/sqlite/docs/guides/change-the-schema/, emitted for agents. Before the first command that reaches a cluster, run `kubectl config current-context` and confirm that it names the cluster the person means. A `liken` command that takes a deployment directory reaches that directory's cluster, whatever the context is.

# Change the schema

The schema of a database is in `spec.schema` of its `Database`. You edit
the text, the operator checks it, and the agent of each node changes the
file on its node. The programs keep running, and they never run a
migration themselves.

## Add a column, a table, or an index

Edit the SQL as if you wrote it for a new database. For a new column,
add it to the `CREATE TABLE` statement, after the last column. Do not
write `ALTER TABLE`.

```yaml
spec:
  schema: |
    CREATE TABLE plays (
      id TEXT NOT NULL PRIMARY KEY,
      position INTEGER NOT NULL DEFAULT 0,
      finished INTEGER NOT NULL DEFAULT 0
    );
    CREATE INDEX plays_by_finished ON plays (finished);
```

A new column must allow `NULL` or have a constant default, because the
rows that exist need a value for it. When it is `NOT NULL`, the default
must not be `NULL`.

Apply the change, and wait until the operator has accepted it. The
first command shows the message when it is refused:

    kubectl -n example get databases.sqlite.liken.sh progress \
      -o jsonpath='{.status.conditions[?(@.type=="SchemaAccepted")].message}{"\n"}'
    kubectl -n example wait databases.sqlite.liken.sh/progress --for=condition=SchemaAccepted

The condition keeps its status while the operator has not seen a new
edit yet. `status.observedGeneration` equals `metadata.generation` when
it has.

These are the changes that a schema can have:

| Change | Allowed |
|---|---|
| Add a table | Yes |
| Add a column at the end of a table | Yes, when it allows `NULL` or has a constant default |
| Add or remove an index | Yes |
| Change spaces or comments | Yes |
| Remove or rename a table or a column | No |
| Change a type, a collation, a default, `NOT NULL`, or a `CHECK` of a column | No |
| Change the primary key, `STRICT`, or `WITHOUT ROWID` of a table | No |

Every change that is allowed only adds something. So copies with the
old and the new schema can exchange rows while the change moves through
the cluster.

## Roll out the schema first, then the program

1. Apply the new schema.
2. Wait until every copy has it. A copy that lacks it shows this as the
   reason of its condition `Ready` as soon as rows arrive that need it:

       kubectl -n example get databasecopies

3. Roll out the program that uses the new column.

The old program keeps working in between when it names its columns in
each `INSERT` and `SELECT`. A new program that starts too early gets `no
such column` or `no such table` from SQLite.

A node that is away gets the schema when it returns. Until then, its
copy keeps the rows with the new column out, and counts them in
`sqlite_rows_waiting_for_schema`. It takes them as soon as it has the
schema, so none is lost.

### While a node has the older schema

A program on such a node goes on reading the old contents of a row when the newer
ones need the new schema. The agent takes those as soon as it has the schema.

A [`wait`](https://liken.sh/sqlite/docs/guides/safe-writes/) does not always tell the program about this:

- After a transaction that changed something, the answer names an edit that lost,
  as always.
- After a transaction that
  [changed nothing](https://liken.sh/sqlite/docs/guides/safe-writes/#when-the-transaction-changed-nothing),
  the answer can be `durable` although a row of this copy lost already to one that
  the copy cannot take yet. The answer does not name that row.

So a program that must know the latest contents reads its row again after the node
has the new schema and has
[caught up](https://liken.sh/sqlite/docs/guides/safe-writes/#read-your-writes-on-another-node).

## When a schema is refused

The operator sets the condition `SchemaAccepted` to `False` with the
reason `SchemaRejected`, and the message says which statement is wrong.
Nothing else happens. The databases keep the last accepted schema, which
is in `status.schema`, and the programs keep running.

To go back, put the text of `status.schema` into `spec.schema`. A
revert to an older text is refused in the same way when the newer one
already added a column, because a column cannot be removed. That is
harmless: the added column stays, and the older program ignores it.

## Remove or change a table or a column

An unused column costs little, so the simplest way to remove one is to
stop using it. For a change that is not allowed, add the new form and
move the data:

1. Add a new table, or a new column at the end, next to the old one.
2. Roll out a program that writes both and reads the old one.
3. Copy the old rows with an `INSERT ... SELECT`. Run it on one node
   only. Otherwise two nodes write the same rows, which makes
   conflicts with lost edit records.
4. Roll out a program that uses only the new form.

To remove the old table for good, create a second `Database` with the
new schema, copy the rows, and move the pods to it.
[Copy the rows into a database](https://liken.sh/sqlite/docs/guides/back-up-and-restore/#copy-the-rows-into-a-database)
shows the SQL.

## What a schema can have

A schema has `CREATE TABLE` and `CREATE INDEX` statements, and
comments. Types, `STRICT`, `WITHOUT ROWID`, `CHECK`, defaults, and
indexes with several columns or a `WHERE` work as in SQLite.

The operator refuses the following, because two copies could then not
agree, or because a program could not rely on it:

| Refused | What to do instead |
|---|---|
| A table with no primary key | Add one, such as a `TEXT` column with a UUID. |
| A column of the primary key without `NOT NULL` | Add `NOT NULL`. SQLite allows `NULL` in most primary keys. |
| A primary key with a collation other than `BINARY` | Remove the `COLLATE`, and put it in an index or in the query. |
| `AUTOINCREMENT`, or an `INTEGER PRIMARY KEY` in a table without `WITHOUT ROWID` | SQLite chooses the next number, and two nodes choose the same one. Use a random `TEXT` key. When the program itself chooses the numbers, add `WITHOUT ROWID`. |
| `UNIQUE`, on a column, on a table, or in an index | Two nodes can both insert the value. Make it the primary key, or use a normal index and let the program decide what a duplicate means. |
| `FOREIGN KEY` and `REFERENCES` | A row can arrive before the one that it refers to. Leave out the clause, and use a join that allows a missing row. |
| Generated columns | Compute the value in the query, or index the expression. |
| Views, triggers, virtual tables such as FTS5, and temporary objects | Put the query in the program. Keep a full-text index in a file of its own, and update it by [following the changes](https://liken.sh/sqlite/docs/guides/follow-changes/). |
| `ALTER`, `DROP`, `INSERT`, `PRAGMA`, and transactions | Write the tables as they should be. A program inserts the first rows. |
| Names that start with `liken_` or `sqlite_` | Choose another name. |
| A string in double quotes | Use single quotes for a string. |

The text of a schema can have at most 128 KiB.
