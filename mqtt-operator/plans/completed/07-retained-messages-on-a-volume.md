# 07, Retained messages on a volume

Proposed and built on 2026-12-05. The liken-1 drill is in the next paragraph. The
Docker drills below ran on a workstation with
`eclipse-mosquitto:2.1.4-alpine`.

A drill on liken-1 on 2026-12-05 ran this design on two `Broker`s.
Adding `storage` to a running broker stopped it for about 5 seconds.
Retained messages survived a pod delete, a SIGTERM, and the reloader's
restart, and a SIGKILL lost only the messages published after the last
autosave. One statement below was wrong: a renamed bridge does not
leave a session, because the operator keeps a Bridge's
`local_clientid` across renames (`localClientID` in `bridges.go`), so
the session continues under the new connection name. A session stays
only when a deleted Bridge leaves the file across a restart. In the
drill, deleting two Bridges in one change restored 10 queued messages
on each of two later restarts. `persistent_client_expiration` is for
that case.

A managed `Broker` keeps its retained messages in memory only, because
its `mosquitto.conf` says `persistence false`. Each time the broker's
pod stops, its clients lose every retained message: when the operator
replaces the pod for a new setting or a new CA, when the reloader of
plan 04 restarts Mosquitto, and when the node restarts. A client that
publishes its state with the retain flag publishes it again only when
it reconnects or when the state changes, so until then a new
subscriber reads nothing. A person who wants the retained messages to
survive a restart has no way to ask for it.

The broker runs as a `Deployment` with one replica and the `Recreate`
strategy. A `Deployment` cannot give its pod a volume of its own that
Kubernetes keeps across a replacement, except through a claim that a
person makes beside it.

## The design

### `spec.storage`

A managed `Broker` gets an optional field `spec.storage`, with
`size`, a Kubernetes quantity such as `1Gi`, and an optional
`storageClassName`. `size` is required inside `storage`. When
`storageClassName` is not set, the claim uses the cluster's default
`StorageClass`. The CRD refuses an empty `storageClassName`, because
an empty class in a `PersistentVolumeClaim` means "no class" to
Kubernetes, and that is not what a person who leaves it empty
expects. This is `Redis.spec.storage` of `redis-operator`, without
its `whenScaled`, because a broker has one replica.

When `storage` is not set, the broker keeps its retained messages in
memory, as before, and its `mosquitto.conf` is the same as before.
An external `Broker` has no pod, so the CRD refuses `storage` together
with `external`, in the rule that already refuses `port`,
`plaintextPort`, `tls`, `resources`, and `image`.

With `storage`, the configuration says:

```
persistence true
persistence_location /mosquitto/data/
autosave_interval 60
persistent_client_expiration 7d
```

Mosquitto writes its whole database to `mosquitto.db` at each
autosave and when it stops on SIGTERM. Every stop that Kubernetes or
the reloader causes is a SIGTERM: the kubelet's stop of the container,
and the reloader's restart of plan 04, which sends SIGTERM to the
mosquitto process. So the interval limits what is lost only when
Mosquitto ends without its SIGTERM handler: an OOM kill, the loss of
the node, or a SIGKILL after the grace period. 60 seconds limits that
loss to the last minute of changes. Mosquitto's default of 1800
seconds would lose up to half an hour. Mosquitto writes the file
whether or not anything changed, so the cost is one write of the
database each minute. A broker of a home cluster retains a few
hundred small messages, and the drill below wrote 229 bytes for one
retained message and one bridge session.

`persistent_client_expiration` is for the sessions of removed
bridges, and the drills below explain it.

### A `StatefulSet` for every managed broker

Every managed `Broker` runs as a `StatefulSet` named after the
`Broker`, with one replica, in place of the `Deployment`. A `Broker`
with `storage` gets one `volumeClaimTemplates` entry named `data`,
with `ReadWriteOnce`, the size, and the class, and Mosquitto's
container mounts it at `/mosquitto/data`. The `StatefulSet`
controller creates the claim `data-<broker>-0` and binds it to the
pod `<broker>-0`, and a later pod of the same `StatefulSet` mounts
the same claim. A `Broker` with no `storage` gets a `StatefulSet` with
no claim templates. So one kind of workload runs every managed
broker, and adding storage changes only the claim templates.

`persistentVolumeClaimRetentionPolicy` is `whenDeleted: Retain` and
`whenScaled: Retain`. So a deleted `Broker` leaves its claim, as a
deleted `Redis` does, and a person who deletes a `Broker` by mistake
can create it again on the same messages. A person deletes the claim
to delete the messages.

A `StatefulSet` never runs two pods with the same ordinal. With one
replica, a change to the template deletes the pod and creates the
next one after the old one is gone, as `Recreate` did. It also does
not create a replacement for a pod on a node that stopped answering
until the pod is gone from the API server. A `Deployment` creates the
replacement when the node controller marks the old pod for deletion,
and two brokers then serve one `Service` if the old node is only cut
off from the network. Two brokers with the same bridges take over
each other's bridge sessions on the remote end, because each bridge
connects with the same client ID, and the clients split between the
two brokers. The cost is that a broker whose node is lost stays down
until the node comes back, or until a person deletes the pod with
`--force` or taints the node `node.kubernetes.io/out-of-service`. The
troubleshoot guide says so.

