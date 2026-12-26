---
title: DatabaseCopy
weight: 20
toc: true
---

<!-- Generated from deploy/databasecopies-crd.yaml by crdref. Do not edit. -->

# `DatabaseCopy`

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

One node's report for its owning `Database`. Delete it to say that this copy is gone. The agent of the node then removes the copy when no pod mounts it, the node does not match `spec.durable.nodeSelector`, and enough durable copies have every edit. Otherwise the agent makes the object again, and an `Event` on it has the reason.

## spec

The copy that this object is about.

| Field | Type | Required | Description |
| --- | --- | --- | --- |
| <span id="spec--node"></span>`node` | string | yes | Immutable `metadata.name` of the node that holds the copy. |
| <span id="spec--databaseuid"></span>`databaseUID` | string | yes | Immutable `metadata.uid` of the `Database`. A `Database` that was deleted and made again has another one. |

## status

The agent's last report. Absent until the agent reports a copy.

| Field | Type | Required | Description |
| --- | --- | --- | --- |
| <span id="status--unsentedits"></span>`unsentEdits` | integer | no | Local edits that no peer has confirmed. Absent until observed. |
| <span id="status--oldestunsentedit"></span>`oldestUnsentEdit` | string | no | Time of the oldest unconfirmed local edit in RFC 3339. Omitted when none remain. |
| <span id="status--lostedits"></span>`lostEdits` | integer | no | Lost edits still recorded on this copy. Records expire after 30 days. Absent until observed. |
| <span id="status--pagesize"></span>`pageSize` | integer | no | Bytes in each page of the file now. It differs from `spec.pageSize` of the `Database` until the agent could write the file again. Absent until observed. |
| <span id="status--comparisons"></span>`comparisons` | [\[\]object](#statuscomparisons) | no | Most recent finished comparison with each peer. Omitted before any finish. |
| <span id="status--conditions"></span>`conditions` | [\[\]object](#statusconditions) | no | `Ready` reports completion of the initial comparisons. `SafeToRemove` means enough durable peers hold all the edits and no pod mounts the copy, so its disk can go. It is false before a pod can write to the copy. Of a node that is off, each condition is as old as the last report of its agent. `SafeToEvict` means that the copy can be away while its disk stays: enough durable peers whose copy is open hold each edit, or the node that wrote it is connected and sends it. It does not count the records of lost edits that other nodes made, so a record that only this copy has is gone when the disk fails meanwhile. `SafeToRemove` counts them. Both are false while the agent repairs a damaged file. While the copy stays closed until a person acts, both have the reason `DamagedFileNotKept`, `FileDamaged`, `DiskFull`, or `DiskFailed`. `SafeToRemove` has the reason `DamagedFileNotRead` while a damaged file on the node can have edits that did not come back, and the message names the files. `Damaged` reports damage to this copy. With the reason `DamagedFileNotKept`, the copy stays closed until the disk has a place for the damaged file, or until a person deletes it. With the reason `FileDamaged`, the file was kept, and the copy stays closed until the agent can make the file again. `CaughtUp` is false while a request waits for a durable copy that does not answer or still compares, or for a schema that has the tables and columns of another node's rows. Its message names the nodes. `DiskFull` means the agent released the space that it keeps in reserve, or the disk has little room and a person has to decide about a damaged file on it. `DiskFailed` means SQLite could not read or write a file of the copy in the last 25 hours. Missing conditions are unknown. |

### status.comparisons[]

Most recent finished comparison with each peer. Omitted before any finish.

| Field | Type | Required | Description |
| --- | --- | --- | --- |
| <span id="statuscomparisons--peer"></span>`peer` | string | yes | Name of the node holding the other copy. |
| <span id="statuscomparisons--finishedat"></span>`finishedAt` | string | yes | Time the comparison finished in RFC 3339. |
| <span id="statuscomparisons--differingrows"></span>`differingRows` | integer | yes | Number of rows whose versions differed during that comparison. |
| <span id="statuscomparisons--complete"></span>`complete` | boolean | yes | Whether no row was left out. A row is left out when it is damaged, or when one of the two copies has no schema for it. |

### status.conditions[]

`Ready` reports completion of the initial comparisons. `SafeToRemove` means enough durable peers hold all the edits and no pod mounts the copy, so its disk can go. It is false before a pod can write to the copy. Of a node that is off, each condition is as old as the last report of its agent. `SafeToEvict` means that the copy can be away while its disk stays: enough durable peers whose copy is open hold each edit, or the node that wrote it is connected and sends it. It does not count the records of lost edits that other nodes made, so a record that only this copy has is gone when the disk fails meanwhile. `SafeToRemove` counts them. Both are false while the agent repairs a damaged file. While the copy stays closed until a person acts, both have the reason `DamagedFileNotKept`, `FileDamaged`, `DiskFull`, or `DiskFailed`. `SafeToRemove` has the reason `DamagedFileNotRead` while a damaged file on the node can have edits that did not come back, and the message names the files. `Damaged` reports damage to this copy. With the reason `DamagedFileNotKept`, the copy stays closed until the disk has a place for the damaged file, or until a person deletes it. With the reason `FileDamaged`, the file was kept, and the copy stays closed until the agent can make the file again. `CaughtUp` is false while a request waits for a durable copy that does not answer or still compares, or for a schema that has the tables and columns of another node's rows. Its message names the nodes. `DiskFull` means the agent released the space that it keeps in reserve, or the disk has little room and a person has to decide about a damaged file on it. `DiskFailed` means SQLite could not read or write a file of the copy in the last 25 hours. Missing conditions are unknown.

| Field | Type | Required | Description |
| --- | --- | --- | --- |
| <span id="statusconditions--type"></span>`type` | string | yes | Name of the condition. |
| <span id="statusconditions--status"></span>`status` | string | yes | Whether the condition holds. One of: `True`, `False`, `Unknown`. |
| <span id="statusconditions--reason"></span>`reason` | string | yes | Machine-readable cause of this status. |
| <span id="statusconditions--message"></span>`message` | string | yes | Explanation of this observation and what to do next. |
| <span id="statusconditions--observedgeneration"></span>`observedGeneration` | integer | no | The object's `metadata.generation` at the check, if known. |
| <span id="statusconditions--lasttransitiontime"></span>`lastTransitionTime` | string | yes | Time the status last changed in RFC 3339. |
