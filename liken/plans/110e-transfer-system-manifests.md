# 110e, Transfer the Flux sync objects to the elected cluster operator

Milestone 110e. Proposed on 2026-12-14. Nothing is built.

> [!WARNING]
> **Release gate. Plan for two releases on an existing fleet.**
>
> **Preparation release** will ship compatible readers, schemas,
> permissions and dormant writer support. Keep local writers active.
>
> **Activation release** may request transfer only after checking every
> running and fallback image, boot source and eligible operator host.
> A skipped preparation release or unknown slot blocks transfer.
>
> **Rollback limit** starts with the first local retirement. From
> then on, only compatible releases may boot, including recovery media.

A fleet that skips preparation will stay on the local writer. Upgrade
it through preparation and prove that build before another upgrade
puts it in the fallback slot. Verify both slots again. A fleet whose
boot sources already satisfy the contract need not wait for another
tag. The checks below will apply even to a fresh installation.

The preparation release will remain useful on its own by detecting
differences without taking ownership.

This part of [milestone 110](110-refactor-the-boot-path.md) will give
the fleet one writer for the `GitRepository` and `Kustomization` named
`flux-system` in the `flux-system` namespace. Today
[`seedFluxSync`](../init/features.go) writes both to `flux-sync.yaml`
on every machine. Each leader's k3s can reapply its copy on startup.
After transfer, restarting a leader with an older cluster document
will leave the live sync alone. The elected operator will also repair
drift without waiting for a host restart.

This will be a separate project. The rest of the boot work can ship
without it. The [older leader problem](open-problems/an-older-leader-applies-its-manifests-over-a-newer-leaders.md)
will stay open for the other manifests.

## Prepare a release that can also serve as the fallback

Keep the local writer in charge. Have the elected operator use
[`Cluster.FluxConfig`](../cluster/features.go) and the same rendering
rules as `init`. Compare the live source URL, branch, Secret reference,
intervals, normalized path, source reference and prune setting. Ignore
API defaults outside these fields, metadata and status. Report missing
objects, invalid configuration, denied access and differing field names
in a proposed `FluxSyncReady` condition on the `Cluster`. Record
transitions with `Recorder.SetCondition`. Make no writes to the pair.

Add the read and watch permissions in the feature's namespace. Open
name-filtered reflectors when the APIs exist. Missing Flux CRDs or
older RBAC must never block the fleet watches or reboot grants. Keep
the namespace and deploy key permissions in `flux-system.yaml`.
[`cluster-operator`](../cluster-operator/flux.go) will keep minting
the key and seeding missing controllers. Git will keep managing the
controllers after the first sync.

Ship the retirement and elected writer behavior below in this release
too, dormant until requested. Test both binary and template combinations
in [milestone 110a](completed/110a-test-boot-and-upgrade-recovery.md). The
`:installed` image comes from whichever machine runs the pod. Record
the running binary's protocol version and pod UID when it takes the
`liken-cluster-operator` Lease. A template annotation cannot prove
which binary won.

## Retire the local files

Plan on a second release so an upgraded machine can fall back to
the first. Make transfer an explicit, one-way operation per fleet.
Publish the minimum rollback version and the offline repair procedure
before enabling the request. Require a deliberate request from the
fleet owner. Neither enabling Flux nor upgrading the OS will request
a transfer. Before the first retirement, a failed check will leave
all local writers in charge. Afterwards resume the same transfer on
compatible builds. Do not automatically restore local files.

1. Before accepting a transfer request, check the running and fallback
   images of every machine against the releases that implement the
   protocol. Require finished boot trials, current heartbeats and a
   capable elected operator. Include followers, departing leaders and
   machines that can run the operator. A missing machine, unknown slot
   or skipped preparation release will block the request. Show which
   machine and slot need attention.
2. Exclude older boot media before enabling transfer.
   The [shared cluster identity](open-problems/every-machine-carries-the-keys-of-the-whole-cluster-identity.md)
   lets an old stick start a server before a `Machine` status check.
   Require an inventory of bootable copies, withdrawal of incompatible
   media and control over new boots. If the fleet cannot enforce that
   boundary, leave it in comparison mode. Reject incompatible targets
   before staging. Require replacement and joining hosts to carry the
   retirement decision before starting k3s, including on a promotion.
3. Record a unique transfer ID and participating machine UIDs in
   a proposed immutable `Cluster.spec.fluxSyncTransfer` field.
   Teach [the classifier](../cluster/changes.go) to treat adding
   this field alone as a k3s restart.
   Freeze membership and the Flux declaration during transfer.
   Record the two live object UIDs before retiring any file.
   Require a matching live pair, the namespace mark `liken.sh/feature=flux`
   and a repository that leaves both objects to `liken`. Stop if Flux
   inventories either object. Removing a self-managed `Kustomization`
   from Git with pruning enabled can delete the fleet's workloads.
4. Use the ordinary disruption turns to restart k3s. Before stopping
   it, persist the transfer ID on `machineState` outside both slots
   and the staged documents. Require durable storage before transfer.
   Suppress rendering on boot and every restart,
   even with a proven older document. After k3s stops, remove only
   `flux-sync.yaml`. Check both the legacy top level and the `liken`
   subdirectory after seed refresh and before each launch. A failed
   read, removal or durable write must block a launch that could replay
   the file. Report the path and error locally for offline repair.
