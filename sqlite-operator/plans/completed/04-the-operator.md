# 04, The operator

Proposed and built on 2026-12-24. No drill of the lab has run with it.

## The problem

[The agents](05-the-node-agent.md) replicate a `Database` between the
nodes that have a copy. Four things need a view of the whole cluster.
Somebody has to decide whether a schema is valid, once and for every
node. Copies have to exist on the durable nodes when no program runs
there. The agents need certificates that they accept from each other.
And when a node leaves, nobody on that node can say so.

The process `operator` does these four things. It is one unprivileged
`Deployment`, and it is not in the path of any row. While it is down,
the agents replicate, programs read and write, and pods mount the
copies that their nodes have.

## The contracts

**With a person.** `spec.schema` and `spec.durable` of a `Database` are
the input. The operator writes the whole status: `schema`,
`observedGeneration`, `readyKeepers`, and four conditions.

| Condition | What it answers |
|---|---|
| `SchemaAccepted` | Is `spec.schema` in force? |
| `InsufficientNodes` | Can keepers run on fewer nodes than `copies`? |
| `Ready` | Are all the keepers ready? |
| `EvictionSafe` | After one eviction, is there another ready keeper, or every edit on another node that is up? |

`readyKeepers` counts the nodes that match the selector and have a ready
keeper. A schema has at most 128 KiB. The CRD and the store have the
same number, and a test compares them.

**With the agents.** An agent applies `status.schema` and never
`spec.schema`. So a refused schema changes nothing on a node. The
operator never creates or writes a `DatabaseCopy`. The agent of the node
does, because the object says that this node can have confirmed a row.
The operator deletes the object of a node whose `Node` is gone.

**With Kubernetes.** For each `Database` with an accepted schema, the
operator owns these objects in its namespace:

- `Deployment` `sqlite-keeper-<placement>`. The placement is the first
  24 hexadecimal digits of the SHA-256 of the UID and the selector. The
  number of replicas is the smaller one of `copies` and the number of
  nodes that match and take a keeper.
- `PodDisruptionBudget` `sqlite-keeper-<UID>`, which covers the keepers
  of every placement.

A keeper is a pod that mounts the volume and does nothing else. Required
anti-affinity gives each one of a placement its own node. It is ready
when the agent answers `{"ready": {}}` with `true` on `notify.sock`. The
keeper asks for it when the kubelet probes `/ready` on its port 8080. It
runs the image of the operator's own pod, which the operator reads from
the API server, so one entry in a kustomization pins everything.

**With the agents, as their signer.** The operator signs for
`sqlite.liken.sh/peer`, with the package `podcertificates` that the other
operators use. Only a pod of the `DaemonSet` `sqlite-operator-node` gets a
certificate, with the DNS name `<node>.sqlite-peer`. The reasons of the
`Event`s on a pod are `SQLiteCertificateDenied` and
`SQLiteCertificateFailed`.

**With Prometheus.** The operator serves `/metrics` on port 9200 over plain
HTTP (`SQLITE_METRICS_ADDRESS`): the time of its passes, those that failed, and the watches that
opened again.

## The schema check

The operator runs the schema in an SQLite database in memory and reads
back what SQLite made of it, with the code of the store that the agents
use. Then it compares the result with the accepted schema. The two
cannot disagree about a text, because it is the same code at the same
release.

`status.schema` changes only when the check passed. The write of the
status names the UID, the generation, and the previous accepted schema
that the decision was based on, and gives up when one of them is
different by then. The keepers come after that write. Otherwise a
decision about an old text could apply to a new one.

## Decisions

**Nothing happens before every watch is complete.** A partial list of
nodes looks like a cluster with fewer nodes, and would scale the keepers
down. When a watch fails, the operator waits until it is back.

**A pass covers all databases, and events start it.** A change of a
`Database`, of the labels or taints of a node, of a pod that mounts a
`Database`, or of a keeper `Deployment` starts a pass. A new status does
not, because the operator writes it itself, and the agents write theirs
often. A pass that failed runs again after 10 seconds, because a refused
write leaves no event.

**A cordoned node still counts.** Otherwise a drain would lower the
number of replicas, and the keeper would be deleted and not moved.

**The budget is `maxUnavailable: 1`, and not `minAvailable: 1`.** With
`minAvailable`, a cluster with one durable node could never drain it.
With `maxUnavailable`, that drain succeeds and leaves no running durable
copy, which `EvictionSafe` says before. With two or more keepers, one
stays.

