---
name: place-the-copies
description: "Choose how many durable copies a replicated SQLite database has and on which nodes, with spec.durable.copies and spec.durable.nodeSelector, and take a node through its life: add a durable node, use nodes with taints through spec.durable.tolerations, move the copies, drain a node for maintenance, tell SafeToEvict from SafeToRemove, check SafeToRemove before a disk is erased, remove a copy from a node that stays, remove a node, and handle a machine that is gone for good or only away. Use when declaring a Database for data that matters, before draining, reinstalling, or deleting a node that has copies, when a node should no longer keep a copy, when a deleted DatabaseCopy comes back, when a Database shows a Shortage, or when a DatabaseCopy waits for a node that will not return."
---

This skill is the guide at https://liken.sh/sqlite/docs/guides/place-the-copies/, emitted for agents. Before the first command that reaches a cluster, run `kubectl config current-context` and confirm that it names the cluster the person means. A `liken` command that takes a deployment directory reaches that directory's cluster, whatever the context is.

# Place the durable copies

A database has a copy on every node where a pod used it. Those copies
come with the pods. The *durable* copies are the ones that you plan: the
operator keeps a small pod, a keeper, on as many nodes as you ask for,
so that these nodes always have the data.

## Choose the nodes

Label the nodes that should keep the data. Choose machines that stay on
and have a disk that you trust, and that do not all fail together:

    kubectl label node node-1 node-2 node-3 example.com/durable=true

Then name the label and the number of copies in the `Database`:

```yaml
spec:
  durable:
    copies: 2
    nodeSelector:
      matchLabels:
        example.com/durable: "true"
```