5. After k3s signals readiness, publish the checked ID and boot ID
   through the facts tree and `Machine.status.fluxSyncTransfer`.
   Recheck membership, slots, trials and every acknowledgement before
   recording the ID in `Cluster.status.fluxSyncTransfer` with a resource
   version precondition. Only a matching ID authorizes the writer.
   On interruption resume the same transfer. The live pair keeps
   syncing. Neither a version number nor one host's disk can prove
   that all local writers stopped.

Keep the request across feature disablement. If status loses the ID,
repeat the checks. Ship the schema and admission rules before use and
raise the CRD revisions. A missing decision cannot authorize a write.
A missing record and an old proven document must never silently
restore rendering. Before transfer, provision each eligible boot source
with a persistent instruction to require a valid retirement decision.
Verify this independently of the record it protects. Until retirement
it will explicitly permit local rendering. After retirement only the
transfer ID will be valid. If a source cannot distinguish loss of
the record from permission to render, block transfer. Exercise a lost
record with the fallback slot and an older proven document.

Restore a damaged retirement record from compatible recovery media
bearing the same ID before restarting k3s. Keep the local writer off
even if no operator can win the election. Never roll back across the
protocol boundary once retirement starts.

## Adopt the pair in place

Leave the k3s `Addon` and its inventory alone. An empty replacement
file could make k3s prune both objects. Never delete, recreate or
strip finalizers from a live object to change writers. Recheck the
comparison and both recorded UIDs before adoption. If either changes
during transfer, stop and report the conflict.

Use the guarded client in [`run`](../cluster-operator/main.go). On
activation and each election, read each object before reading the
current `Cluster` and committed ID. Stamp both objects with the new
election term (`Lease` UID and transition count) using object UID
and resource version preconditions, even if their specs match. Read
the live `Lease` after reading each target and abandon the pass if
its term or holder changed. Require that term and the observed
resource version on each subsequent patch. A paused former leader
cannot overwrite a stamped object. On conflict discard the pass and
read again. A successor must finish both stamps and recheck both
specs before reporting success.

Add namespaced create permission for fresh pairs and restrict
patches to the named objects. Patch only the rendered fields.
Preserve inventory, status, finalizers and unrelated edits. A source
and path change can expose the old path in the new repository.
Suspend the sync before changing the source, wait for the new
artifact at the requested generation, then apply the path and prune
setting before resuming. Persist which suspension the operator owns
so a successor can finish and a user's suspension stays in effect.
For re-enablement after transfer, create the source first and wait
for it before creating the sync suspended. A delayed create from a
former leader can outlive an election. Require the current holder
to check the transfer, source revision and desired fields before
resuming. Test delivery of the old create after a leadership change.
On a create conflict inspect the
existing object. Only explicit feature removal will invoke the
[existing teardown sequence](../cluster-operator/janitor.go).

## What will prove the handoff

Write failing tests first. Extend `featureFixture`, `retractionFixture`
and the seed tests under `init/` with stale files, failed removal,
interrupted retirement, fallback and a restart with staged credentials.
Use `fluxCluster` and the delayed request in
[`pausedleader_test.go`](../cluster-operator/pausedleader_test.go)
to test comparison without writes, incomplete acknowledgements, a
successor with unchanged desired fields and a late patch. Test invalid
parameters, both prune values, missing permissions, loss between writes
and disablement. Run from `liken/`.

    go test ./cluster ./init ./machine-operator ./cluster-operator
    make test

Extend the [milestone 110a drills](completed/110a-test-boot-and-upgrade-recovery.md)
with a Git-managed workload. Watch both UIDs, inventory, workload UID,
sync revision and the Lease before each transition. Bound every wait.
Prove an old fallback and an incompatible join block transfer. Finish
the upgrade, interrupt retirement, resume, kill the writer between
patches, restart the older compatible leader and promote a follower.
Verify the same objects survive, Git advances, and rollback to the
preparation release leaves local rendering off. Check removal separately
with pruning enabled. Update the [GitOps guide](../docs/content/docs/guides/gitops.md)
and API reference with the checks, blocked states and repair steps.

Keep the older leader restart as a regression for the transferred
pair. Compare both specs and UIDs before and after the forced pass.
The preparation release alone cannot close this case. After activation
remove only the resolved scope from the older leader problem. Keep
the other files and their pruning risks open.

For explicit removal, reproduce [a stuck teardown](open-problems/a-stuck-flux-teardown-shows-nothing-on-the-cluster.md)
by refusing the pod list and the finalizer patch separately. Decide
when to report a failure. Require the blocked stage and error on the
`Cluster`, an event on transition, and progress after access returns.
Close this case with the fix after testing retries and completion.

## Where this milestone ends

Close with the pair and its recovery path. Keep identity, image imports,
host feature hooks, k3s components and the core operators' CRDs, RBAC,
election permissions, `Deployment` and `DaemonSet` available locally.
Prove a cold start and repair of a missing operator from the seed with
the registry unavailable.

Before moving another file, require a separate plan that identifies all
objects k3s could prune from it. Select the release by `spec.version`
and verify the corresponding offline bundle against the catalog digest.
If unavailable, keep working objects and report the wait. Prove deliberate
rollback to an older compatible bundle with a different release running
the elected operator. A schema downgrade will need separate evidence
that every stored object survives reads and writes without losing fields.
