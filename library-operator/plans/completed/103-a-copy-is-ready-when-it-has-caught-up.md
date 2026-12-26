# 103, A copy is ready when it has caught up

Proposed on 2026-11-28. Built on 2026-11-28, with the quiet threshold
at 100 sync changes a minute in place of 20, from the measurement in
"The verdict". Two reviews of the build changed the design, and the
sections below describe what is built. The drill under "How the work is
proved" has not run.

A durable copy of the catalog or the progress store reports `Ready`
only once its peers have nearly stopped sending it changes and it lacks
at most a few versions. Each `Job` that reads the catalog runs the same
check against its own agent before it reads. The operator holds a
`Library`'s `Job`s while a catalog copy is behind, for up to an hour. A
`PodDisruptionBudget` over each store's copies makes a drain wait while
a copy is behind, and the operator replaces the copies of a new
template through the Eviction API, one at a time and copy 0 last.

## The problem

Each copy of a store keeps its database on a `per-node` claim, so a
copy that starts on another node, or on a node that was reinstalled,
starts empty and fills from its peers by sync. On 2026-11-28, several
machines of one cluster were replaced minutes apart, and the copies
needed about 30 minutes to agree. For part of that time every catalog
copy held part of the catalog. A walk `Job` that ran then synced its own
agent from those copies. Its scan read the videos before the walk from a
partial copy, so most videos looked added, and the close container was
killed for memory while it built the webhook body.

Nothing paced the replacements. No catalog or progress pod ever reports
not ready, because neither agent has a readiness probe (`catalogSidecar`
in `pod.go:317`, `progressSidecar` in `progresspod.go:132`), and no
`PodDisruptionBudget` covers the copies. The `per-node` guide for a
replicated store puts the catch-up check in the store's readiness probe
(`per-node-csi-driver/skills/replicated-store/SKILL.md`).

A `Job`'s scan reads its own agent, on the `Library`'s own claim
(`catalogclaim.go:14`), and `awaitCatalogSync` checks only that the copy
holds the versions of one writer, the agent of the `Library`'s last
confirmed run (`enrichsync.go:99`). A copy can hold that writer's
versions and lack everything every other writer made.

The copies are bare pods that the operator creates and replaces in
`standPod` (`reconcile.go:270`), not a `StatefulSet`. A template change
today deletes every stale copy of a store in the same pass
(`reconcile.go:321`).

## What a copy can read about itself

From the source of `liken-sh/corrosion`, the fork the agent image is
built from, with paths under its `crates/`:

- **Gaps.** An agent applies a writer's versions out of order and
  records the versions below the newest it holds as rows of
  `__corro_bookkeeping_gaps` (`corro-types/src/agent.rs:490`). A writer
  of which the copy holds no version has no rows, so a copy that lacks
  whole writers can read 0 gaps.
- **The order of a refill.** A client computes its needs from a peer's
  state as a `HashMap` keyed by writer (`compute_available_needs`,
  `corro-types/src/sync.rs:222`) and requests them in that map's order
  (`pop_back`, `corro-agent/src/api/peer/mod.rs:1237`). So within one
  writer the newest versions go first, and across writers the order is
  the hash order.
- **What a peer offers.** A client asks only for versions the peer
  holds (`sync.rs:239` to `sync.rs:271`). A gap that no peer holds is
  never requested and never fills. A gap row goes only when its
  versions arrive (`corro-types/src/bookie.rs:820`) or when a person
  clears one writer's gaps with the admin command
  (`corro-admin/src/lib.rs:859`).
- **Counters.** `corro_sync_client_member` rises on each completed
  handshake (`peer/mod.rs:1111`), including one with a peer that has
  nothing to offer. `corro_sync_changes_recv`, labelled
  `traffic="sync"`, counts the changes received by sync
  (`peer/mod.rs:1367`), not broadcasts. A counter that never rose has
  no series. A steady copy receives about 8 changes an hour by sync; a
  refill receives thousands.
- **The apply queue.** `corro_agent_changesets_in_queue` is the number
  of changesets waiting to be applied
  (`corro-agent/src/agent/handlers.rs:1054`).
