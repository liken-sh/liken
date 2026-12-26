---
title: Database
weight: 10
toc: true
---

<!-- Generated from deploy/databases-crd.yaml by crdref. Do not edit. -->

# `Database`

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

A SQLite database replicated between nodes that mount it in this namespace.

## spec

The proposed schema and the nodes that should keep durable copies.

| Field | Type | Required | Description |
| --- | --- | --- | --- |
| <span id="spec--schema"></span>`schema` | string | yes | SQLite statements that create the tables and indexes, up to 128 KiB in UTF-8. Each table needs a non-null primary key. An edit may add a table or a column with a constant default, or add or remove an index. |
| <span id="spec--pagesize"></span>`pageSize` | integer | no | Bytes in each page of the file. SQLite writes whole pages, so a smaller page makes a small edit write less to the disk, and it makes a read of a large table slower. Choose 1024 for a small database that a program edits every second. After a change, the agent of each node writes the file again with the new size as soon as no pod of the node mounts the database. Until then, the copy works with the size that it has, which `status.pageSize` of its `DatabaseCopy` gives. Copies with different sizes replicate as usual. One of: `1024`, `2048`, `4096`. Default: `4096`. |
| <span id="spec--durable"></span>`durable` | [object](#specdurable) | no | Placement of keepers. By default two keepers can run on any two nodes. |

### spec.durable

Placement of keepers. By default two keepers can run on any two nodes.

| Field | Type | Required | Description |
| --- | --- | --- | --- |
| <span id="specdurable--copies"></span>`copies` | integer | no | Number of durable copies on distinct nodes. Defaults to two. With one copy, a drain can take the only node that has an edit offline. Have at least one more node that matches nodeSelector and can run a keeper. With exactly as many nodes as copies, no edit becomes durable while one of them is down, and SafeToEvict of a durable copy is never True. Default: `2`. |
| <span id="specdurable--nodeselector"></span>`nodeSelector` | [object](#specdurablenodeselector) | no | Nodes whose copies are durable, and that can run keepers. An empty or omitted selector matches all nodes. Cordoned nodes still count during a drain. When a node stops matching, the operator evicts its keeper, and another node gets one. |
| <span id="specdurable--tolerations"></span>`tolerations` | [\[\]object](#specdurabletolerations) | no | Taints that the keepers tolerate, as in `spec.tolerations` of a pod. A matching node with another taint gets no keeper and does not count, unless it has one already. The taints that Kubernetes sets itself, such as the one of a cordon, do not lower the count. Defaults to none. Every keeper stays 30 minutes on a node that is not ready or unreachable, or less with a toleration here. |

#### spec.durable.nodeSelector

Nodes whose copies are durable, and that can run keepers. An empty or omitted selector matches all nodes. Cordoned nodes still count during a drain. When a node stops matching, the operator evicts its keeper, and another node gets one.

| Field | Type | Required | Description |
| --- | --- | --- | --- |
| <span id="specdurablenodeselector--matchlabels"></span>`matchLabels` | map[string]string | no | Each key must have the given value on the node. Omit for no equality tests. |
| <span id="specdurablenodeselector--matchexpressions"></span>`matchExpressions` | [\[\]object](#specdurablenodeselectormatchexpressions) | no | All requirements must match in addition to `matchLabels`. Defaults to none. |

#### spec.durable.nodeSelector.matchExpressions[]

All requirements must match in addition to `matchLabels`. Defaults to none.

| Field | Type | Required | Description |
| --- | --- | --- | --- |
| <span id="specdurablenodeselectormatchexpressions--key"></span>`key` | string | yes | Node label to test, including its optional prefix. |
| <span id="specdurablenodeselectormatchexpressions--operator"></span>`operator` | string | yes | Whether the label value belongs to a set or the label exists. One of: `In`, `NotIn`, `Exists`, `DoesNotExist`. |
| <span id="specdurablenodeselectormatchexpressions--values"></span>`values` | []string | no | Label values for `In` or `NotIn`. Omit for existence tests. |

#### spec.durable.tolerations[]

Taints that the keepers tolerate, as in `spec.tolerations` of a pod. A matching node with another taint gets no keeper and does not count, unless it has one already. The taints that Kubernetes sets itself, such as the one of a cordon, do not lower the count. Defaults to none. Every keeper stays 30 minutes on a node that is not ready or unreachable, or less with a toleration here.

| Field | Type | Required | Description |
| --- | --- | --- | --- |
| <span id="specdurabletolerations--key"></span>`key` | string | no | Key of the taint. Omit it with `Exists` to tolerate every taint. |
| <span id="specdurabletolerations--operator"></span>`operator` | string | no | Whether the taint needs the given value. Defaults to `Equal`. One of: `Exists`, `Equal`. |
| <span id="specdurabletolerations--value"></span>`value` | string | no | Value of the taint for `Equal`. Defaults to the empty value. |
| <span id="specdurabletolerations--effect"></span>`effect` | string | no | Effect of the taint. Omit it to match every effect. One of: `NoSchedule`, `PreferNoSchedule`, `NoExecute`. |
| <span id="specdurabletolerations--tolerationseconds"></span>`tolerationSeconds` | integer | no | Seconds that a keeper stays after a `NoExecute` taint appears. Omit it to stay for good. |

## status

The schema and durable copies last observed by the operator.

| Field | Type | Required | Description |
| --- | --- | --- | --- |
| <span id="status--schema"></span>`schema` | string | no | Last accepted SQL in UTF-8. Agents apply only this value. Absent until the first acceptance and unchanged after a refusal. |
| <span id="status--observedgeneration"></span>`observedGeneration` | integer | no | Last `metadata.generation` checked, including refused changes. Absent before the first check. |
| <span id="status--readykeepers"></span>`readyKeepers` | integer | no | Number of nodes that match the selector and have a ready keeper. A keeper on another node does not count, because its copy is not durable. Absent until observed. |
| <span id="status--conditions"></span>`conditions` | [\[\]object](#statusconditions) | no | `SchemaAccepted` reports the last check. `InsufficientNodes` means that keepers can run on fewer nodes than requested. `Ready` tracks keepers of the accepted schema, and names the pods that a deletion waits for. `EvictionSafe` means that a drain of one node leaves a ready keeper, or every edit on another node that is up. It is false while an agent repairs a damaged copy of this `Database`. When a copy stays closed until a person acts, it names the node of that copy, and it is false with the reason `CopyClosed` when at most one keeper is ready. Check the copy's `SafeToRemove` before erasing a disk. Omitted until observed. |

### status.conditions[]

`SchemaAccepted` reports the last check. `InsufficientNodes` means that keepers can run on fewer nodes than requested. `Ready` tracks keepers of the accepted schema, and names the pods that a deletion waits for. `EvictionSafe` means that a drain of one node leaves a ready keeper, or every edit on another node that is up. It is false while an agent repairs a damaged copy of this `Database`. When a copy stays closed until a person acts, it names the node of that copy, and it is false with the reason `CopyClosed` when at most one keeper is ready. Check the copy's `SafeToRemove` before erasing a disk. Omitted until observed.

| Field | Type | Required | Description |
| --- | --- | --- | --- |
| <span id="statusconditions--type"></span>`type` | string | yes | Name of the condition. |
| <span id="statusconditions--status"></span>`status` | string | yes | Whether the condition holds. One of: `True`, `False`, `Unknown`. |
| <span id="statusconditions--reason"></span>`reason` | string | yes | Machine-readable cause of this status. |
| <span id="statusconditions--message"></span>`message` | string | yes | Explanation of this observation and what to do next. |
| <span id="statusconditions--observedgeneration"></span>`observedGeneration` | integer | no | The object's `metadata.generation` at the check, if known. |
| <span id="statusconditions--lasttransitiontime"></span>`lastTransitionTime` | string | yes | Time the status last changed in RFC 3339. |
