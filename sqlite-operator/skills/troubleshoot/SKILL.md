---
name: troubleshoot
description: "Find out why a pod with a sqlite.liken.sh volume does not start, why a schema is not accepted or a Database is not Ready, why a DatabaseCopy is not Ready, not SafeToRemove or SafeToEvict, or full, why nodes do not exchange edits, and where an edit went. Use when kubectl does not find a Database that exists or names databases.postgresql.cnpg.io, when a pod is stuck in ContainerCreating with a SQLiteMountFailed or SQLiteVolumeRefused Event, when a pod has the Event SQLiteDatabaseGone, when a Database shows SchemaRejected, WaitingForKeepers, or MovingKeepers, when a Database stays in Terminating with DeletionWaitsForPods, when a deleted DatabaseCopy comes back with NodeIsDurable, CopyIsMounted, or EditsNotHeldElsewhere, when a program gets SQLITE_BUSY, SQLITE_FULL, disk I/O error (6410), or no durable answer, when the write-ahead log of a copy grows or the alert SQLiteLogLarge fires, when an edit is gone, or when the agents' CA key is compromised."
---

This skill is the guide at https://liken.sh/sqlite/docs/guides/troubleshoot/, emitted for agents. Before the first command that reaches a cluster, run `kubectl config current-context` and confirm that it names the cluster the person means. A `liken` command that takes a deployment directory reaches that directory's cluster, whatever the context is.

# Troubleshoot

Start with the objects. The conditions say what is true now, and the
`Event`s say what changed in the last hour:

    kubectl -n example get databases.sqlite.liken.sh,databasecopies
    kubectl -n example describe databases.sqlite.liken.sh progress
    kubectl -n example describe databasecopies --show-events
    kubectl -n example describe pod <pod>

Without `--show-events`, `kubectl describe` leaves out the `Event`s when it
describes more than one object.

The log of the agent has more detail. Find the pod of the node first:

    kubectl -n liken-system get pods -l app=sqlite-operator-node -o wide
    kubectl -n liken-system logs <pod> -c agent

## kubectl does not find the `Database`

Other operators have a kind `Database` too. When one of them is in the cluster,
`kubectl get databases` can show nothing, and a command that names a `Database` can
fail although it is there. With CloudNativePG, the error is:

    Error from server (NotFound): databases.postgresql.cnpg.io "progress" not found

`kubectl` then took the kind of the other operator. Use the full name, as all commands
of this manual do, or the short name `sqlitedb`:

    kubectl -n example get databases.sqlite.liken.sh
    kubectl -n example get sqlitedb

`databasecopies` works as it is.

## A pod does not start

**No pod is there.** The API server refuses a pod that mounts the volume
with `subPath` or `subPathExpr`. The `ReplicaSet` of the `Deployment`, or
the `StatefulSet`, the `DaemonSet`, or the `Job`, then has a Warning
`FailedCreate`:

    kubectl -n example get events --field-selector reason=FailedCreate

The message names the policy `sqlite-volumes-without-subpath`, and says:

    A container mounts a volume of the driver sqlite.liken.sh with subPath or subPathExpr.