- **The sync loop.** Syncs run on a backoff from 1 to 15 seconds
  (`sync_loop`, `corro-agent/src/agent/util.rs:450`;
  `config.toml`, `[perf]`), so once the backoff reaches its cap a copy
  syncs at least every 15 seconds. Each sync stops after 300 seconds
  (`util.rs:471`), and the next one continues from the copy's state.
- **The gauges.** `corro_sync_client_needed_v2` counts missing ranges,
  not versions (`needed.len()`, `handlers.rs:1216`), and is set only at
  the start of a sync. `corro_db_gaps_sum` counts versions and is set
  every 60 seconds (`corro-agent/src/agent/metrics.rs:12`).

## The verdict

One Go type computes the verdict from a series of readings of one
agent. Each reading has the handshake counter, the sync changes
counter, the apply queue, the gap count, and the count of `Alive`
members, both read through the agent's `/v1/queries`. The gap count
sums `"end" - start + 1` over the rows of `__corro_bookkeeping_gaps`
whose writer is an `Alive` row of `__corro_members`, the join that
Corrosion's own `corro_db_gaps_sum` makes
(`corro-agent/src/agent/metrics.rs`). A writer with no member row, such
as the agent of a `Job` that ended, or a member that is `Down`, took its
unsent versions with it, and those gaps never fill: on the copies of a
home cluster, `corro_db_gaps_sum` peaked over 3 days at 314,546 to
469,842 versions labelled orphan per copy, 7,782 to 10,663 labelled
`Down`, and 17,499 to 22,546 labelled `Alive`. The members table is
empty at each start, because `restore_members` is false in
`corrosion/config.toml`, until the agent writes it about once a minute,
so a gap count is trusted only beside an `Alive` member. A missing
counter series reads as 0. The `catchup` container and the `Job` wait
both use this type.

A copy is caught up the first time all of these hold:

1. it has completed at least one handshake since the agent started,
   and its members table holds an `Alive` row;
2. it received fewer than 100 changes by sync in the last full minute;
3. it lacks at most 5 versions, and its apply queue holds at most 100
   changesets.

Condition 2 closes the hole of the gap count. A copy that lacks a whole
writer receives that writer's versions from any peer that holds them,
so it is not quiet while that lasts. The threshold comes from a
measurement of `corro_sync_changes_recv{traffic="sync"}` on a steady
copy over 3 days: its rate was 5 changes a minute at the 99th
percentile, and 88 a minute at most, during walks. A refill receives
tens of thousands a minute. So 100 a minute is above every minute the
steady copy measured, and far under a refill's.

The states, and the one each leads to:

- `NoHandshake`, `NoMembers`, `Receiving`, `Behind`: not ready.
  `NoMembers` is a copy with a handshake and no `Alive` member.
- `CaughtUp`: ready.
- `GapsNoPeerHolds`: ready. The copy is quiet with more than 5 gaps
  for 10 minutes, so no peer holds those versions. It stays in this
  state while its gap count stays at or under the count it entered
  with, and leaves it when the count rises.
- `NotQuiet`: ready. Any not-ready state ends 45 minutes after its
  spell of not-ready readings began, so no copy can stay not ready for
  ever on a misjudged reading, and a copy that has run for hours still
  turns not ready when it falls behind. In the agent's first spell, a
  state with a handshake counts from the first handshake.
- `AgentUnreachable`: not ready, under the same ceiling. The agent's
  API or metrics port does not answer, and the agent's own liveness
  probe restarts it. The ceiling bounds how long such a copy holds its
  pod unhealthy, and so how long its budget holds a drain.

A copy that has been ready once in its agent's life returns to ready
when it lacks 5 versions or fewer, with no quiet needed, because a walk
sends changes by sync for as long as it writes, and a copy that turned
not ready during each walk would hold the next `Job` for nothing. It
turns not ready when it lacks more than 5 versions on 3 readings in a
row. A handshake counter or a sync counter that falls is a restarted
agent, and the verdict starts again.

The thresholds are constants of the operator: 5 versions, 100
changesets, 100 changes a minute, 10 minutes, and 45 minutes. The
operator writes them into the container's arguments, so a change to
one is a change of template.

## The `catchup` container

