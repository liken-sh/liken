A `Database` is one replicated SQLite database. It is namespaced, and
only pods in its namespace can mount it. You write `spec`, and the
operator writes `status`.

`kubectl` knows it as `databases.sqlite.liken.sh`, and by the short name `sqlitedb`.
`databases` alone can be
[the kind of another operator](/docs/guides/troubleshoot/#kubectl-does-not-find-the-database).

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
```

[Add a database to a Deployment](/docs/guides/add-a-database/) uses a
`Database` in a pod.
[Change the schema](/docs/guides/change-the-schema/) lists what a
schema can have and how it can change.
[Place the durable copies](/docs/guides/place-the-copies/) explains
`spec.durable`. [Troubleshoot](/docs/guides/troubleshoot/) lists the
reasons of each condition.