`podManagementPolicy` is `Parallel`. With the default `OrderedReady`,
the `StatefulSet` controller waits for a pod that is not ready before
it replaces that pod, so a template that never becomes ready, such as
a `spec.image` with no BusyBox (plan 06), blocks the template that
fixes it. With `Parallel`, the controller replaces the pod. With one
replica, `Parallel` changes nothing else.

The pod's `fsGroup` is 1883, the mosquitto user's group, so the
kubelet gives the volume's root that group and makes it writable by
the group. Mosquitto runs as uid and gid 1883, and writes
`mosquitto.db` there. The pod's name is now `<broker>-0`. The signer
gives a broker's pod the DNS names of its `Service` from the pod's
`ServiceAccount` and its label `mqtt.liken.sh/broker`, and never from
the pod's name, so the names in the certificate do not change.

### The move from the `Deployment`

The release that builds this plan finds a `Deployment` of each
managed `Broker`, which an earlier release created. Two brokers must
not serve at once, for the reason above. So the operator deletes the
`Deployment` first, with the propagation policy `Foreground`, and
creates the `StatefulSet` only after the `Deployment` is gone.

With `Foreground`, the API server keeps the `Deployment`, with a
`deletionTimestamp` and the finalizer `foregroundDeletion`, until the
garbage collector has deleted its `ReplicaSet`, and the `ReplicaSet`
waits in the same way for its pod. Each owner reference has
`blockOwnerDeletion`, so the garbage collector deletes the dependents
in the foreground too. A pod is gone from the API server only after
the kubelet has stopped its containers. So when the operator's watch
reports the `Deployment` deleted, the old Mosquitto has stopped. The
`Deployment` controller and the `ReplicaSet` controller do not create
a pod for an object that is being deleted.

While the `Deployment` exists, the operator writes every other object
of the `Broker` and does not write the `StatefulSet`. `Available` is
`False` with the reason `PreviousPodStopping`. The broker is down from
the stop of the old pod until the new pod is ready, which is one
outage of the length of a pod replacement. That replacement happens
once for each `Broker`, and it would happen anyway, because a change
of the workload changes the pod. The operator keeps its watch of the
`Deployment`s and its RBAC to read and delete them, so that a cluster
that skips this release still moves. It no longer creates or patches
a `Deployment`.

The operator never writes a `Deployment` again, so the digest in
`mqtt.liken.sh/applied` works on the `StatefulSet` as it did on the
`Deployment`.

### A change to `storage`

`volumeClaimTemplates` is immutable in a `StatefulSet`, and the
`StatefulSet` controller never changes a claim that it created. So the
CRD refuses a change of `size` or of `storageClassName` while
`storage` is set, with transition rules (`self == oldSelf`), as
`redis-operator`'s CRD does. To grow the volume, a person expands the
claim `data-<broker>-0` with `kubectl`, when its class allows
expansion. The claim keeps its new size, and `spec.storage.size`
records the size of the first claim.

The CRD allows a person to add or remove `storage`, which
`redis-operator` refuses. Each `Broker` that exists today has no
`storage`, and a person who wants persistence for it should not have
to delete the `Broker`. Deleting the `Broker` deletes its `Service`
and its `status.address`, which its clients and its `Bridge`s read.
The operator already needs the stop-before-start of the move above,
so it uses that for a change of the claim templates. When the
`StatefulSet`'s claim templates differ from the ones that the
`Broker` asks for, the operator deletes the `StatefulSet` with
`Foreground`. The garbage collector deletes its pod and keeps its
claim, because a claim with `whenDeleted: Retain` has no owner
reference. The operator then creates the `StatefulSet` again.
`Available` is `False` with the reason `PreviousPodStopping` until
the new pod is ready.

When `storage` is removed, the claim stays. When `storage` is added
again, the `StatefulSet` controller finds the claim `data-<broker>-0`
and mounts it, with its retained messages and its size, whatever
`size` says. To start with an empty volume, a person deletes the
claim first. The guide says so.

### The `Available` condition

`Available` now follows the `StatefulSet`'s `status.availableReplicas`,
as it followed the `Deployment`'s. The reasons `DeploymentAvailable`
and `DeploymentUnavailable` become `StatefulSetAvailable` and
`StatefulSetUnavailable`, and the reason `PreviousPodStopping` is new.
A reason is part of the API, but nothing in the repository reads
these reasons, `kubectl wait --for=condition=Available` reads the
status and not the reason, and the API is `v1alpha1`. A reason that
says `Deployment` would send a person who runs `kubectl describe` to
an object that no longer exists. The manual's troubleshoot guide
lists the new reasons.

The pass wakes the connection to a local `Broker` of a `Bridge` when
the `StatefulSet` gets an available pod, as plan 05 does for the
`Deployment`.

## What the drills showed