The agent image is distroless and holds the `corrosion` binary only, and
the verdict needs readings over time, which an `exec` probe, a new
process each run, does not keep. So each durable copy of a store with
two or more copies gains a container named `catchup` that runs
`/library-operator-pod catchup`. It reads its agent over the pod's
loopback every 5 seconds and serves the verdict on `GET /ready`, port
8790, named `catchup`: 200 or 503, with one line naming the state and
the gap count, and no title or path. Its `readinessProbe` is an
`httpGet` of that path, with `periodSeconds: 10`, `timeoutSeconds: 2`,
and `failureThreshold: 3`. A verdict older than 15 seconds answers 503.

A state that is not ready shows in the kubelet's `Unhealthy` Event,
which carries the probe's line. The container writes a log line when
its state changes, and exports the state as a gauge on the same port,
which the catalog `PodMonitor` scrapes, so `GapsNoPeerHolds` and
`NotQuiet`, which read ready and so post no Event, can still be found
and alerted on. Nothing it writes or exports changes the verdict.

The catalog agent's metrics port is 9090 (`config.toml`,
`[telemetry.prometheus]`). `progress.toml` opens none, so each durable
progress copy sets `TELEMETRY__PROMETHEUS__ADDR=0.0.0.0:9091` on its
agent. A store of one copy has no `catchup` container, because it has
no peer to compare with and no budget to keep.

## Every reader of a pod's readiness

Each of these reads every container of a copy but `catchup`, through
`everyContainerReadyBeside` (`status.go`), so the catch-up verdict
reaches them only where this plan says, and a failing reporter or
confirmer still reads not ready:

- the gossip `EndpointSlice` (`endpoints.go:149`). The `Service`
  publishes not-ready addresses (`service.go:138`), but DNS answers a
  headless name from the endpoints whose `ready` is true, so a behind
  copy must stay in the slice;
- the `Catalog`'s `Ready`, through `catalogPodBlocker`
  (`catalogpod.go:214`), and a `Library`'s `Ready`, which reads the
  first copy through the same function (`status.go:249`);
- `status.replicas` (`storeReplicaCount`, `storereplicas.go:178`);
- the Jellyfin backfill's start (`progressStoreListening`,
  `jellyfinbackfilljob.go:195`).

Catch-up shows in one new `Catalog` condition, `CopiesCaughtUp`, which
is `False` while a copy that runs `catchup` has not caught up, and names
the copies. A copy that has not started counts, because it starts empty.
A copy the scheduler has refused for 5 minutes does not, as the budget
leaves it out. The reason is `CatalogCopiesBehind` or
`ProgressCopiesBehind`, and only the first holds a `Library`'s `Job`s.

## Jobs and the reporter

Each `Job` that reads the catalog checks its own agent in process,
after `awaitCatalogSync` returns and within the same `SYNC_TIMEOUT`,
and fails at the timeout as that wait does, so the `Job` retries and
never reads a copy that is still filling. A `Job` created while
`CopiesCaughtUp` was `True` carries `LIBRARY_COPIES_CAUGHT_UP=true`. It
waits until its agent has an `Alive` member, lacks at most 5 versions
with a short apply queue, and has completed two handshakes after its
first with fewer than 100 sync changes between them, with no quiet
minute. Any other `Job` runs the whole verdict, with the 10-minute wait
for gaps no peer holds cut to half the time left, and the 45-minute
ceiling kept, so a `Job` whose agent is still receiving fails at the
timeout. An agent that does not answer fails both at the timeout. Only
the phases that start with the `Job`, those that wait for no other
phase, make the check, because the later containers read the same
agent, which by then holds what its peers had. The callers of
`awaitCatalogSync` are the walk's scan (`walkchanges.go:257`), each
phase role (`factsrole.go:131`), the orphan sweep (`orphans.go:379`),
and the titles placement (`titlesplacerun.go:100`).