Mount [the whole volume](https://liken.sh/sqlite/docs/reference/volume/#the-files) at a directory
of its own, and open `database.sqlite` in it.

**The pod waits.** A pod whose volume cannot be mounted stays in
`ContainerCreating`. The kubelet tries again by itself. The `Event`s on the
pod have the cause:

* **`SQLiteVolumeRefused`**: the attributes of the volume are wrong. The
  message names the wrong one. A volume can have `database` and
  `waitForData` only.
* **`SQLiteMountFailed`**: the message starts with the `Database` and
  has one of these causes:
  * The `Database` does not exist in the namespace of the pod. Check the
    name and the namespace.
  * `DatabaseBeingDeleted`: see
    [A deleted `Database` stays](#a-deleted-database-stays).
  * The agent has not read the `Database` objects from the API server since
    its start. It mounts nothing before that, because its copy could be one
    of a deleted `Database`. Check that the node reaches the API server.
  * `StillSafeToRemove`: the `DatabaseCopy` can still say that
    [the disk is safe to erase](https://liken.sh/sqlite/docs/guides/place-the-copies/#before-you-erase-or-remove-a-disk).
    The agent first corrects that at the API server, and the pod starts after
    it. Check that the node reaches the API server. Pods that already have the
    copy go on.
  * The `Database` has no accepted schema. See
    [A schema is refused](#a-schema-is-refused).
  * The copy is still filling, and the pod has `waitForData`. The pod
    starts when the copy is filled or the time ends. When it takes long,
    see [A copy is not ready](#a-copy-is-not-ready).
    `SQLiteCopyStillFilling` means that the time ended and the pod starts
    now. The program can miss rows until the `DatabaseCopy` is `Ready`.
  * The copy is not open yet, for example because the agent repairs a
    damaged file. The attempt to mount ends after 90 seconds, and the
    message says what the agent does. The pod starts when the copy is open.
    See [A copy is not ready](#a-copy-is-not-ready).
  * The copy is damaged, and the agent cannot make it again, or cannot keep the
    damaged file. The pod can run on another node. See
    [A copy is damaged](#a-copy-is-damaged).
  * The agent does not answer. See
    [The agent does not start](#the-agent-does-not-start).

When the message of the kubelet is `driver name sqlite.liken.sh not
found in the list of registered CSI drivers`, the plugin does not run on
that node. Look at the pod of the `DaemonSet` `sqlite-operator-node`
there.

## The agent does not start

Find the pod of the node [as above](#troubleshoot), and look at it:

    kubectl -n liken-system describe pod <pod>

**The container fails, and its log says that the directory `is on
tmpfs`** or on an overlay. The directory of the copies is not on a disk.
[Choose the directory of the copies](https://liken.sh/sqlite/docs/guides/install/#choose-the-directory-of-the-copies)
shows what to change. On a `liken` machine, declare a partition for pod
storage.

**The pod stays in `ContainerCreating`** and waits for the volume
`peer-tls`. The operator has not signed its certificate:

1. Check that the operator runs: `kubectl -n liken-system get
   deployment sqlite-operator`.
2. Look for an `Event` with the reason `SQLiteCertificateDenied` or
   `SQLiteCertificateFailed` on the pod. The message has the reason:

   | Reason | What to do |
   |---|---|
   | `NotNodePod` | The pod is not from the `DaemonSet` `sqlite-operator-node`. The operator signs for no other pod, so remove the volume from it. |
   | `DaemonSetReplaced` | The pod is from an older `DaemonSet` of the same name. Delete the pod. |
   | `NoProjection` | The pod has no `podCertificate` volume for this signer. |
   | `PodGone`, `WrongNode`, `WrongServiceAccount` | The request does not match a pod that exists. The kubelet makes a new one for a new pod. |
   | `SigningFailed` | The operator failed several times. Its log has the error. |

3. Look at the requests:
   `kubectl -n liken-system get podcertificaterequests`.

At the first start, one `FailedMount` that says that the credential bundle
is not issued yet
[is normal](https://liken.sh/sqlite/docs/guides/install/#apply-the-manifests). One Warning
`Unhealthy` at the start of a pod of the agent, or of a keeper, is harmless
too: a readiness probe ran before the container was ready.

**The container `agent` runs and is not ready.** Ask it what it waits for:

    kubectl -n liken-system port-forward pod/<pod> 9203
    curl http://localhost:9203/ready

The agent is ready when it has read the `Database`, `Node`, and
`DatabaseCopy` objects and the list of the other agents from the API server
once, and listens for the other agents. The answer is empty when the agent is
ready, and otherwise names what is missing. The cause is almost always the
API server, so check that the node reaches it. A later outage does not make
the agent unready, and neither does a copy that is not open. For that, look at the [`DatabaseCopy`](#a-copy-is-not-ready).

The databases stay usable for the pods that run, while the agent is
away. New pods cannot mount, and no edit leaves the node.

## The agent stops and starts again

The Warning `AgentStopped` on each `DatabaseCopy` of a node says that the agent
ended because of an error. The kubelet starts it again. Until then, the copies of
that node get no edits from other nodes. The message has the error.

Some errors name a limit of the node that everything running as root shares:

- **`fs.inotify.max_user_instances`**: the default of the kernel is 128, and a node
  with many pods can use all of it. The agent needs 3 instances, and one more for
  the logs of all copies together.
- **`fs.inotify.max_user_watches`**: the agent needs 2 watches for each open copy.

Raise the limit on the node with `sysctl`, for example:

    sysctl -w fs.inotify.max_user_instances=8192

To keep it after a reboot, put the setting into a file in `/etc/sysctl.d/`. A
`liken` machine already has this value.

## A schema is refused

The condition `SchemaAccepted` is `False` with the reason
`SchemaRejected`, and the column with the same name shows it. The message
names the statement and the rule.
[Change the schema](https://liken.sh/sqlite/docs/guides/change-the-schema/#what-a-schema-can-have)
has what to write instead. The last accepted schema stays in force, so
the programs that run are not affected.

## A `Database` is not ready

The condition `Ready` has one of these reasons:

| Reason | Cause | What to do |
|---|---|---|
| `KeepersReady` | Every durable copy that you asked for is ready. | Nothing. |
| `Starting` | The `Database` is new, and its keepers start. Its `Event` is a normal one. | Wait. After 5 minutes, the reason says what is missing, and its `Event` is a Warning. |
| `NoAcceptedSchema` | The first schema was refused. | See [A schema is refused](#a-schema-is-refused). |
| `InvalidNodeSelector` | `spec.durable.nodeSelector` is not a valid selector. The message has the error. The keepers that run stay. | Correct the selector. |
| `WaitingForKeepers` | Fewer keepers are ready than `copies`. | See below. |
| `DeletionWaitsForPods` | Somebody deleted the `Database`, and pods still use it. | See [A deleted `Database` stays](#a-deleted-database-stays). |
| `MovingKeepers` | The selector or a label changed. Either the new keepers are not all ready, or the message names the nodes that a keeper still has to leave. | Wait. If it takes long, look at the keeper pods as below. See also [Move the copies to other nodes](https://liken.sh/sqlite/docs/guides/place-the-copies/#move-the-copies-to-other-nodes). |

For `WaitingForKeepers`, look at the keeper pods:

    kubectl -n example get pods -l sqlite.liken.sh/database-uid -o wide

- **No pod is there, or fewer than `copies`**: the condition
  `InsufficientNodes` is `True` with the reason `TooFewMatchingNodes`.
  Label more nodes, tolerate their taints with
  [`spec.durable.tolerations`](https://liken.sh/sqlite/docs/guides/place-the-copies/#nodes-with-taints),
  or lower `copies`. When the pods are missing for
  another reason, such as a quota or a policy of the namespace, the
  `ReplicaSet` of the keepers has a Warning that says so:
  `kubectl -n example get events --field-selector reason=FailedCreate`.
- **A pod is `Pending`**: the nodes that are left are cordoned, are
  full, have a taint that the keepers do not tolerate, or have a keeper
  of the database already. The `Event`s of the pod say which.
- **A pod is `ContainerCreating`**: see
  [A pod does not start](#a-pod-does-not-start).
- **A pod runs and is not ready**: see
  [A copy is not ready](#a-copy-is-not-ready). When the copy is `Ready` and its
  keeper is not, the copy still has to catch up. A keeper is ready only when its
  copy has caught up once with the other durable copies since its file was opened,
  was filled again, or lost something. The condition `CaughtUp` of the
  `DatabaseCopy` names the nodes that it waits for. With two durable nodes, this
  happens when one of them restarts while the other one is off. Start the other
  one. A short absence of a node later changes nothing.

The other two conditions tell you about a drain:

| Condition | Reason | Meaning |
|---|---|---|
| `EvictionSafe` | `SpareKeeperReady` | Another keeper stays ready during a drain. When the message names nodes, their copies [wait for you](https://liken.sh/sqlite/docs/guides/place-the-copies/#when-a-copy-waits-for-you) |
| | `HeldElsewhere` | One keeper is ready, and its copy is [`SafeToEvict`](https://liken.sh/sqlite/docs/guides/place-the-copies/#does-the-disk-come-back) |
| | `Starting` | The `Database` is new, as for `Ready`. Wait before you drain a node |
| | `CopyClosed` | The copies on the nodes in the message [wait for you](https://liken.sh/sqlite/docs/guides/place-the-copies/#when-a-copy-waits-for-you), and at most one keeper is ready. A drain can leave no durable copy that is available. This does not end by itself, so help those copies first |
| | `CopyRepairing` | The agents of the nodes in the message repair a damaged copy, and need the rows of the other copies. This comes before every other reason. Wait, at most about 10 minutes for a copy. When it takes longer, read the condition `Damaged` of its `DatabaseCopy` |
| | `NoSpareKeeper` | At most one keeper is ready, and its copy is not `SafeToEvict`. When a copy still has to catch up, the message says what it waits for |
| | `AgentsUnavailable` | The `DaemonSet` `sqlite-operator-node` is being rolled out, or one of its pods is not ready, or became ready less than 30 seconds ago. See [The agent does not start](#the-agent-does-not-start) |
| | `PlacementChanging` | The keepers are moving to other nodes |
| `InsufficientNodes` | `EnoughMatchingNodes`, `TooFewMatchingNodes` | Whether keepers can run on as many nodes as `copies`. The labels and the taints of the nodes count. The column `Shortage` shows it |
| | `CannotCountNodes` | The selector is not valid |

The Warning `NodeLeftWithUnsentEdits` says that a `Node` was deleted, and
that its last report had edits that no other node had. When the disk of that
machine still works, start the machine again, and the edits arrive.

These `Event`s report normal work, and need nothing from you:
`KeeperDeploymentCreated`, `KeeperBudgetCreated`,
`KeeperDeploymentRepaired`, `KeeperBudgetRepaired`, `KeeperEvicted`,
`KeepersMoved`, `CopyRemoved`, and `PageSizeChanged`, which says that the file has the
[size of the pages](https://liken.sh/sqlite/docs/guides/add-a-database/#choose-the-size-of-the-pages) that you
chose. `SpareKeeperAdded` says that another node got a
durable copy, because
[a copy waits for you](https://liken.sh/sqlite/docs/guides/place-the-copies/#when-a-copy-waits-for-you).

## A deleted `Database` stays

A `Database` that you delete stays in `Terminating` while a pod uses it,
as a `PersistentVolumeClaim` does. The condition `Ready` has the reason
`DeletionWaitsForPods`, and its message names the pods. The programs keep
working, and the copies go on exchanging edits. No new pod can mount the
`Database`, on any node: it stays in `ContainerCreating`, and its `Event`
`SQLiteMountFailed` has the reason `DatabaseBeingDeleted`.

Delete the workloads that own these pods, and the `Database` goes. Do not
delete only the pods. Their replacements cannot start, and hold up the
deletion too. The keepers do not hold it up.

When no pod is named and the `Database` stays, the operator does not run.
[Remove the operator](https://liken.sh/sqlite/docs/guides/install/#remove-the-operator) says what
to do then.

## A pod has a database that is gone

The Warning `SQLiteDatabaseGone` on a pod says that its `Database` was
deleted, or deleted and made again, while the pod had the copy mounted.
Normally a `Database` waits for its pods. So this happens, for example, when
somebody removed its finalizer by hand.

The program can still read and write the file, but its edits reach no other
node. The [`ready`](https://liken.sh/sqlite/docs/reference/notify-socket/#ready) request answers
`false` with the reason `DatabaseGone`, and
[`sqlite_copies_without_database`](https://liken.sh/sqlite/docs/reference/metrics/#the-copies)
counts the copy.

Delete the pod. The new pod mounts the copy of the present `Database`. When
there is none, it waits until you make one.

When the last pod has left the old files, the agent moves them to `kept/`.
To get the edits of the pod back, take them
[from there](https://liken.sh/sqlite/docs/guides/back-up-and-restore/#a-database-that-was-deleted).

## A copy is not ready

The condition `Ready` of the `DatabaseCopy` has one of these reasons:

| Reason | Cause | What to do |
|---|---|---|
| `Compared` | The copy has everything that a durable copy with all the data had a short time ago. While a program writes very many rows, the copy can be behind with the newest ones, although it is ready. | Nothing. |
| `Filling` | The copy waits for a comparison with a durable copy that has everything itself, or with every other copy when no other durable one exists. A durable copy that still fills, or that lost its disk, does not count. When the first comparison took longer than a minute, the others can have written much since, so the copy waits for a second one. It waits for a second one too when the first left out rows, for example a row that cannot leave its node. | Wait. If it takes long, see [The nodes do not reach each other](#the-nodes-do-not-reach-each-other). When a machine is gone for good, [power it off](https://liken.sh/sqlite/docs/guides/place-the-copies/#power-it-off-first), and then delete its `Node`. |
| `NoAcceptedSchema` | The agent knows no accepted schema. | See [A schema is refused](#a-schema-is-refused). |
| `WaitingForSchema` | Other nodes sent rows with a table or a column that this copy does not have yet. | Wait until the node has the new schema. If it stays, check the agent's log and its access to the API server. |
| `SchemaRefused` | The copy cannot take the accepted schema. An `Event` with the same reason has the error. | Read the message. A full disk is one cause. |
| `NoDatabaseCopy` | The agent waits until the API server has its `DatabaseCopy`. The copy exchanges no rows before that. You see this reason only in the answer to `ready`. | Check that the agent reaches the API server. |
| `DatabaseGone` | The `Database` was deleted while a pod had the copy. You see this reason only in the answer to `ready`. | [Start the pod again](#a-pod-has-a-database-that-is-gone). |
| `Repairing` | The file was damaged. The agent empties it, and reads back the rows that it finds in a copy of the damaged file. | Wait. It takes at most about 10 minutes. A pod that is new on the node waits too. |
| `OutOfMemory` | SQLite needed more memory than one connection can have. The file stays as it is, and the agent opens it again after a pause. | Wait. If it stays, look for a very large value in a row. |
| `TooManyOpenFiles` | The agent or its node has as many open files as the limit allows. The file of the copy stays as it is, and the agent opens it again after a pause. This is no damage, and no error of the disk. | Raise the limit of open files for containers in the container runtime, or find what uses them. An open copy needs up to 9 files, and one more for each program that is connected to `notify.sock`. |
| `NotOpen` | The agent cannot open the file. The message has the error. The disk may be unable to read a part of the file. The agent then does not empty the copy, and tries again after at most 30 seconds. | When the condition `Damaged` is `True`, see [The condition `Damaged`](https://liken.sh/sqlite/docs/guides/damaged-copy/#the-condition-damaged). Otherwise check the disk of the node, and the agent's log. For an error of the disk, see [The condition `DiskFailed`](https://liken.sh/sqlite/docs/guides/damaged-copy/#the-condition-diskfailed). |

A pod can read and write a copy that is not ready. It can miss rows of
other nodes.

## The nodes do not reach each other

Signs of this are a growing `Unsent` and `Oldest`, the alerts
`SQLiteEditsNotSent` and `SQLiteNotCompared`, durable answers that do not
come, and the condition `CaughtUp` with the reason
`WaitingForDurableCopies`, whose message names the nodes. The reason
`Comparing` is no such sign: those nodes are connected, and the copy still
reads what it lacks from them. Wait for it. If it stays, read
`status.comparisons` of the `DatabaseCopy`. Where `complete` is false, rows
were left out, and `differingRows` is how many rows differed. The copy is
`Ready` without these rows when two comparisons in a row with a durable copy
left them out.

1. Check that the agent runs on both nodes.
2. Look at the link of each agent to the other ones: `sqlite_peer_link_up`
   in the [metrics](https://liken.sh/sqlite/docs/reference/metrics/), or the agent's log.
   Each time that a copy opens, the agent logs how long the start takes, in the
   field `after` of these lines:
   - `Linked the copy to every other node with a copy`. While this line is
     missing, at least one of those nodes is away.
   - `The copy caught up with the durable copies`. Its field `notLinked` names the
     nodes that were still away. Only a durable copy gets this line, and one that
     is new or has lost something.
3. When the link is down, check that the pod network carries port 8443
   between the nodes, and that no `NetworkPolicy` of yours blocks it.
4. Compare the reasons of `sqlite_peer_refused_total` with
   [the table](https://liken.sh/sqlite/docs/reference/metrics/#the-links-between-the-nodes).
   After `LeafExpired`, look at the operator, which signs the
   certificates. `OtherProtocol` means that the two agents have versions
   that cannot talk to each other. Finish the upgrade.

When a machine will not return, follow
[A machine that is gone for good](https://liken.sh/sqlite/docs/guides/place-the-copies/#a-machine-that-is-gone-for-good).
Do not delete the `Node` or the `DatabaseCopy` of a machine that can still
run.

`Unsent` also stays over 0 when the database has a copy on only one
node, because nobody else can confirm the edits.

When `CaughtUp` has the reason `WaitingForSchema`, the nodes do reach each
other. Rows of the nodes in the message need a schema that this copy does
not have yet, so check that the agent reaches the API server.

## No durable answer comes

A [`wait`](https://liken.sh/sqlite/docs/guides/safe-writes/) has no answer until
`spec.durable.copies` durable nodes have the edit.

- When the `Database` shows `Shortage`, too few nodes match. Label more
  nodes, or lower `copies`.
- When the label of a node was removed, that node no longer counts. The
  operator moves its keeper, and answers come when the copy on the new
  node is filled.
- Otherwise a durable node is down, or its copy is not filled yet. Look
  at the `DatabaseCopy` objects. If answers stop at each reboot of a durable
  node, [have one durable node more than `copies`](https://liken.sh/sqlite/docs/guides/place-the-copies/#choose-the-nodes),
  and [wait for `SafeToEvict`](https://liken.sh/sqlite/docs/guides/place-the-copies/#drain-a-node-for-maintenance)
  before the reboot.

A `wait` of a transaction that
[changed nothing](https://liken.sh/sqlite/docs/guides/safe-writes/#when-the-transaction-changed-nothing)
can take longer than the others. So can some others
[during an import](https://liken.sh/sqlite/docs/guides/safe-writes/#a-wait-during-an-import).

## A copy is not safe to remove

The condition `SafeToRemove` is `True` with the reason `HeldElsewhere`, or
with `DeletedBefore` when the copy
[goes by itself](https://liken.sh/sqlite/docs/guides/place-the-copies/#remove-a-copy-from-a-node-that-stays).
Otherwise it is `False` with one of these. Two copies can be `True` because of each other,
so [erase one disk at a time](https://liken.sh/sqlite/docs/guides/place-the-copies/#one-disk-at-a-time).

- **`Mounted`**: a pod on the node mounts the copy, and could write to it.
  This is the reason during normal work, and it says nothing about the
  other nodes. Drain the node. Look for a pod of a `DaemonSet`, which a
  drain leaves alone.

  When the message says that a pod *can* have the copy mounted, the agent cannot
  rule out a pod. It cannot read one of the records that the plugin keeps of its
  mounts, or the plugin holds the copy without a record. A record that cannot be
  read holds back every copy of the node, because nobody knows which copy it is
  about. The agent looks again by itself. If the message stays, look in the
  [agent's log](https://liken.sh/sqlite/docs/guides/troubleshoot/) for the line
  `Could not read the record of a mount`, whose field `file` names the record. Then
  check the disk of the node.
- **`NotHeldElsewhere`**: no pod mounts the copy, and fewer than `copies`
  *other* durable nodes are connected and known to have everything. When exactly
  `copies` nodes have the label and this is one of them, label another
  node. Otherwise wait until the other copies are `Ready` and connected.
  After damage to a row of this copy, it also takes until the others have what
  the agent [made of that row](https://liken.sh/sqlite/docs/guides/damaged-copy/#what-happens-to-a-damaged-row).
- **`WaitingForAnswers`**: somebody deleted this `DatabaseCopy`, and it came back
  with the `Event` `EditsNotHeldElsewhere`. The copy
  [goes by itself](https://liken.sh/sqlite/docs/guides/place-the-copies/#remove-a-copy-from-a-node-that-stays)
  when enough other durable nodes have compared with it since then.

  When the message names nodes, these have not answered, and too few others
  have. Start enough of them, or find out why
  [the nodes do not reach each other](#the-nodes-do-not-reach-each-other). For a
  machine that does not return, see
  [A machine that is gone for good](https://liken.sh/sqlite/docs/guides/place-the-copies/#a-machine-that-is-gone-for-good).
  The number of answers stays the same without it, so when too few durable nodes
  are left, label another one.

  When the message has a time, enough nodes answer now, but too few did at the
  last try. You need to do nothing. The next try is at that time, or earlier when
  a link to a durable node changes. The pause between two tries begins with one
  minute and doubles each time, up to an hour.
- **`Repairing`**: the file is damaged, and the agent repairs it. Wait. When it
  takes longer than about 10 minutes, the condition
  [`Damaged`](https://liken.sh/sqlite/docs/guides/damaged-copy/#the-condition-damaged) says why.
- **`DamagedFileNotKept`**, **`FileDamaged`**, **`DiskFull`**, or
  **`DiskFailed`**: the copy is closed and
  [waits for you](https://liken.sh/sqlite/docs/guides/place-the-copies/#when-a-copy-waits-for-you).
- **`DamagedFileNotRead`**: a damaged file is on the node that can have edits
  that did not come back, or the agent cannot look whether there is one. The
  message says which. See
  [The damaged files that stay](https://liken.sh/sqlite/docs/guides/damaged-copy/#the-damaged-files-that-stay).

`SafeToEvict` is `True` with the reason `HeldElsewhere`, or `False` with
the reason `NotHeldElsewhere`, `Repairing`, or one of those for a copy that waits
for you. They have the same causes. A labeled node counts
only when it has a copy, and it can get its first one
[during the drain](https://liken.sh/sqlite/docs/guides/place-the-copies/#drain-a-node-for-maintenance).
`SafeToEvict` is for a node that keeps its disk.
[Does the disk come back?](https://liken.sh/sqlite/docs/guides/place-the-copies/#does-the-disk-come-back)
compares the two.

## A deleted `DatabaseCopy` comes back

The agent of the node makes the object again when the copy has to stay.
The `Event` on the new object is `NodeIsDurable`, `CopyIsMounted`, or
`EditsNotHeldElsewhere`.
[Remove a copy from a node that stays](https://liken.sh/sqlite/docs/guides/place-the-copies/#remove-a-copy-from-a-node-that-stays)
says what to do for each one.

## An edit is gone

1. Look for it in the lost edit records. The
   [`kubectl` plugin](https://liken.sh/sqlite/docs/guides/install/#the-kubectl-plugin) prints those
   of every copy that has a keeper, with the node that made each edit:

   ```sh
   kubectl liken sqlite lost progress -n example
   ```

   It prints `site` and a number in place of the node when none of the
   copies that it read made the edit. A column `NOTE` is there when the same
   copy wrote a later version of the row itself. That edit is probably not a
   loss, because the later version was built on it. With `-o json`, its record has
   `"probablySuperseded": true`.

   A program can read them with SQL, on any node:

   ```sql
   SELECT datetime(abs(at) / 1000, 'unixepoch') AS time, at < 0 AS damaged,
     reason, key, dead, contents
   FROM liken_lost
   WHERE table_name = 'plays' AND key = json_array('film-1')
   ORDER BY abs(at) DESC;
   ```

   When `damaged` is 1, `time` does not say when somebody made the edit. It is
   normally when the
   [agent found the damage](https://liken.sh/sqlite/docs/guides/damaged-copy/#a-damaged-log). The plugin prints this time under `EDITED`, and
   `CONTENTS` then begins with `damaged,`. With `-o json`, the record has
   `"damaged": true`, and the time is in `found` and not in `edited`.

2. When it is there, another node edited the same row, and its edit was
   later. [Conflicts](https://liken.sh/sqlite/docs/concepts/conflicts/) explains the rule, and
   how to design a table that has fewer of them. To bring the contents
   back, write them as a new edit, column by column:

   ```sql
   UPDATE plays
   SET position = (
     SELECT coalesce(json_extract(contents, '$.position'), 0) FROM liken_lost
     WHERE table_name = 'plays' AND key = json_array('film-1')
     ORDER BY at DESC LIMIT 1)
   WHERE id = 'film-1';
   ```

   A column that is not in `contents` had its default value, so the
   example puts the default, 0, in its place. A blob is
   written as `{"blob": "<hexadecimal>"}`, so read it with
   `unhex(json_extract(contents, '$.picture.blob'))`, which SQLite has
   since version 3.41.

   With the reason `LostDamaged`, the record is not from a conflict. A row was
   damaged, and
   [a whole version replaced it](https://liken.sh/sqlite/docs/guides/damaged-copy/#what-happens-to-a-damaged-row).
   The contents in the record can be wrong, or
   [older than what the row has](https://liken.sh/sqlite/docs/guides/damaged-copy/#a-damaged-log), so
   check them first.

3. The reason `LostUnreadable` stands for a damaged record. It can be about
   the edit that you look for. The plugin prints `unknown` for the time, the
   key, and the node, and `damaged, found on <day>` under `CONTENTS`. With
   `-o json`, such a record has only `table`, `reason`, and `found`, which is
   that day.

   The plugin leaves it out when another copy that it reads has the whole
   record. So when you see one, read the copies of the nodes without a keeper
   too, each with `--node`. In SQL, the key of such a row is `[]`.

4. When it is not there, a program changed the row after it saw the edit,
   the write failed, or the node that had it never sent it. Look at
   `Unsent` of the node where it was written.

## A copy is damaged

The condition `Damaged` or `DiskFailed` of the `DatabaseCopy` is `True`, or an `Event` such as
`CopyDamaged` says that the agent repaired something.
[Look after a damaged copy](https://liken.sh/sqlite/docs/guides/damaged-copy/) explains each reason
and each `Event`.

## The disk is full

The condition `DiskFull` is `True` with one of two reasons.

**`DamagedFilesKept`**: the disk has little room, and damaged files are on it
that the agent does not delete. Programs can still write. The message names the
files. See
[The damaged files that stay](https://liken.sh/sqlite/docs/guides/damaged-copy/#the-damaged-files-that-stay).

**`ReserveReleased`**: the disk is full. The agent keeps a file of 64 MiB in reserve, and gave it up so that it
can still work. The programs on that node get `SQLITE_FULL` or `database
or disk is full` for a write, and the copy does not take the edits of
other nodes. Nothing that was committed is lost.

When the disk has no room even for that, the copy closes, and
[waits for you](https://liken.sh/sqlite/docs/guides/place-the-copies/#when-a-copy-waits-for-you).
It opens by itself within about 10 seconds after there is room again.

Free some space:

- Look at what else is on the disk. The reserve is only for the
  databases.
- Look at `sqlite_log_bytes`. When it is a large part of what is full,
  [find the program that reads](#the-log-of-a-copy-is-large), and
  restart it.
- Look at `kept/` in the
  [directory of the copies](https://liken.sh/sqlite/docs/guides/install/#choose-the-directory-of-the-copies).
  Delete what you do not need of the
  [old files](https://liken.sh/sqlite/docs/guides/back-up-and-restore/#a-database-that-was-deleted),
  but be careful with a directory whose name ends in `.unread` or
  `.incomplete`. It can have edits that no other node has. The message of the
  condition names these too. Keep the ones that the agent has not read to
  their end, unless nobody needs their edits: it needs them to finish a repair. See
  [The damaged files that stay](https://liken.sh/sqlite/docs/guides/damaged-copy/#the-damaged-files-that-stay).

The condition is `False` with the reason `ReserveKept` again when 128 MiB
are free.

## The log of a copy is large

SQLite writes each edit to the write-ahead log, `database.sqlite-wal`,
and the agent moves it from there into the database. It can empty the log
only at a moment when no program needs it, and when the disk has the pages
that it moved. These are the causes of a large log:

- **A read transaction that stays open.** Often it is a query whose result
  the program never read to its end or never closed, or a `BEGIN` without
  its `COMMIT`. A long report or a slow backup does the same until it ends.
- **A large write transaction.** All that it writes goes to the log, and the
  agent cannot empty the log before the transaction ends.
- **Long reads that overlap**, for example from several threads, when the
  next one begins before the last one ends. The log can then grow to some
  hundred MiB, and to more than 1 GiB beside a program that writes very fast,
  until the agent
  [makes the writes wait](#how-long-a-write-waits-while-the-agent-empties-the-log)
  for the reads. It keeps growing when each read takes longer than about 2
  seconds. Reads of a few milliseconds are no problem.
- **Writes that are faster than the disk**, for example a large import without
  a pause.

While one of these lasts and any program writes, `sqlite_log_bytes`
increases. Nothing is lost, but reads get slower, and the log can
[fill the disk](#the-disk-is-full).

Only the programs on the same node matter. List the pods there that have
the `Database`:

```sh
kubectl -n example get pods --field-selector spec.nodeName=node-1 -o json |
  jq -r '.items[]
    | select(any(.spec.volumes[]?; .csi.driver == "sqlite.liken.sh"
        and .csi.volumeAttributes.database == "progress"))
    | .metadata.name'
```

When there are several, this shows which one reads. It starts a
privileged pod on the node, which looks 100 times within a few seconds at
the locks that the programs have on the log:

```sh
uid=$(kubectl -n example get databases.sqlite.liken.sh progress \
  -o jsonpath='{.metadata.uid}')
kubectl debug node/node-1 -it --profile=sysadmin --image=busybox:1.38.0 -- sh -c '
  copy=/host/var/lib/liken/pod-storage/sqlite/copies/$0
  inode=$(stat -c %i $copy/database.sqlite-shm)
  files=$(grep -ls "^ino:.*[^0-9]$inode\$" /proc/[0-9]*/fdinfo/*)
  for n in $(seq 100); do
    grep -ls ":$inode 12[3-7] " $files /dev/null | cut -d/ -f3 | sort -u
    usleep 20000
  done | sort | uniq -c | while read count pid; do
    echo $count $(cat /proc/$pid/root/etc/hostname) $(tr "\0" " " < /proc/$pid/cmdline)
  done' "$uid"
```

When you [chose another directory](https://liken.sh/sqlite/docs/guides/install/#choose-the-directory-of-the-copies)
for the copies, put it in the place of `/var/lib/liken/pod-storage/sqlite`.
Each line has a number, the name of a pod, and its command:

    100 report-7d9c5b6f4-x2x8p python /app/report.py
    2 web-5c9f7d8b6d-k4kqz /web

The number says how often the program had a transaction open when the script
looked. A program with 100 or nearly 100 is the one to look at, unless it
does many short reads. A program with a low number is no problem, and the
agent's own pod can be one of these.

The script sees only the connections that were open when it started. No line
means that none of them had a transaction open. Run it again while the log
grows, and several times for a program that opens a connection for each
query. `kubectl debug` leaves its pod behind, so delete the pod afterwards.

To end it now, delete the pod of the program. The agent then empties the
log by itself, after its next work on the copy or within about a minute.
It does so only for a log of more than 64 MiB. A smaller one keeps its size,
which is normal.

To keep it from coming back, change the program:

- Close each result, also after an error, and end each transaction.
- Divide a large write into transactions of a few thousand rows, and in a
  large import, leave a pause after each one.
- Read a large table in parts, for example 1,000 rows after the last key,
  and with a new query for each part.
- Leave a pause between long reads that repeat, or wait for a
  [change](https://liken.sh/sqlite/docs/guides/follow-changes/) and do not ask again and again.
- For a long report, make a copy with
  [`VACUUM INTO`](https://liken.sh/sqlite/docs/guides/back-up-and-restore/), and read that.

### How long a write waits while the agent empties the log

The agent empties a log of more than 64 MiB while it holds the write lock,
so a program that writes waits:

| Size of the log | How long one commit waits at most, about |
|---|---|
| up to 256 MiB | 200 ms for the programs that read, and usually as long again for the disk. When a sync of the disk suddenly takes much longer, up to 4 s. |
| over 256 MiB | 4 s |

Up to 256 MiB, a disk that is always slow makes no program wait. The agent
syncs while the programs go on, and tries again.

Over 256 MiB, the programs write faster than the disk, or a program that
reads does not let go of the log:

- **When the disk is the cause**, one wait can be too short to empty the log.
  The programs then have a short turn, less than half a second, and wait
  again. This goes on until the disk has caught up and the log is empty. On
  a very slow disk, that can last as long as the programs write without a
  pause, and the log grows only by what they write in their turns.
- **When a program that reads is the cause**, the programs that write wait
  until its read ends. The agent gives a read more time when the log is
  larger, up to about 2 seconds from 512 MiB on. A read that begins during the
  wait can get as much time again, so a write can wait for up to about 4
  seconds. When a read takes longer, the next wait comes at the earliest
  after ten times as long as the last one took. For one read
  that stays, such as a long report, the programs wait only once, and the
  agent empties the log after the read ends.

A [busy timeout](https://liken.sh/sqlite/docs/guides/add-a-database/#open-the-file) of 10 seconds is
enough for one such wait, and for a second one when the program misses its
turn. A program that writes beside many others can miss more turns, and wait
longer. [`sqlite_merge_lock_seconds`](https://liken.sh/sqlite/docs/reference/metrics/#the-copies)
shows how long the agent held the lock.

The [log of the agent](#troubleshoot) can have three warnings about this:

| Message | Meaning | What to do |
|---|---|---|
| `The log got too large beside programs that read without a pause or write faster than the disk, so the programs had to wait longer while the agent emptied it` | The log had more than 256 MiB. `bytes` is the largest size that the agent saw, `waited` is the longest single wait, and `emptied` says whether the log is empty now. | During a large import, give the import pauses, or use a faster disk. When the message stops after the import, there is nothing else to do. Without an import, find the program that reads, as above. |
| `The disk is slower than the programs that write, so they have to wait again and again while the agent empties the log` | One wait was too short to empty the log. `bytes` is the largest size of the log that the agent saw so far. The message comes once in each try. | Give the import pauses, or use a faster disk. |
| `The agent could not empty the log, and tries again` | An error stopped this try. The copy goes on, and `error` has the reason, for example that no file descriptor was free. | Nothing, when it is rare. When it comes back, remove the cause that `error` names. |

The first message comes only when the agent took the lock, and at the end of
its try. When the log keeps growing without this message, a program probably
keeps a transaction open. The disk can also be so slow that the agent has not
finished a try yet.

## A program gets an error from SQLite

| Error | Cause | What to do |
|---|---|---|
| `database is locked`, `SQLITE_BUSY` | Another writer has the file, or a transaction started with a read. | [Set a busy timeout and use `BEGIN IMMEDIATE`](https://liken.sh/sqlite/docs/guides/add-a-database/#open-the-file). |
| `disk I/O error` with the number 6410, `SQLITE_IOERR_GETTEMPPATH` | SQLite finds no directory for a temporary file, because the root file system of the container is read-only. The disk is not at fault, and no committed edit is lost. | Mount an `emptyDir` at `/tmp`, or run `PRAGMA temp_store = MEMORY` on each connection of the program. Then do the transaction again. See [Temporary files](https://liken.sh/sqlite/docs/reference/volume/#temporary-files). |
| `disk I/O error` with another number | Usually, the disk or its file system failed. | See [The condition `DiskFailed`](https://liken.sh/sqlite/docs/guides/damaged-copy/#the-condition-diskfailed). |
| `malformed database schema` | The library has a SQLite before 3.24. | Update the library. |
| `attempt to write a readonly database` | The volume is read-only. | Remove `readOnly`, or do not write. |
| `unable to open database file` with a read-only volume | The library cannot open a WAL database that it cannot write. | Use another library, or mount the volume writable. |
| `the row of liken_state is missing, so this write has no version` | A program deleted that row, or the disk damaged it. A write would never reach the other nodes, so SQLite refuses it with `SQLITE_CONSTRAINT`. Nothing of the statement is written. | Roll the transaction back, and try it again after a few seconds. The agent repairs the copy, which then has a new [`site`](https://liken.sh/sqlite/docs/guides/safe-writes/#when-the-site-changed). When the error stays, look at the [agent's log](https://liken.sh/sqlite/docs/guides/troubleshoot/). Find the program that writes to a `liken_` table, or check the disk. |
| A message about the size of the row | The row has more than 1 MiB. | Keep large values outside the database. |
| `no such column`, `no such table` | The program is newer than the schema on this node. | [Roll out the schema first](https://liken.sh/sqlite/docs/guides/change-the-schema/#roll-out-the-schema-first-then-the-program). |

## The CA was compromised

A person who has the CA's key can make a certificate that every agent
accepts. When you think that somebody read the `Secret`
`sqlite-peer-ca`, replace the CA:

1. Tell the operator:

       kubectl -n liken-system annotate secret sqlite-peer-ca sqlite.liken.sh/compromised=true

   It makes a new CA at once, and takes the old one out of the trust
   bundle.
2. Wait for the Warning `CACompromiseRestartPods` on the `Secret`:

       kubectl -n liken-system get events --field-selector involvedObject.name=sqlite-peer-ca

   `kubectl describe` shows no `Event`s for a `Secret`.

3. Restart the pods that got their certificate before the time in that
   message, which are the agents:

       kubectl -n liken-system rollout restart daemonset/sqlite-operator-node

The agents cannot reach each other until both sides have a new
certificate. The programs keep working, and the edits travel afterwards.

The other `Event`s on the `Secret` report the life of the CA, and need
nothing from you: `CAMinted`, `CARotationStarted`, `CAIssuingFromNew`,
`CARetired`, and `CACompromiseHandled`.