Each drill ran Mosquitto 2.1.4 as uid 1883 with a read-only root
filesystem, no capabilities, and a data volume whose root was owned by
root, group 1883, mode 2775, which is what `fsGroup` gives. A second
container held the process namespace, as the pod's pause container
does, and the drill sent SIGTERM from it to the mosquitto process, as
the reloader does.

**Retained messages survive the reloader's restart.** Mosquitto
logged `Saving in-memory database to /mosquitto/data//mosquitto.db`
on SIGTERM, then `Restored 1 retained messages` at its next start, and
a new subscriber read the retained message. The mosquitto user wrote
`mosquitto.db` with mode 0600 into the volume.

**`$SYS` is not saved.** The database contained the retained message
and the bridge's session, and no `$SYS` topic. A bridge whose remote
end refused after the restart had the retained state `0`, which the
bridge published when its first attempt started, and never a `1` from
before the restart. A connection that left the file before the
restart had no retained state at all. So a retained `1` after a
restart always comes from the running bridge, and the `Connected`
condition of plan 05 needs no change.

**A removed bridge's session is saved and restored.** Each bridge has
a local session named `local.<connection>`, with the subscriptions of
its topics, and Mosquitto never expires a bridge's session. When a
SIGHUP removes a connection, Mosquitto deletes its session, and the
next save does not contain it. When the connection leaves the file
across a restart, which is the reloader's path when a change ends two
or more bridges, Mosquitto restores the old session from the file.
The old session queued each QoS 1 message on its topics, and saved
them again at each stop: after five QoS 1 publishes, two restarts
each logged `Restored 2 clients` and `Restored 10 client messages`.
Each such change of a `Bridge` would add one session that queues up to
`max_queued_messages`, 1000 by default, for as long as the volume
exists. With `persistent_client_expiration`, Mosquitto expires a
restored session that is not a bridge in the file
(`session_expiry__add_from_persistence` and `bridge__new` in
Mosquitto's `src/`). Under a clock that ran 3600 times as fast,
Mosquitto logged `Expiring client local.c1 due to timeout` one hour
after the start with `persistent_client_expiration 1h`, and the next
start restored only the current bridge's session. Without the
setting, the old session was still restored.

`persistent_client_expiration` also expires the session of any client
that connected with a persistent session and stayed away longer than
the period. 7 days keeps the session of a device that is off for a
long weekend, and limits a removed bridge's queue to a week. A
`Broker` without `storage` loses every session at each restart, so a
week is longer than any session lasts today.

## Alternatives set aside

- **A `Deployment` with a claim that the operator creates.** The
  operator would create and own a `PersistentVolumeClaim` beside the
  `Deployment`, and decide what to do with it when the `Broker` is
  deleted. A `Deployment` can create a replacement pod before the old
  one is gone, so a volume that a node can attach once would hold the
  new pod in `ContainerCreating`, and a volume that two nodes can
  attach would let two brokers write one file. The `StatefulSet`
  controller already owns the claim, its retention, and the pod's
  identity.
- **A `StatefulSet` only for a `Broker` with `storage`.** Every
  `Broker` that adds or removes `storage` would then move between two
  kinds, and the operator and the manual would describe both. The
  stop-before-start guarantee is worth having without storage too.
- **Refuse adding and removing `storage`, as `redis-operator` does.**
  This is simpler, and each `Broker` that exists today would need to be
  deleted to get storage, with its `Service` and its address.
- **Grow the claim when `size` grows.** The operator would patch the
  claim, which needs RBAC on every claim in the cluster, and the
  result depends on the class. A person who can expand a claim can run
  one `kubectl patch`.
- **Keep the reasons `DeploymentAvailable` and
  `DeploymentUnavailable`.** No reader of the reasons would break, and
  every reader would be told about an object that does not exist.
- **Clear a bridge's retained state at start.** Mosquitto does not save
  `$SYS`, so there is nothing to clear.
- **`local_cleansession true` on each bridge.** A bridge's local
  session would then not be saved, but each message on the bridge's
  topics that arrives while the remote end is down would be lost. That
  changes what a `Bridge` does with or without storage.

## Proof

Tests against the fake API server show that a `Broker` without
`storage` gets a `StatefulSet` with no claim templates and
`persistence false`, and that a `Broker` with `storage` gets a claim
template with the size and the class, the retention policy `Retain`,
the mount, and `persistence true`. They show that the operator
deletes a `Broker`'s `Deployment` with `Foreground`, writes no
`StatefulSet` while the `Deployment` exists, and creates it when the
`Deployment` is gone. They show the same order when `storage` is
added to a `Broker`, and that `Available` follows the `StatefulSet`.
Tests of the CRD's schema show that it refuses `storage` on an
external `Broker`, a `storage` with no `size`, a `size` that is not a
quantity, an empty `storageClassName`, and a change of `size` or
`storageClassName`, and that it accepts adding and removing `storage`.
The drills above ran in Docker. A drill on a cluster will move a
`Broker` from its `Deployment` to its `StatefulSet` and restart its
pod with `storage`.