**A copy that waits for a person does not hold up the other nodes.** An
agent that cannot keep a damaged file waits until a person acts. The keeper
of that copy is not ready for as long, and would use up the one disruption
of the budget. Then one full disk would stop the drain of every other
node. So another node gets a keeper in its place, when there is one, and
`maxUnavailable` counts the keeper that waits in addition. It is always
smaller than the number of keepers, so one ready keeper stays, whatever
happens while the operator is down. As soon as the agent can keep the file, the
operator goes back to the usual numbers, before that copy is whole and its
keeper ready. When the operator is down at that moment, two keepers at the same
time can go until it is back, instead of one. `EvictionSafe` names the nodes
that wait, and is false with the reason `CopyClosed` when at most one
keeper is ready.

A healthy copy waits in the same way while its disk is full, read-only, or
broken. The reasons on the `DatabaseCopy` are then `DiskFull` and `DiskFailed`.

The additional keeper is on a node that `durable.nodeSelector` matches, and
makes a durable copy there if the node had none. That copy stays, because the
labels alone say which nodes have one. The `Event` `SpareKeeperAdded` says so.
When the copy that waited is well, the number of keepers is as before, and the
`ReplicaSet` chooses which one goes.

**A keeper is ready only when its copy has caught up.** The budget counts a
ready keeper as a place that has everything, and one comparison with one node
does not show that. "Caught up" is the meaning of the condition `CaughtUp`, once
since the copy opened, was filled again, or lost something. A node that is away
for a while changes nothing for the keepers that were ready. With two durable
nodes, a node that starts while the other one is off has a keeper that is not
ready, because an edit can be only over there. `CaughtUp` names that node, and
`EvictionSafe` quotes it. The copies of a new `Database` are all empty, and
become whole by comparing with each other, so none waits in a circle.

**The operator uses the numbers that it wrote last, when they are smaller.** Its
watch can be behind its own writes. The budget goes down before the number of
keepers does, and up only after the watch shows the additional keeper.

**A new selector gets a new `Deployment`.** A rollout with no surge
stops an old pod before it starts a new one. For a new image that is
right, because the copy is on the disk of the same nodes. For new nodes
it would take away a full copy before the new one is filled. So the
operator leaves the old `Deployment`, waits until every keeper of the
new one is ready, and then deletes the old one. It does not do that
while an agent is down, or while the `DaemonSet` is rolled out, because
a deletion does not ask the budget.

The keepers of the two placements can share a node, because the
anti-affinity covers only one placement. They share its copy too. With
fewer nodes than `copies`, the old `Deployment` goes when each node of an
old keeper has a ready new one.

**A keeper on a node that lost its label is evicted.** The scheduler looks
at the labels only when it places a pod, and the agents no longer count
that copy as durable. The eviction goes through the budget, and the
`Deployment` makes a new pod. The number of replicas goes down only
afterwards, because the `Deployment` could delete the keeper that is in
its right place.

**A taint counts only when it keeps a new keeper away.** A node with a
taint that `durable.tolerations` does not cover has no place for a
keeper, unless one runs there already. The taints with the prefix
`node.kubernetes.io/` do not count, because Kubernetes sets them on a node
that is cordoned or away for a while. The agents decide by the labels
alone, so a copy on a tainted node that matches is still durable.

**A `Database` has a finalizer.** It is there before the operator accepts
a schema, and no agent mounts a `Database` before that. A deleted
`Database` stays until no scheduled pod mounts it. `Ready` then has the
reason `DeletionWaitsForPods` and names them. The agents refuse every new
mount of a deleted `Database`, so no pod comes after the list. The keepers do not count,
because garbage collection removes them only after the `Database`. Before
the operator removes the finalizer, it lists the pods from the API
server, because its watch can be behind. The operator watches every pod of
the cluster for this, since no selector finds the ones with a volume of the
driver, and keeps only the metadata of the others.

**`EvictionSafe` with one keeper reads the `DatabaseCopy`.** It is true
when the condition `SafeToEvict` of that copy is true. `SafeToRemove`
answers another question: it is about the disk, so it is false while a pod
mounts the copy, and a keeper always does. While the agent of any copy of
the `Database` repairs a damaged file, `EvictionSafe` is false with the
reason `CopyRepairing`, however many keepers are ready, because that copy
needs the rows of the others. Other `Database`s are not affected. A copy
that waits for a person is not under repair, and has its own reasons, as described at the budget.