The operator also creates no `Job` of a `Library` that reads the
catalog while `CopiesCaughtUp` is `False`, because a `Job`'s agent
syncs from the durable copies. The `Job`s of `runLibrary`
(`libraryschedule.go:110`) and the titles `Job`s wait. Worker `Job`s,
which read no catalog, and the cleanup `Job`, whose deletes reach a
behind copy as it fills, do not. A `Job` that runs is not stopped. The
hold ends 60 minutes after `status.catalogBehind.since`, the time a
catalog copy fell behind; the operator then creates the `Job` and posts
a `Warning` Event `StartedBehindCopies` on the `Library`. A copy of the
progress store starts no such spell. When every catalog copy catches
up, `status.catalogBehind.caughtUp` records it, and the spell ends 10
minutes later, so a copy that flaps keeps the first start and cannot
stretch the hold without bound. The bound is in the API so that an
operator restart or a new leader keeps it. While it holds a `Job`,
the `Library`'s `Ready` reads `False` with the reason
`CatalogCopiesBehind` and the time the `Job` will start anyway.

The reporter on copy 0 waits for `GET /ready` on its own pod's loopback
before its first report of each `Library`, within the bound it already
has (`reportSyncBound`, `reporter.go:376`).

## The budgets

The operator stands one `PodDisruptionBudget` for each store whose
copies, as `storeCopies` counts them (`storereplicas.go:121`), are two
or more, owned by the `Catalog`:

```yaml
apiVersion: policy/v1
kind: PodDisruptionBudget
metadata:
  name: <catalog>-catalog        # and <catalog>-progress
spec:
  minAvailable: <placeable copies - 1>
  unhealthyPodEvictionPolicy: IfHealthyBudget
  selector:
    matchLabels: {<storeLabelKey>: <store label>}
```

`minAvailable` is an integer, because the copies' controller is the
`Catalog` (`catalogreconcile.go:160`), which has no scale subresource,
and the disruption controller computes `maxUnavailable` or a percentage
only from a scale. With three copies and one behind, two are healthy
against a minimum of two, so the API server admits no eviction of a
ready copy, and admits the eviction of the behind one. When fewer copies
are ready than the minimum, it admits no eviction at all. The 45-minute
ceiling bounds that wait, and the suspend annotation below ends it at
once.

A copy is placeable unless its `PodScheduled` condition has been
`False` with the reason `Unschedulable` for 5 minutes. Each unplaceable
copy lowers `minAvailable` by one, and with fewer than two placeable
copies the operator deletes the budget, because a budget that counts a
copy that cannot run admits no eviction for as long as that lasts. A
copy that was just created still counts, so a replacement in progress
cannot let a drain take a second ready copy. A copy above the count the
`Catalog` asks for counts too until the sweep takes it down, so a scale
down cannot let a drain take two copies. The operator's backstop pass
reads the condition again within 10 seconds of the end of the 5
minutes. The message of `CopiesCaughtUp` names the copies the budget
leaves out.

The annotation `library.liken.sh/suspend-disruption-budgets` on the
`Catalog`, with the reason as its value, makes the operator delete both
budgets and write neither back, and `CopiesCaughtUp` says so. Deleting a
budget by hand does not work, because the next pass writes it again.

`liken`'s drain evicts through the Eviction API, but it reboots the
machine 5 minutes after the drain starts whatever the budgets say
(`liken/machine-operator/drain.go:55`). So in a `liken` rollout these
budgets delay each machine by at most 5 minutes, and do not pace a
30-minute refill. A `kubectl drain` waits. Whether `liken`'s drain should
wait on workload budgets is a follow-up for a `liken` plan, outside this
one.

## The operator's own replacement

`standPod` evicts a stale durable copy of a store of two or more copies
through the Eviction API, in place of its delete. In the same pass it
stands the store's budget before any eviction. A budget the disruption
controller has not yet observed makes the API server refuse every
eviction with 429 until the controller writes its status, so the first
eviction after a budget is created waits a pass or more. Within a
store:

- no stale copy is evicted while any copy of the store is not ready,
  by the pod's `Ready` condition, except a stale copy that is itself the
  only one not ready, because its template can be the fault the new
  template fixes;
- a copy the scheduler has refused for 5 minutes does not hold the
  replacement, as the budget leaves it out;
- under the suspend annotation, a copy that runs and has not caught up
  holds nothing, and a copy that does not run yet still holds the next
  eviction;
- at most one copy is evicted in a pass;
- the highest index goes first, and copy 0, which carries the reporter,
  goes last;
