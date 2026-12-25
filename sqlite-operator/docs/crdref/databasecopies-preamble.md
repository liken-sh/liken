A `DatabaseCopy` reports the copy of one `Database` on one node. The
agent of the node creates it when the first pod on the node mounts the
`Database`, and writes its `status`.

The name is `<database>-<node>`. It ends in a hash when it would be too
long, or when another copy has the name already. So a program that looks
for a copy selects by `spec.node` and `spec.databaseUID`, and not by the
name. The second one is the `metadata.uid` of the `Database`:

    kubectl -n example get databasecopies
    kubectl get databasecopies -A --field-selector spec.node=<node>
    kubectl get databasecopies -A --field-selector spec.databaseUID=<uid>

You never create one. You delete one to say that this copy is gone, and
its agent then removes the files when nothing is lost by it.
[Place the durable copies](/docs/guides/place-the-copies/#remove-a-copy-from-a-node-that-stays)
describes this. When the node does not answer,
[power the machine off first](/docs/guides/place-the-copies/#power-it-off-first).

The agent writes the status when a condition changes, or when a count
gains or loses a digit, and not for each edit. The times in
`comparisons` can be an hour old. The
[metrics](/docs/reference/metrics/) have the exact numbers.

`CaughtUp` has the reason `NothingWaits` when it is `True`. When it is
`False`, the reason is `WaitingForDurableCopies` when a request to catch
up waits for nodes that do not answer, `Comparing` when those nodes are
connected and the copy still compares its rows with them, and `WaitingForSchema` when rows of
other nodes need a schema that this copy does not have yet. The message
names the nodes. Before you delete the `Node` or the `DatabaseCopy` of one
that is gone for good, make sure that its machine is off.

[Look after a damaged copy](/docs/guides/damaged-copy/) explains `Damaged`
and the `Event`s, and [Troubleshoot](/docs/guides/troubleshoot/) lists the
reasons of the other conditions.