**A new `Database` is `Starting` for up to 5 minutes.** Its keepers need
some seconds, and nobody has to act on that, so the `Event` is a normal one.
After that time, or when the condition had another reason before, the
reasons name what is missing, and the `Event` is a Warning.

**A new image of the keepers waits for the agents.** A rollout of the
`Deployment` does not ask the budget either. While the `DaemonSet` is
rolled out, the operator repairs a keeper `Deployment` with the pod
template that it has.

**Keepers tolerate a lost node for 30 minutes.** The default of
Kubernetes is 5 minutes. The code does not record why it is 30. A keeper
that moves makes a new full copy on another node, which stays there.

**Owned objects are repaired, and foreign ones are never touched.** The
operator writes its spec back when somebody changed or deleted a
keeper `Deployment` or a budget, and keeps the labels, annotations, and
finalizers of others. When an object with the name exists and has
another owner, the operator reports an error and leaves it.

**Garbage collection removes the children.** They have an owner
reference with the UID, and no `blockOwnerDeletion`, which would need
the permission to delete `Database` objects. The deletion waits for pods
and never for a node or an agent. The agents keep the files for 30 days.

**A node that is gone is a deleted `Node`, and not a silent one.** The
operator cannot tell a dead machine from one that is away, and a wrong
guess would drop a node that has confirmed edits. A person decides, and
deletes the `Node`. When the last report of a copy had unsent edits, the
operator posts `NodeLeftWithUnsentEdits` on the `Database`. Before the deletion, it asks
the API server for the `Node`. The watch of the nodes can be behind the one of the copies,
and without its report, a new node would not count for a copy that catches up then.

**A certificate is valid for 90 days, and the CA for 270.** The kubelet
renews at two thirds, so the agents work through an outage of the
operator of 30 days. A node that is off for weeks returns with a valid
certificate. Both are settings, so that a drill can use short ones.

**The operator gives up the `Lease` last.** It first waits, for at most
2 minutes, until the signer and the watches have ended and the `Event`s
are posted, so that nothing of the old leader still writes when the next
one starts. If they do not end, the `Lease` expires by itself.

## The tests

They run the operator against `kubernetes/apiservertest`, with the fake
clock.

- The schema: `TestSchemaRefusalKeepsTheAcceptedSchema`,
  `TestNoKeeperBeforeFirstAcceptance`, `TestCheckSchema`.
- The keepers: `TestOwnedKeepers`, `TestKeeperDrain`,
  `TestBrokenSelectorReportsTheCauseAndPreservesKeepers`,
  `TestSelectorChangeWaitsForNewKeepersAndAgentRollout`,
  `TestShortPlacementDoesNotRetireTheOldKeepers`,
  `TestTheNewKeepersCanUseTheNodesOfTheOldOnes`,
  `TestAKeeperLeavesANodeThatLostItsLabel`,
  `TestAMisplacedKeeperGoesBeforeTheScaleDown`,
  `TestTaintsAndTolerations`, `TestATaintForARepairLeavesTheKeeper`,
  `TestOneCopyIsSafeToEvictWhenItIsHeldElsewhere`,
  `TestAgentRestartDelaysKeeperRolloutDuringDrain`.
- Repair and deletion: `TestDamagedAndDeletedChildrenAreRepaired`,
  `TestRepairPreservesFinalizers`,
  `TestDatabaseDeletionCannotRecreateCollectedChildren`,
  `TestADeletedDatabaseWaitsForItsPods`, `TestTheFinalizersOfOthersStay`,
  `TestTheReportOfANodeGoesWithTheNode`.
- The signer: `TestSignerDenials`, `TestTheCertificateOfAnAgent`,
  `TestReplacedDaemonSetCannotGetAPeerCertificate`,
  `TestLifetimesComeFromTheEnvironment`.

The fake API server has no scheduler, no garbage collector, and no
disruption controller. So the drills of the lab have to show that a
drain keeps one keeper ready, that a new selector moves the keepers, and
that a certificate is renewed.

## What is left

- A person who removes the operator has to delete the `Database` objects
  first, or remove the finalizer by hand.