- a 429 is retried on a later pass.

The replacement of a pod the kubelet ended (`replaceEnded`,
`endedpods.go:76`) and the force delete of a copy stranded on a lost
node (`storeheal.go:123`) keep their deletes. Screen pods and `Job`
pods are outside the rule.

The fake API server of `library-operator`'s tests (`fakeevictions_test.go`)
serves the `pods/eviction` subresource, which
answers as the API server does from the budget's status as the test
seeds it, in the order of upstream's
`pkg/registry/core/pod/storage/eviction.go`: a pod that is Pending,
ended, or being deleted is admitted with no budget; a pod no budget
selects is admitted, and one that two select answers 500; a pod that is
not ready is admitted with no charge under `AlwaysAllow`, or when
`currentHealthy` is at least `desiredHealthy` and `desiredHealthy` is
above 0, with no look at the generation; any other pod is refused with
429 while `status.observedGeneration` is behind the generation, and
otherwise admitted when `disruptionsAllowed` is above 0, which it
lowers, and refused with 429.

## The cost of each release

The operator image is in every copy's pod spec, in the confirmer, the
reporter, the progress role, and now `catchup` on every durable copy,
so every operator release replaces every copy of both stores, the
progress copies past the first included. The stores roll side by side,
one copy of each at a time. A copy that comes back on its node with its
data is ready in about 2 minutes: its start, a handshake, and a quiet
minute. A copy that the scheduler places on another node refills for
about 30 minutes, at most 45. So a release takes about 6 minutes for
three copies on their nodes, and up to about 2 hours when each lands on
a new node. A copy not ready for 15 minutes fires an alert such as
`KubePodNotReady` from `kube-prometheus`, and a cluster that runs one
tunes it.

## Permissions

`deploy/rbac.yaml` gains `create` on `pods/eviction`, and `get`, `list`,
`watch`, `create`, `update`, and `delete` on
`policy/poddisruptionbudgets`.

## Documentation

- `docs/content/docs/guides/catalog.md`: what a copy's readiness means,
  why `Job`s wait after a copy moves, the budgets and the annotation,
  the cost of a release, and what to do about `GapsNoPeerHolds`.
- `docs/content/docs/reference/catalogs.md`: `CopiesCaughtUp`, the
  states, and the annotation.
- `docs/content/docs/reference/libraries.md`: `CatalogCopiesBehind` and
  `StartedBehindCopies`.
- `docs/content/docs/reference/metrics.md`: the progress agent's port
  9091 and the `catchup` gauge.
- The skills under `library-operator/skills/` made from those pages.

## Comments this plan finds false

- `objects.go:430` says that neither Corrosion agent carries a
  readinessProbe because readiness gates the agent's place in the
  gossip `EndpointSlice`. The reason holds today only because the slice
  copies the readiness of every container. After this plan the slice
  reads every container but `catchup`, and the probe is on `catchup`.
- `endpoints.go:89` says the slice's `ready` is the kubelet's verdict on
  the pod. It becomes the verdict on every container but `catchup`.

## Alternatives set aside

- **The gauge or the gap count alone.** Both read 0 on a copy that has
  not heard of a writer, and the gauge counts ranges.
- **`/v1/health`.** It answers 503 when the agent committed no change
  in the last 120 seconds (`corro-agent/src/api/public/mod.rs:535`,
  window at `corro-agent/src/agent/setup.rs:186`), so an idle copy
  that is caught up fails it.
- **Publishing the verdict on the bus into the `Catalog`'s status.**
  The pod's readiness, its Events, and the gauge carry the verdict
  without a topic per copy.
- **A sync target written by the operator.** A pod's environment cannot
  change, so it would need a `ConfigMap` rewritten as runs are
  confirmed, and the progress store has no runs.
- **A readiness command in Corrosion.** The fork carries reliability
  fixes and no features.
- **A `StatefulSet` with `OrderedReady`.** It would move pod creation,
  the heal, and the ended-pod handling out of the operator.

## How the work is proved

Unit tests, on the Go toolchain alone, over the fake clock of a
`synctest` bubble:

