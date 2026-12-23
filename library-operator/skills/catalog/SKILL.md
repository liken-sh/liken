---
name: catalog
description: "The Catalog resource: the SQLite database Corrosion replicates, one cluster per namespace, and how pods, Jobs, and screens read and write it. Use when declaring a Catalog, when rows do not land, when a copy is not caught up or a Library's Jobs wait with CatalogCopiesBehind, when a drain waits on a catalog PodDisruptionBudget, when GossipSecured is False or the GOSSIP column shows anything other than MutualTLS, when upgrading from an operator without mutual TLS, or when reading the catalog by hand."
---

This skill is the guide at https://liken.sh/library/docs/guides/catalog/, emitted for agents. Before the first command that reaches a cluster, run `kubectl config current-context` and confirm that it names the cluster the person means. A `liken` command that takes a deployment directory reaches that directory's cluster, whatever the context is.

# The catalog

Scanners write to the catalog, and every screen reads from it. The
catalog is a SQLite database that [Corrosion](https://github.com/superfly/corrosion)
replicates. Each namespace has one catalog cluster. Its catalog pods
are the long-running members, and every pod that reads or writes the catalog
runs another member. This guide describes the `Catalog` resource that
creates the cluster, how a screen gets its copy, and how the counts
reach a `Library`'s status.

## The Catalog resource

One `Catalog` per namespace creates the catalog pods. It sizes every
catalog claim in the namespace and owns the `Service` that the
cluster's members use to find one another:

    apiVersion: library.liken.sh/v1alpha1
    kind: Catalog
    metadata:
      name: media
      namespace: media
    spec:
      storage:
        size: 4Gi
        storageClassName: local-path
      screens:
        storageClassName: local-path
        artCache:
          size: 2Gi

Every member holds the whole namespace's catalog, because the cluster
gossips every row to every peer. A write reaches the members by
broadcast as it happens. A durable replica or a `Job`'s agent applies
a small write within a tenth of a second after it arrives, and a
screen's agent about a second after. A member that missed the
broadcast receives the write at its next sync with its peers: within
15 seconds on a durable replica or a `Job`, and within a minute on a
screen. `spec.storage.size` sets the size of
new catalog claims for the durable replicas, each `Library`'s `Jobs`,
and screens. `spec.storage.claimName` names an existing claim for the
durable replicas in place of the one the operator provisions.
[Catalog](https://liken.sh/library/docs/reference/catalogs/) describes every field.

Size the claim for about three times the catalog's size at rest. A
catalog of 1,600 films, 200 series, and 8,000 episodes, with their files,
streams, and people, is about 1.1 GiB, and most of that is the clock
rows Corrosion's cr-sqlite layer keeps for each column of each row. A
copy that syncs onto an empty claim receives the whole catalog, holds
each large change in a buffer table until every part of it has
arrived, and then applies it. The pages the buffer used stay in the
file until Corrosion's incremental vacuum returns them, a few minutes
later, so the file reaches about one and a half times its size at rest.
A screen also keeps the index of its dialogue search on this claim. The
catalog holds only the path of each video's text, so the index is about
170 MiB for the English dialogue of 5,500 videos, and twice that for the
minutes when a screen builds a new one beside the old one. The default of
`4Gi` holds the first sync, the index, and a library that grows.
`corro_db_size` on each agent's metrics port reports the file's size.

The default reaches only a `Catalog` created with it. The API server
wrote an earlier default, `1Gi` and then `2Gi`, into every `Catalog` that
named no size, so an existing `Catalog` keeps that size until you set it:

    spec:
      storage:
        size: 4Gi

The operator never changes a claim that exists, so the new size reaches
new claims only. What a catalog that outgrew its claim does depends on the
class:

- On the `per-node` and `local-path` classes the size is a hint and not a
  limit. The copy grows past it until the node's disk is full, and the
  per-node driver reports the sum of the copy's files as its use. A
  database that is larger than its `1Gi` claim keeps working there, and
  you need to do nothing.
- On a class that enforces the size, a full volume stops the agent. Set
  `spec.storage.size` before the file reaches the claim's size. Then raise
  `spec.resources.requests.storage` of each bound claim if the class
  allows expansion, or delete the claim and its pod, one at a time. The
  next pass creates the claim at the new size, and the new copy syncs from
  its peers. Keep one durable replica running through that, because the
  catalog of a namespace with no copy left is built again by a walk of
  each `Library`.

The listing shows the storage size, requested replica count, and
readiness:

    $ kubectl -n media get catalogs
    NAME    SIZE   COPIES   READY   GOSSIP      AGE
    media   4Gi    1        True    MutualTLS   3d

`Ready` follows the catalog replica pods and the storage configuration.
A replica that cannot run keeps the catalog from becoming ready;
a screen that is down does not. `status.replicas.catalog` and
`status.replicas.progress` report the ready and requested counts for
each store. `GOSSIP` shows the reason of the condition
`GossipSecured`, which is `MutualTLS` when every member of both stores
has its certificate
([how gossip is secured](#how-gossip-is-secured)). `status.members` lists the catalog cluster's member pods,
and `status.screens` lists each screen with its claims, node, and phase.

## Seasons

`spec.seasons` names the themes of the calendar that the namespace's
screens can offer, each with the first and the last day of its window.
A `Catalog` that names none gets these four:

    spec:
      seasons:
        - theme: christmas
          from: "12-01"
          to: "12-26"
        - theme: valentine
          from: "02-07"
          to: "02-14"
        - theme: summer
          from: "06-15"
          to: "08-31"
        - theme: halloween
          from: "10-01"
          to: "10-31"

The list you write replaces the default, so repeat the seasons you want
to keep. The themes are `christmas`, `halloween`, `thanksgiving`,
`newyear`, `valentine`, `easter`, and `summer`, and each one appears at
most once. Both days are in the window. A `from` later than its `to`
crosses the new year, and the quotes keep YAML from reading a date as
anything but text:

    - theme: newyear
      from: "12-27"
      to: "01-06"

Thanksgiving and Easter move from year to year, so a day can also count
from one of them:

    - theme: thanksgiving
      from: thanksgiving-7
      to: thanksgiving
    - theme: christmas
      from: thanksgiving+1
      to: "12-26"

| Day | Meaning |
|---|---|
| `"12-26"` | December 26 of every year |
| `thanksgiving` | the fourth Thursday of November, as in the United States |
| `easter` | Easter Sunday of the Western churches |
| `thanksgiving+1`, `easter-46` | that many days after the holiday, or before it: up to 30 for `thanksgiving` and up to 60 for `easter` |

A household that keeps another date for either holiday, such as Canada's
Thanksgiving in October, writes a window of dates that is wide enough for
every year. In a year when a holiday puts the last day of a season before
its first, the season has no days.

`seasons: []` turns the seasons off.

The operator passes the list to each screen's pod in the variable
`LIBRARY_SEASONS`, so a change of the list replaces the pods of the
screens. [Themes](https://liken.sh/library/docs/guides/enrichment/#themes) describes which
titles belong to each theme.

## The catalog pod

`spec.storage.replicas` sets the number of durable catalog replicas
and defaults to one. Their pods are named `<catalog>-catalog-0`,
`<catalog>-catalog-1`, and so on, where `<catalog>` is the resource's
name. Even a single replica has the `-0` suffix.

Every replica runs a `catalog` container with the Corrosion agent and
a `confirmer` container. The agent is a native sidecar in
`spec.initContainers`. The confirmer checks that worker writes reached
this replica, as described below. Replica zero also runs a `reporter`
container. When the store has two or more replicas, every replica also
runs a `catchup` container, which says whether the replica has caught
up with its peers ([when a copy has caught up](#when-a-copy-has-caught-up)).

The reporter reads its local agent and publishes one retained report
per `Library` on the bus. It rebuilds the report whenever the catalog
changes, at most once a second. These reports supply a `Library`'s
counts, gaps, and runs. The reporter counts each gap with the
`Library`'s `spec.refresh` and `spec.retry` times, which the operator
publishes on the bus, so an edit of either field changes the gaps with no
restart of the catalog pod. The reporter has no Kubernetes credential.
The operator alone writes status.

A catalog pod that starts on another node than before reads that
node's older copy of the catalog until it has synced with the other
replicas. So a reporter that starts publishes a `Library`'s first
report only when its copy holds the newest confirmed run that the
report on the bus names, and the earlier report stands until then. It
waits at most ten minutes, and then reports what its copy holds, which
is how a catalog that was built again reports. A `Library` with no
report on the bus is reported at once.

All durable replicas mount the same claim, named `<catalog>-catalog`
unless `spec.storage.claimName` names an existing one. With a per-node
storage class, each node has a separate directory for that claim.
The operator provisions its claims as `ReadWriteMany` on that class
and places replicas on different nodes. It provisions `ReadWriteOnce`
claims on other classes. If more than one replica is requested on a class
whose provisioner is not `per-node.liken.sh`, the operator runs one
replica and reports `Ready: False` with reason `ClassNotPerNode`.

A durable replica on a node that has not been `Ready` for more than ten
minutes cannot move, because its claim is bound to that node. The
operator deletes the pod, and its claim on a class that binds a claim
to a node, so the next pass creates the replica on another node. It
posts a `StoreCopyHealed` `Warning` `Event` on the `Catalog` that names
the replica and the node.

The kubelet can end a pod for a cause outside its containers: an
eviction for pressure on its node, a rejection at admission, or a
node shutdown. The pod then stays `Failed` or `Succeeded`, and its
`restartPolicy` does not start it again. The operator deletes such a
replica of either store, or the Jellyfin pod, and creates it again in
the same pass, where the scheduler places it. A pod that ended young
waits first, because the kubelet can reject the new pod on the same
node at once: 10 seconds after its creation for the first try,
doubling with each try, to a limit of 5 minutes. The pod's annotation
`library.liken.sh/tries` counts the tries. When you edit the `Catalog`
so that the pod changes, an ended pod is replaced at once, and the new
pod has no count. The operator posts a `PodRecreated` `Warning`
`Event` on the `Catalog`, with the pod's name and the kubelet's reason
and message, for the first try. It posts no further `Event` until a
pod ran for longer than 5 minutes before the kubelet ended it.

A replica on a node that is not `Ready` stays where it is, because a
node-local class keeps its data on that node. The node can come back
from a reboot, and after ten minutes the heal above takes the replica.
When the node's `Ready` condition has no `lastTransitionTime`, the heal
cannot measure the ten minutes, so the operator measures them from the
end of the replica and then replaces it.

While a replica of the catalog that the kubelet ended waits, `Ready` is
`False` with the reason `PodFailed` and the kubelet's words. A replica
that a finalizer keeps after the delete, and a replica on a node that
is not `Ready`, report the same. The reason stays `PodFailed` while
each replacement is `Pending`, and the ordinary reasons apply once a
replacement runs, so a node that rejects each new pod posts one
`Event` for the condition and not one for each try.

The operator also replaces a replica itself when the pod that it
builds changes, for example after an upgrade of the operator. A
replica that stops after a delete, from the operator, a person, or a
drain, is `PodPending` and not `PodFailed`, because the kubelet did
not end it. From the delete until the API server removes the old pod,
the message is "the operator is replacing the catalog pod, and the new
pod starts after the old one stops".

Each change of the `Ready` condition posts an
`Event` too, with the condition's reason and message. `ManyCatalogs`,
`ClassNotPerNode`, and `PodFailed` are `Warning`s.

The `Catalog` also creates a separate Corrosion cluster for playback
progress. `spec.progress.replicas` controls its replica count. Progress
has separate storage because a catalog rescan cannot recover it.

The agent's API binds to loopback, so nothing on the pod network can
reach it. The pod's probes run `SELECT 1` through the agent's own
binary inside the container. The startup probe allows ninety seconds
for the agent to open its database.

## When a copy has caught up

Each durable copy keeps its database on a `per-node` claim, so a copy
that starts on another node, or on a node that was reinstalled, starts
empty and fills from its peers by sync. That takes minutes for a large
catalog. While it lasts, the copy holds part of the catalog, and a
`Job` that syncs from it can read a library with fewer titles than it
has.

So when a store has two or more copies, each copy runs a `catchup`
container beside its agent. It reads its agent every 5 seconds and
serves a verdict on `GET /ready`, port 8790, which is the container's
`readinessProbe`. A copy is caught up the first time it has completed
a handshake with a peer, it received fewer than 100 changes by sync in
the last full minute, it lacks at most 5 versions, its apply queue
holds at most 100 changesets, and it has applied every version it
received in full. An agent can receive a large version minutes before
it applies it, and the version's rows are not in the copy until then.
The missing versions are counted for the
writers that are `Alive` members of the cluster. A writer that left,
such as the agent of a `Job` that ended, took its unsent versions with
it, and those never arrive. The states:

| State | Ready | Meaning |
|---|---|---|
| `NoHandshake` | no | The agent has not completed a sync with a peer yet. |
| `NoMembers` | no | The agent's members table has no `Alive` row yet. The agent starts with an empty table and writes it about once a minute, and until then its count of missing versions reads no writer. |
| `Receiving` | no | The agent receives changes from its peers faster than a steady copy does. |
| `Behind` | no | The agent is quiet and lacks more than 5 versions, its apply queue is long, or it has received versions that it has not applied. |
| `CaughtUp` | yes | The copy has caught up. |
| `GapsNoPeerHolds` | yes | The copy has been quiet for 10 minutes and still lacks more than 5 versions, so no peer holds them. |
| `NotQuiet` | yes | The copy has been not ready for 45 minutes, so the verdict stops holding it. |
| `AgentUnreachable` | no | The agent's API or metrics port does not answer. The agent's liveness probe restarts it. |

The 45 minutes count from the start of each spell of not-ready
readings, or from the first handshake in the agent's first spell. So a
copy that has run for hours still turns not ready when it falls
behind, and no copy, an unreachable one included, holds its pod
unhealthy, and so a drain, for longer than 45 minutes.

An agent can fail to apply a version, for example when a slow disk
takes the write past its time limit. It tries again after 5 minutes, and
each wait after that is twice as long, for about 21 hours. It also tries
again when it restarts. So after you fix the cause, delete the pod if
you don't want to wait.

A copy that has been ready once stays ready while a walk writes, and
turns not ready only when it lacks more than 5 versions on 3 readings
in a row. A copy that is not ready shows in the kubelet's `Unhealthy`
`Event` on the pod, whose message names the state, the count of
missing versions, and the count of versions received and not applied. The `catchup` container also logs each change of
state, and exports the state as a metric
([metrics](https://liken.sh/library/docs/reference/metrics/)), so you can find a copy in
`GapsNoPeerHolds` or `NotQuiet`, which read ready and post no `Event`.

The catch-up verdict does not change the agent's own readiness. A copy
that is behind stays a ready peer in the gossip `EndpointSlice`, counts
in `status.replicas`, and keeps the `Catalog`'s `Ready` condition. The
`Catalog`'s `CopiesCaughtUp` condition is `False` while any copy's
`catchup` container is not ready, and names those copies, with the
reason `CatalogCopiesBehind` or `ProgressCopiesBehind`. A copy that has
not started counts as behind, because it starts empty, and a copy that
the scheduler has refused for 5 minutes does not.

### Jobs wait while a catalog copy is behind

A `Job`'s own agent syncs from the durable copies, so the operator
creates no `Job` of a `Library` that reads the catalog while
`CopiesCaughtUp` is `False` with `CatalogCopiesBehind`. The walk, the
phases, and the placing of the end titles wait. The worker `Job`s read
no catalog, and the cleanup `Job`'s deletes reach a copy that is behind
as it fills, so they do not wait. A `Job` that already runs is not
stopped. While a `Job` waits, the `Library`'s `Ready` condition is
`False` with the reason `CatalogCopiesBehind` and the time the `Job`
starts anyway: 60 minutes after `status.catalogBehind.since` on the
`Catalog`, the time a catalog copy fell behind. A copy that catches up
and falls behind again within 10 minutes keeps that time, so a copy that
flaps does not restart the hold. A `Job` created at that time posts a
`StartedBehindCopies` `Warning` `Event` on the `Library`.

Each `Job` that reads the catalog also checks its own agent before it
reads or writes a title. The scan, every phase, and the `close`
container each make this check, for a walk of the whole library and for
the folders of a webhook. So a `Job` that lands on a node it has not run
on, where its copy starts empty, does no work until the copy has filled.
When the copy does not catch up within `SYNC_TIMEOUT`, 30 minutes, the
pod fails and the `Job` retries.

A `Job` created while `CopiesCaughtUp` was `True` carries
`LIBRARY_COPIES_CAUGHT_UP=true`. It waits only until its agent has an
`Alive` member, lacks at most 5 versions, has applied every version it
received in full, and has completed two handshakes after its first with
fewer than 100 changes by sync between them. Any other `Job` runs the
whole verdict, with the wait for gaps no peer holds cut to half the time
left. Neither wait passes a copy that is still receiving from its peers:
the `Job` fails at the timeout instead, and so does a `Job` whose agent
does not answer. The reporter on copy 0 waits for its own pod's verdict
before its first report of each `Library`.

### The disruption budgets

For each store of two or more copies on a per-node class, the operator
stands a `PodDisruptionBudget` named after the store, such as
`media-catalog`, owned by the `Catalog`. Its `minAvailable` is one less
than the copies the scheduler can place, counting a copy that a scale
down has not taken away yet, with
`unhealthyPodEvictionPolicy: IfHealthyBudget`. So a `kubectl drain`
that would take a copy while another copy is behind waits, and a drain
can always take the copy that is behind. A copy that the scheduler has
refused as `Unschedulable` for 5 minutes is left out of the minimum,
and the message of `CopiesCaughtUp` names it. With fewer than two copies
that it can place, the operator stands no budget.

To let a drain take copies that are behind, set the annotation
`library.liken.sh/suspend-disruption-budgets` on the `Catalog`, with
the reason as its value. The operator deletes both budgets and writes
neither back, and `CopiesCaughtUp` says so. Remove the annotation to
stand them again. Deleting a budget by hand does not work, because the
next pass writes it again:

    kubectl annotate catalog media library.liken.sh/suspend-disruption-budgets="replacing a node"

`liken`'s own drain evicts through the same API. It stops waiting
for the budgets 5 minutes after the drain starts. The reboot can
still [wait for the operator to read the `Node`](https://liken.sh/docs/guides/troubleshoot/#a-reboot-waits-for-the-node).

### Rolling back to an older operator

An operator release from before this one does not know the budgets. It
neither updates them as copies move nor deletes them, so they can hold a
drain on copies that no longer match. After a rollback, delete them in
each namespace that holds a `Catalog`:

    kubectl delete poddisruptionbudgets --all-namespaces -l app.kubernetes.io/name=library-budget

### The cost of a release

The operator replaces a stale copy of a store of two or more copies
through the Eviction API, one copy at a time: the highest number first
and copy 0 last, and only while every other copy of the store is
ready. A stale copy that is itself the only copy not ready is replaced
at once, because the new template can fix it. A copy that the
scheduler has refused for 5 minutes does not hold the replacement.
Under `library.liken.sh/suspend-disruption-budgets` the operator does
not wait for the other copies to catch up, but it still waits for the
copy it replaced last to run again before it replaces the next. The operator's image is
in every copy's pod, so each release of the operator replaces every
copy of both stores. A copy that comes back on its node with its data
is ready in about 2 minutes. A copy that lands on another node refills
for about 30 minutes, and at most 45. So a release takes minutes for
copies that stay on their nodes, and can take up to about 2 hours when
each copy moves. A copy not ready for 15 minutes fires an alert such as
`KubePodNotReady` from `kube-prometheus`, so tune that alert for these
pods on a cluster that runs it.

### Upgrading playback progress

The recorder on copy 0 writes the position and its version together.
When introducing position versions, let the other copies upgrade first.
The usual replacement order does this when the copies are healthy.
An older Corrosion agent can reject changes that name new columns.
After it restarts with the new schema it can fetch those changes from
its peers. Check that all copies have caught up before retiring a peer.

Let active sessions finish before upgrading the players and browsers.
Older sessions only have the order in which their reports arrived.
Keep the added columns on rollback. An older recorder can change the
position while leaving its previous version in place, so use a recorder
that writes both fields together.

### A copy in `GapsNoPeerHolds`

A copy in `GapsNoPeerHolds` lacks versions that no peer holds, such as
the versions of an agent that ended before it sent them. Those versions
never arrive. The copy reads ready, and its state stays while its count
of missing versions does not rise. Compare its row counts with a peer's,
as [reading the catalog by hand](#reading-the-catalog-by-hand) shows.
When they match, the copy holds the catalog and you need to do nothing.
When they do not, a walk of each `Library` writes its rows again.

## How the members find each other

The operator writes a headless `Service` named `catalog` in the
namespace, on UDP port 8787, and writes its `EndpointSlice` itself.
The slice holds every pod in the namespace that has the member
label: the catalog replica pods, the running `Job` of each `Library`,
a running cleanup `Job`, and every screen. A starting agent is published before it is ready,
because it is a gossip peer as soon as it starts. Every agent
bootstraps to `catalog:8787` and keeps re-resolving it for as long as
it runs.

## How gossip is secured

By default, the agents gossip over mutual TLS. Each agent encrypts
what it sends, proves its identity to each peer with a certificate,
and accepts a peer only with the identity of its own store in its own
namespace. So a pod in another namespace, or an agent of the other
store, cannot read the store's rows, write rows, or join the store's
membership. An agent of a store still accepts every other agent of the
same store, so a member can write any row of its store.

Kubernetes issues the certificates. The kubelet makes a key for each
pod with an agent and sends a `PodCertificateRequest` for the signer
name `library.liken.sh/gossip`. `library-operator` signs the request
when the pod is a member of the store that the request names, and the
kubelet writes the key and the certificate into the pod's
`gossip-certificate-catalog` or `gossip-certificate-progress` volume.
Each pod reads the CA from its `gossip-trust` volume, which the kubelet
fills from the `ClusterTrustBundle`s that the operator publishes. The
key never leaves the node. Each certificate is valid for 7 days by
default, and the kubelet asks for a new one after two thirds of that
time. The certificate's identity is a URI, such as
`spiffe://library.liken.sh/ns/media/store/catalog` for the catalog of
the namespace `media`.

The agents use a post-quantum key exchange, `X25519MLKEM768` by
default, so traffic recorded now stays secret from a quantum computer
later. The CA signs with ML-DSA-87. [Install the
operator](https://liken.sh/library/docs/guides/install/#gossip-settings) lists the settings,
and [Rotate the gossip CA](https://liken.sh/library/docs/guides/gossip-ca/) explains the CA.

Every member gossips over mutual TLS, and no setting turns it off. A
member without a certificate does not gossip, so on a cluster that does
not serve `podcertificaterequests`, such as a cluster on a Kubernetes
release older than 1.37, each new member waits in `ContainerCreating`.

The condition `GossipSecured` is `True` with the reason `MutualTLS`
when every running member of both stores has its certificate. While it
is `False`, its reason says why: `CertificatesUnavailable`,
`CertificateDenied`, `CertificatePending`, or `PlaintextMember`. The
[troubleshooting guide](https://liken.sh/library/docs/guides/troubleshoot/) explains each one.
`GossipSecured` covers the gossip between the agents only. The
progress store also takes writes from the MQTT broker, which the
condition does not cover. When the `Broker` that `LIBRARY_BROKER` names
has an `mqtts://` address, the broker's TLS and the certificate of each
client protect those writes.

### Upgrading from an operator without mutual TLS

An agent with a certificate refuses an agent that gossips in
plaintext. The releases before `2026.12.03-001` run every agent in
plaintext, and the `2026.12.03` releases can run a namespace in
plaintext when its `Catalog` sets `spec.gossip.mode` to `Plaintext`.
A later release replaces each copy one at a time. The new copy cannot
gossip with the plaintext copies, so it does not catch up, and the
release waits on it and replaces no other copy.

So upgrade in two steps. First upgrade to `2026.12.03-002`. If a
`Catalog` sets `spec.gossip`, remove the field, and wait until each
`Catalog` shows `MutualTLS` in `GOSSIP`:

    kubectl -n media patch catalog media --type json -p '[{"op":"remove","path":"/spec/gossip"}]'
    kubectl -n media wait catalog media --for=jsonpath='{.status.gossip.mode}'=MutualTLS --timeout=3h

Then upgrade to the release you want. To roll back to a release before
`2026.12.03-001`, roll back to `2026.12.03-002` first and follow its
guide to choose `Plaintext`.

The releases after `2026.12.04-002` do not support a rollback to a
`2026.12.03` release. The `2026.12.03` operators read the label
`library.liken.sh/gossip-mode` on each pod, and the later releases do
not write it. So after such a rollback, that operator counts each copy
as plaintext and starts its switch, which replaces each copy twice and
each screen once.

## A Library's claim

Each `Library` has one catalog claim, `<library>-catalog`, and every
`Job` of the `Library` runs its agent on it: the walks, the `Jobs` that
fill gaps, and the cleanup of a deleted `Library`. The claim keeps the
agent's actor id and its rows between runs, so each `Job` syncs only
what changed since the last one.

Two agents must never open one database. `ReadWriteOnce` limits a
volume to one node, and every pod on that node can still mount it, so
the operator starts a `Job` of a `Library` only when no other `Job` of
that `Library` is unfinished. On a per-node class the claim is also
`ReadWriteOncePod`, which limits it to one pod in the whole cluster.
The next `Job` can run on another node and use that node's copy. On
every other class the operator writes `ReadWriteOnce`, and its rule of
one `Job` at a time is the only guard.

A `Job` whose pod cannot start holds that rule for the `Library` until
the `Job`'s deadline of two hours. The `Library`'s phase is `Blocked`
while it waits, and [A Job that does not start or that
fails](https://liken.sh/library/docs/guides/scanning/#a-job-that-does-not-start-or-that-fails)
says what to do.

A claim's access mode cannot change after it is created, and the
operator creates each claim once. So a `<library>-catalog` claim made
by an earlier release keeps its mode. To move it to `ReadWriteOncePod`
on a per-node class, delete the claim after the `Library`'s last `Job`
completed and while no other `Job` of it runs. The next pass creates
the claim again, and the next `Job` syncs the catalog onto it. A `Job`
that completed has handed its rows to a catalog pod, so no row is
lost.

Earlier releases gave each `Library` three more claims:
`<library>-enrich-catalog`, `<library>-trickplay-catalog`, and
`<library>-trailers-catalog`. The operator deletes them, and the
`CronJob` named `<library>-scan`, the first time it reconciles the
`Library`.

## How a `Job` confirms its rows landed

Every worker `Job` writes a `runs` row when it starts. It updates that
row when it finishes. The finished write returns the writing agent's id
and the database version of that write. The `Job` then records that
agent id and database version in the row, and waits for confirmation.
In a `Library`'s `Job`, the `close` container makes this write after
every phase has ended, so it covers every row the walk and the phases
wrote through the one agent.

Every catalog pod runs a `confirmer` beside its agent. The `confirmer`
follows each finished run. It reads `crsql_db_versions`,
`__corro_bookkeeping_gaps`, and `__corro_seq_bookkeeping` from its own
copy. Those tables show whether the copy has received and applied every
version from that agent through the version named by the run. Once it
does, the `confirmer` writes a row to `confirmations` under its own pod
name. The `Job` exits on the first confirmation for its run and version.
The confirmation means that this catalog copy received every version
from that agent through the version recorded by the `Job`.

A receiving agent can apply versions out of order. It records missing
earlier versions as gaps, so the newest version does not prove that
earlier versions arrived. While it waits, the `Job` rewrites its
`runs` row every ten seconds with a later finish time. Each rewrite is a
new broadcast to current peers. A `Job` that waits more than two minutes
fails, and Kubernetes retries it. `HANDOFF_TIMEOUT` sets that limit. The
rows remain safe on the `Library`'s claim.

A confirmation stays only as long as the run it answers. When a `runs`
row is deleted, or a later `Job` of the same worker replaces it, the
`confirmer` deletes every confirmation whose run is gone, whichever pod
wrote it. It does the same each time its run stream opens, so a delete
made while the `confirmer` was down is answered when it starts. The
cleanup `Job` of a deleted `Library` relies on this. It deletes its own
`runs` row after the confirmation, and exits only when that
confirmation leaves its copy, because a catalog pod deletes it only
after that pod holds the delete. The same `HANDOFF_TIMEOUT` bounds this
wait.

Before a phase reads its first gap, it waits until the local copy holds
the newest run a catalog pod confirmed for the `Library`, the one the
reporter last published. A gap read against a copy that has not synced
would miss titles, or ask a provider again about a title whose attempt
has not arrived. `SYNC_TIMEOUT` bounds the wait at 30 minutes.

## How a screen syncs

A screen pod runs the same agent as a native sidecar, and the browser
starts only after the agent's startup probe passes. The agent's claim
is named `<screen-pod>-catalog`, sized from the `Catalog`, and classed
by `spec.screens.storageClassName`. A screen pod is pinned to the
machine that holds its display, so a node-local class fits.

A screen holds a second claim beside it, `<screen-pod>-art`, where
the browser keeps every piece of art it scaled: posters, backdrops,
episode stills, logos, and headshots. `spec.screens.artCache.size`
sizes it, 2Gi by default, and it takes the same class. The browser
keeps its cache 128 MiB under that size, which is the room an atomic
write needs. Both claims are created once and never updated, so a
size change reaches new screens and not existing ones. To resize an
existing screen, delete its claim, and the next pass creates it at
the new size.

The catalog claim preserves the screen's database across restarts.
With an `emptyDir`, a replacement pod must sync the whole catalog.
With a claim, it reuses the database and receives any missing updates.
The following recorded comparison measured restart time and memory
use. These measurements are not performance guarantees:

| Screen restart | On an `emptyDir` | On a claim |
|---|---|---|
| Time to the full catalog | 157 s | 0 to 1 s |
| Agent memory after | 211 MiB | 11 MiB |
| First start on a fresh claim | every start | once, 152 s |

A screen in a namespace with no `Catalog` runs on an `emptyDir` and
syncs the whole catalog whenever its pod is replaced.

A screen's agent syncs less often than a durable replica's, because
the screen only reads. Its first syncs come one, two, and four seconds
after it starts, and the wait doubles to at most a minute. An agent
that finds no peer in its first syncs, such as a screen that restarts
before the catalog pods answer, waits up to that minute again, so it
can take about two minutes to catch up on a change it missed.

A node-local class binds the claim to the node the pod first landed
on. If the display moves to another machine, the pod cannot schedule
there. After more than five minutes unschedulable, the operator checks
for a bound catalog claim owned by that `Player`. If it finds one on
a class other than per-node, it deletes the pod and catalog claim,
and removes the art claim if that claim is also bound and owned by
the `Player`. The next pass recreates them for the new node. This
recovery does not delete claims on a per-node class, since those
claims do not pin the pod to one node.

## Reading the catalog by hand

The catalog pod's images have no shell. The agent's own binary answers
queries and lists the cluster's members. For a `Catalog` named
`media`, query replica zero:

    kubectl -n media exec media-catalog-0 -c catalog -- /corrosion query "SELECT COUNT(*) FROM movies"
    kubectl -n media exec media-catalog-0 -c catalog -- /corrosion cluster members

The tables are in the repository at
`library-operator/corrosion/schema/catalog.sql`, with a comment on
each. Every table is keyed by its library first, so
two libraries in one namespace never share a row.