`copies` is also the number of nodes that must have an edit before the
agent calls it [durable](https://liken.sh/sqlite/docs/guides/safe-writes/). So it sets how many
disks can fail at once: one less than `copies`.

**Have at least one durable node more than `copies`**, and make sure that a
keeper [can run there](#nodes-with-taints). A cluster with one node cannot do
this. With exactly `copies` durable nodes, you cannot take one down without a
wait:

- Every durable node must have an edit before it is durable. While one of
  them reboots, no edit becomes durable, and a program that waits for the
  answer waits until the node is back.
- [`SafeToEvict`](#does-the-disk-come-back) of a durable copy is never
  `True`, because there are fewer than `copies` *other* durable nodes.

- **`copies: 2` with three labeled nodes** is a good start. One disk can
  fail with no loss of a durable edit. When a node with a keeper fails,
  Kubernetes moves the keeper to the third node after 30 minutes, and
  writes become durable again when the copy there is filled. If a pod of
  yours already gave the third node a copy, that copy counts too, and
  there is no pause.
- **`copies: 2` with two labeled nodes** loses nothing when one disk
  fails, but no edit becomes durable while one of the two is down, also
  during a reboot.
- **`copies: 3` with four or more labeled nodes** is for data that must
  survive two failed disks.
- **`copies: 1`** is for a cluster with one node, or for data that you
  can make again. A failed disk loses what no other node has, and a durable
  answer
  [says less](https://liken.sh/sqlite/docs/concepts/promises-and-limits/#what-a-durable-answer-does-not-say).

Set a `nodeSelector` for data that matters. Without one, every node that
has a copy is a durable node. A write can then be confirmed by any of
them, also by a laptop that leaves the next day, and
[`catchUp`](https://liken.sh/sqlite/docs/guides/safe-writes/#read-your-writes-on-another-node)
has to ask almost all of them.

### Nodes with taints

A keeper is a pod, so a taint keeps it away from a node. Name the taints
that the keepers may ignore in `spec.durable.tolerations`, as in the
`tolerations` of a pod. This one lets them run on control-plane nodes:

```yaml
spec:
  durable:
    tolerations:
      - key: node-role.kubernetes.io/control-plane
        operator: Exists
        effect: NoSchedule
```

A node that matches the selector and has a taint that no toleration
covers gets no keeper, and does not count as a place for one. A keeper
that runs there already stays, unless the taint has the effect
`NoExecute`. The taints that Kubernetes sets itself, such as the one of a
cordoned node, do not change the count.

## See where the copies are

    kubectl -n example get databases.sqlite.liken.sh,databasecopies

`Copies` of the `Database` is the number that you asked for. `Keepers`
is the number of nodes that match the selector and have a ready keeper,
and `Ready` is `True` when that is all of them. `Shortage` is `True` when
keepers can run on fewer nodes than `copies`. Each `DatabaseCopy` is the
copy of one node, and its name is `<database>-<node>`.

To ask a script to wait for the keepers:

    kubectl -n example wait databases.sqlite.liken.sh/progress --for=condition=Ready --timeout=5m

## Add a durable node

1. Label the node.
2. Raise `copies`, if you want one more copy. Without that, the new node
   is one more place where a keeper *can* run, and none starts there
   while the others are up and no copy [waits for you](#when-a-copy-waits-for-you).
3. Wait until its `DatabaseCopy` shows `Ready` as `True`.

When you raise `copies`, new writes need the new number of nodes at
once. A write that was durable before can still be on fewer nodes until
the new copy is filled.

## Move the copies to other nodes

Move them one node at a time, with the label:

1. Label the new node, and remove the label from the old one:

       kubectl label node node-4 example.com/durable=true
       kubectl label node node-1 example.com/durable-

2. Wait until the `Database` is `Ready` again before the next node.

The operator evicts the keeper of the old node, and Kubernetes starts one
on a node that matches. The eviction goes through the
`PodDisruptionBudget`, so the operator moves one keeper at a time. The
`Event` `KeeperEvicted` on the `Database` names the node. The agents stop
counting the old node as a durable one at once.

You can also change the `nodeSelector` itself. The operator then starts
all the keepers of the new selector first, and stops the old ones when
the new ones are ready. Until then, `Ready` is `False` with the reason
`MovingKeepers`.

The copy on the old node stays there, and keeps receiving edits. To
remove it, see
[Remove a copy from a node that stays](#remove-a-copy-from-a-node-that-stays).

## Does the disk come back?

Two conditions of a `DatabaseCopy` say what may happen to its node. The
difference between them is the disk:

| | `SafeToEvict` | `SafeToRemove` |
|---|---|---|
| Use it before | a drain, a reboot, or an upgrade. The node comes back with its disk. | the disk is erased, replaced, or taken away. |
| `True` means | The copy can be offline for a while. Enough other durable nodes have every edit of it, or the node that wrote the edit is connected and still sends it. | The files can be deleted, for a durable copy only [while no program writes](#before-you-erase-or-remove-a-disk). Enough other durable nodes have every edit and every lost edit record of it, and no pod mounts the copy. |
| While a pod mounts the copy | It can be `True`. | It is always `False`, because the pod can write at any moment. |

"Enough" is `spec.durable.copies`, and a node counts only while it is
connected. Never erase a disk because `SafeToEvict` is `True`: an edit can
be on its way from another node, and this copy can still be needed. `SafeToEvict`
also does not count the [lost edit records](https://liken.sh/sqlite/docs/guides/troubleshoot/#an-edit-is-gone)
that other nodes made. A record that only this copy has is gone with the disk.
`SafeToRemove` counts those records.

A node that loses its power cannot tell the others. Their agents count it for
up to about 30 seconds more, and both conditions can stay `True` for that long
although they are not true any more. It takes longer when the agent cannot reach
the API server to change them.

The column `Safe` of a `DatabaseCopy` is `SafeToRemove`.

When `SafeToRemove` is `True` and a pod wants to mount the copy, the agent
first sets it to `False` with the reason `Mounted`. The pod starts only after
the API server has that. So while the API server is away, a pod can have to
wait. The agent does this because a late mount loses nothing, but somebody who
trusts a wrong `True` destroys data. A pod that has the copy already goes on,
and so does one that comes back to a copy that was in use.

## Drain a node for maintenance

    kubectl get databases.sqlite.liken.sh -A -o custom-columns='NAMESPACE:.metadata.namespace,NAME:.metadata.name,SAFE:.status.conditions[?(@.type=="EvictionSafe")].status'
    kubectl drain node-1 --ignore-daemonsets

`EvictionSafe` of the `Database` is `True` when another keeper stays ready
during the drain. When only one keeper is ready, it is `True` when the
copy of that keeper is `SafeToEvict`. It is `False` while an agent repairs
a damaged copy of the database, because that copy needs the rows of the
others. It is also `False` when a copy
[waits for you](#when-a-copy-waits-for-you) and at most one keeper is ready. The message of the condition says
[what it waits for](https://liken.sh/sqlite/docs/guides/troubleshoot/#a-database-is-not-ready).
When it is `False`, the drain can still succeed, and the only running copy
with some of the edits can be offline until the node is back.

A node without a keeper can have edits that nobody else has too. Look at
its copies before you drain it:

    kubectl get databasecopies -A --field-selector spec.node=node-1 -o custom-columns='NAMESPACE:.metadata.namespace,NAME:.metadata.name,EVICT:.status.conditions[?(@.type=="SafeToEvict")].status'

The drain stops the pods, the keepers included. The agent is part of a
`DaemonSet`, so it stays. Before the last volume of a copy is gone, the
agent waits up to 4 minutes for another node to confirm the last edits
of this one. When no other node is in reach, the drain goes on after
that time, and the edits stay on the disk of the node.

A keeper that the drain stops starts again on another matching node, if there
is one without a keeper that can run it. If that node had no copy, it gets one
and is filled. Until you turn the drained node off, its copy still counts for a
durable answer. So before you reboot a durable node, wait until `SafeToEvict`
of its copies is `True`, with the command above. Enough other durable nodes are
connected then, and edits become durable while the node is off. With exactly
`copies` durable nodes it stays `False`, even if `EvictionSafe` was `True`
before the drain. You can still reboot the node, but [no edit becomes
durable](#choose-the-nodes) until it is back.

A `PodDisruptionBudget` normally allows one keeper of a database to be stopped at
a time. When you drain several durable nodes at once, a drain waits
until the keeper of the other one is ready somewhere. When every durable
node is cordoned, the last drain waits until you uncordon one.

After the maintenance:

    kubectl uncordon node-1

The copy catches up by itself. Wait until the `DatabaseCopy` objects of
the node are `Ready` before you drain the next node.

## When a copy waits for you

Some problems of a disk need a person. The copy on that node then stays closed,
and its keeper is not ready. `SafeToRemove` and `SafeToEvict` of the
`DatabaseCopy` are `False` with one of these reasons:

| Reason | What is wrong | What to do |
|---|---|---|
| `DamagedFileNotKept` | The file is damaged, and the agent cannot keep a copy of it. | See [A damaged file that cannot be kept](https://liken.sh/sqlite/docs/guides/damaged-copy/#a-damaged-file-that-cannot-be-kept). |
| `FileDamaged` | The agent has a copy of the damaged file, and cannot make the file again. | See [The condition `Damaged`](https://liken.sh/sqlite/docs/guides/damaged-copy/#the-condition-damaged). |
| `DiskFull` | The disk has no room. The file is healthy, but it can lack rows after a repair. The condition `Damaged` is `True` then. | See [The disk is full](https://liken.sh/sqlite/docs/guides/troubleshoot/#the-disk-is-full). |
| `DiskFailed` | The disk gives errors. The file is healthy, but it can lack rows after a repair, as with `DiskFull`. | See [The condition `DiskFailed`](https://liken.sh/sqlite/docs/guides/damaged-copy/#the-condition-diskfailed). |

The other nodes go on. So that you can still drain one of them, the operator does
two things while the copy waits:

- **It adds a keeper on another node.** This needs a free node that
  `spec.durable.nodeSelector` matches. That node gets a new durable copy of the
  database, even if it had none before. The Normal `Event` `SpareKeeperAdded` on the
  `Database` says so. When the first copy is open again, the number of keepers
  goes back to `copies`. Kubernetes chooses which keeper goes, so it can be the one
  on the first node. **The new copy stays on its node.** You can
  [remove it](#remove-a-copy-from-a-node-that-stays) only after you remove the label.
- **It raises `maxUnavailable` of the `PodDisruptionBudget`** from 1 by the number of
  keepers that wait, so that these do not use up the budget. The number always
  leaves one keeper, unless there is only one.

If a node must never have a copy of this database, make sure that the
`nodeSelector` does not match it. Without a `nodeSelector`, every node matches.

## Before you erase or remove a disk

A drain does not prove that the data is elsewhere. Check it before you
reinstall a machine, replace its disk, or remove the node:

1. If the node is a durable one, make sure that `copies` *other* nodes
   can have the data. With exactly `copies` labeled nodes, label another
   one first.
2. Drain the node. Delete the pods of a `DaemonSet` of your own that
   mounts the database too, for example by excluding the node from it,
   because `SafeToRemove` stays `False` while a pod mounts the copy.
3. If the node is a durable one, stop the programs that write to its databases, on
   every node. **Do not take the disk of a durable copy away while programs write.**
   An edit on another node can become durable because this copy has it, just after the
   agent found that the copy is not needed. Without the disk, that edit has one copy
   less than the program was told, and can be lost with the next disk. This is only for
   a disk that is erased or taken away for good, and not for a drain, a restart, or an
   update of the node.
4. Wait one minute, for every node, durable or not. The agent does not write its
   conditions at every moment, and it can still
   [count a node that just lost its power](#does-the-disk-come-back).
5. Look whether this node and the other durable nodes are `Ready`:

       kubectl get nodes

   When this node is not, its conditions are old, and they prove nothing. When
   another durable node is not, wait one more minute before the next step.
6. Read the condition `SafeToRemove` of each copy on the node, in the
   column `Safe`:

       kubectl get databasecopies -A --field-selector spec.node=node-1

7. When it is `True` for every copy, power the machine off or erase the disk. If
   another durable node fails before that, go back to step 4. Start the programs
   again at the end.

It can take a moment after the drain until it is `True`. When it stays `False`, the message of the
condition says why:

    kubectl get databasecopies -A --field-selector spec.node=node-1 \
      -o jsonpath='{range .items[*]}{.metadata.ownerReferences[0].name}: {.status.conditions[?(@.type=="SafeToRemove")].message}{"\n"}{end}'

[Troubleshoot](https://liken.sh/sqlite/docs/guides/troubleshoot/#a-copy-is-not-safe-to-remove)
lists the causes. While programs on other nodes write, it can stay `False` for as long
as they do. A node that comes back with an empty disk gets its copies again when the
first pod mounts them.

### One disk at a time

The agent of a node writes these conditions. When the machine is off, they are
as old as its last report, and nobody corrects them.

Two durable copies can both be `SafeToRemove` at the same moment, each one
because the other has the data. When you erase both disks, that data can be
gone. So erase one disk, and wait until the other nodes no longer count on it
before you look at the next one:

1. Power off the first machine, or erase its disk, and keep it off for now.
2. Look at the metrics of the agent on the next node. Find its pod, and
   forward the port:

       kubectl -n liken-system get pods -l app=sqlite-operator-node -o wide
       kubectl -n liken-system port-forward pod/<pod> 9200

   In a second shell, wait until the link to the first node is down. For
   `node-1`, the value has to be 0:

       curl -s http://localhost:9200/metrics | grep 'sqlite_peer_link_up{peer="node-1"}'

   After the power goes off, this normally takes less than a minute.
3. Wait one more minute, because the agent does not write its conditions
   at every moment.
4. Now do the steps above for the next node, and read the column `Safe`
   again. A value that you read before does not count.

You can start the first machine again after step 2. The other nodes count its
new copy only for what that copy has confirmed since.

## Remove a copy from a node that stays

A node on which a pod once mounted a database keeps the copy, and takes
every edit. When no pod on it needs the database any more, delete its
`DatabaseCopy`. The agent of the node decides what happens then, so the
`Node` has to be `Ready`. For a node that does not answer, see
[A machine that is gone for good](#a-machine-that-is-gone-for-good).

    kubectl -n example delete databasecopy progress-node-1

The agent of that node then moves the files away, and posts the `Event`
`CopyRemoved` on the `Database`. The files stay under `kept/` in the
[directory of the copies](https://liken.sh/sqlite/docs/guides/install/#choose-the-directory-of-the-copies)
[for at least 30 days](https://liken.sh/sqlite/docs/guides/back-up-and-restore/#a-database-that-was-deleted),
and then the agent deletes them. When a pod mounts the database there
later, the node gets a new copy from the others.

The agent does this only when nothing is lost by it. So it first compares the
copy with the other durable nodes, until `spec.durable.copies` of them have
answered and have everything. This normally takes a moment, and at most a
minute. When the copy has to stay, the agent makes the `DatabaseCopy` again,
and an `Event` on the new object says why:

| `Event` | Why the copy stays | What to do |
|---|---|---|
| `NodeIsDurable` | The node matches `spec.durable.nodeSelector`. | Remove the label of the node first. |
| `CopyIsMounted` | A pod on the node mounts it, or was about to in the last 5 minutes. | Move the pod, and delete the object again. |
| `EditsNotHeldElsewhere` | Too few durable copies are known to have everything that this one has, or too few durable nodes answered within a minute. | Nothing. When enough of them are known to have it, the copy goes by itself. |

After `EditsNotHeldElsewhere`, `SafeToRemove` becomes `True` with the reason
`DeletedBefore` when enough other durable copies have answered since then and
have everything. The operator then deletes the object, and the agent compares
once more and moves the files away. While too few have answered, the reason is
[`WaitingForAnswers`](https://liken.sh/sqlite/docs/guides/troubleshoot/#a-copy-is-not-safe-to-remove),
and the message names the nodes. When a pod mounts the copy before it goes, the
copy stays, and you have to delete the object again.

To prevent new copies, limit the
pods that use the database to a few nodes.

## Remove a node from the cluster

1. Do the steps of
   [Before you erase or remove a disk](#before-you-erase-or-remove-a-disk).
2. Power off the machine. While its agent runs, it still takes part, and
   [can confirm writes](#power-it-off-first).
3. Delete the `Node`:

       kubectl delete node node-1

The operator then deletes the `DatabaseCopy` objects of that node. When
the last report of a copy had edits that no other node had, it posts the
Warning `NodeLeftWithUnsentEdits` on the `Database`.

On a `liken` cluster, follow
[Remove a node](https://liken.sh/docs/guides/remove-nodes/), and check
`SafeToRemove` as in step 1 after its drain.

## A machine that is gone for good

A machine that failed can have had edits that no other node has. The
operator cannot know whether it returns, so it keeps the node in its
lists. While it does, two things can wait for it: a request to
[catch up](https://liken.sh/sqlite/docs/guides/safe-writes/#read-your-writes-on-another-node),
and a new copy that is not filled yet. A machine that is off and never
had a copy of the database holds up neither. The condition `CaughtUp` of
a `DatabaseCopy` names the nodes that it waits for.

### Power it off first

Delete the `Node` or a `DatabaseCopy` of the machine only when the machine
is off, or when its disk is erased. A `Node` that is `NotReady` can still
run, and be cut off from the API server only. Its agent then does not
learn of the deletion, and can go on confirming the writes of nodes that
it still reaches. The other nodes no longer ask it. So a `catchUp` on
another node can answer without an edit that was durable. The edit is not
lost, and it arrives when the nodes are connected again. The same rule
applies when you delete a pod by force on a node that does not answer.

When you cannot look at the machine, cut its power, for example at the
switch or through its management controller.

### Say that it will not return

Delete the `Node`:

    kubectl delete node node-1

When the machine is still a node of the cluster and only its disk was
erased or replaced, nothing is left to do. Its agent reports that it has
no copy, and the others stop waiting.

When the `Node` has to stay in the cluster, for example because the
machine gets a new disk later, power the machine off and delete the
`DatabaseCopy` objects of the node instead. For a machine that is off, a
deleted `DatabaseCopy` says that this copy is gone, and no other copy
waits for it any longer:

    kubectl get databasecopies -A --field-selector spec.node=node-1
    kubectl -n example delete databasecopy progress-node-1

The edits that only this machine had are lost. The edits that were
durable are on the other durable nodes.

## A machine that is only away

Do nothing. A node can be off for weeks. When it returns, its agent
compares its copies with the others, takes what it missed, and sends the
edits that it still had. An old edit of that node loses to a newer edit
of the same row, and stays in the
[lost edit records](https://liken.sh/sqlite/docs/concepts/conflicts/#a-lost-edit-is-recorded)
for 30 days.

The same happens when you deleted the `Node` or the `DatabaseCopy` of a
machine that returns after all. When its copy has edits that no other
node has, its agent creates the `DatabaseCopy` again, and the edits
arrive. When it has none and no pod needs it, the agent may remove the
copy, as
[above](#remove-a-copy-from-a-node-that-stays).

The certificate of an agent is valid for 90 days. After a longer
absence, the kubelet gets a new one first, and no step by hand is
needed.