- the verdict, as a table of readings: no handshake; no `Alive` member;
  a missing counter
  series read as 0; 99 and 100 changes in a minute; 5 and 6 gaps; a queue
  of 101; 10 quiet minutes with 6 gaps entering `GapsNoPeerHolds`, which
  holds at 6 and leaves at 7; 45 minutes of `Receiving` ending in
  `NotQuiet`; 45 minutes from the start with no handshake; a copy ready
  once returning to ready on 5 gaps while changes still arrive; 6 gaps
  on 3 readings; a falling handshake or sync counter; a copy two hours
  old that falls behind; an agent unreachable past the ceiling;
- the readings, against a fake agent in the test's process: the metrics
  port down and the query answering an error both read
  `AgentUnreachable`; a verdict older than 15 seconds answers 503;
- the gap count, against a real SQLite database: only the gaps of
  `Alive` writers count;
- the `Job` wait: the first container waits for the verdict after the
  sync target and fails at `SYNC_TIMEOUT` while its agent receives; a
  `Job` of caught-up copies waits for the members, the gaps, and two
  quiet handshakes; an unreachable agent fails both waits;
- the pods: a store of two or more copies has `catchup` with its probe
  and thresholds, and a store of one copy has none; a durable progress
  agent sets `TELEMETRY__PROMETHEUS__ADDR` and a screen pod's does not;
- each reader of readiness, with a copy whose agent is ready and whose
  `catchup` is not: the slice lists it as ready; the `Catalog`'s and the
  `Library`'s `Ready` do not read `PodPending` or `CatalogPending`;
  `status.replicas` counts it; the backfill starts; `CopiesCaughtUp` is
  `False`;
- the budget: `minAvailable` one less than the placeable copies, with
  `IfHealthyBudget`; none for one copy or on a class that is not
  per-node; lowered by a copy unschedulable for 5 minutes and not by one
  just created; deleted under the annotation; written on divergence
  only;
- the replacement, against the fake API server with eviction: the budget is
  written before the first eviction; three stale ready copies lose copy
  2 alone; nothing is evicted while a copy is not ready, except a stale
  copy that is the only one not ready; copy 0 goes last; a 429 leaves
  the pod; a stranded copy is still force deleted; a screen pod is
  replaced by its own rule;
- the `Job` gate: a due walk waits while `CopiesCaughtUp` is `False`,
  starts after 60 minutes from `status.catalogBehind.since` with the
  Event, and the `Library` reads `CatalogCopiesBehind`; the spell keeps
  its start over a flap;
- the fake's eviction, against its own rules.

On a cluster, a drill on a namespace of three copies of each store:

1. Cordon the node of one catalog copy, delete the pod, and uncordon
   once the replacement runs on another node with an empty directory.
   It reads `Receiving`, then `CaughtUp`, while `corro_db_gaps_sum` on
   it falls to 5 or less. Compare its row counts of `movies` and
   `episodes` with a peer's when it turns ready, and record the time.
2. While it is behind, `kubectl drain` the node of a second copy. The
   drain waits on the budget and completes after the copy is ready.
3. While it is behind, request a walk. No `Job` is created, and the
   `Library` reads `CatalogCopiesBehind`.
4. While it is behind, the slice lists it with `ready: true`, and a new
   `Job`'s agent joins the cluster.
5. Roll a release, and watch the operator evict copy 2, copy 1, and copy
   0 of each store, each after the copies before it are ready.

## Open questions

- That DNS drops an endpoint whose `ready` is false although the
  `Service` publishes not-ready addresses comes from the Kubernetes
  contract for slices, not from a reading of CoreDNS. Step 4 checks the
  behavior after the change.
- That Corrosion's `config` crate reads `TELEMETRY__PROMETHEUS__ADDR`
  into the nested table follows the rule in `config.toml`'s header; the
  build checks it.
- A `Job` whose own copy refills for longer than `SYNC_TIMEOUT`, 10
  minutes by default, fails and retries, and on a `per-node` claim a
  retry on another node starts from an empty directory again.
- The open problem of a store with one copy that loses its data when its
  pod moves is related: a replacement placed on its old node needs no
  refill. [Plan 122](122-the-stores-move-to-sqlite-operator.md) settled it.
