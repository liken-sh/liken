# 110e1, Prepare to transfer the Flux sync objects

Milestone 110e1. Proposed and built on 2026-12-15. This is the first
release of [milestone 110e](110e-transfer-system-manifests.md).
The mixed-version drills passed on both firmware types. The second
release will open the request and approval path.

> [!WARNING]
> **Keep activation closed in this release.** It must be possible to
> boot either installed slot and elect any eligible operator after
> the first host retires its file. The first compatible release is
> [2026.12.15-001](https://github.com/liken-sh/liken/releases/tag/2026.12.15-001).
> Prove it as the fallback before enabling any new request.

## What changes without a transfer

Each leader's k3s still applies the `GitRepository` and
`Kustomization` named `flux-system` from a local file. An older
leader can still overwrite newer settings. Waiting for every host
to upgrade once leaves an older release in each fallback slot.

The elected cluster operator now compares both objects with the
[same typed fields](../../cluster/fluxsync.go) that `init` renders.
`FluxSyncReady` describes the declaration. Flux's own conditions
report the fetch and the apply. The observer never repairs the pair.
A missing API or grant on an older template must leave reboot grants
and fleet watches working.

When a person disables Flux, [teardown](../../cluster-operator/janitor.go)
now reports the first failed step on the Cluster and retries from
the namespace ownership check. After the controllers and their pods
stop, remove only the Flux finalizer, check object identity and wait
for other finalizers. Refusing the pod list used to leave only a log
line. Refusing the finalizer patch could leave removal stuck forever.

## What a compatible fallback must do

A `release.yaml` annotation, `liken.sh/flux-sync-protocol: "1"`,
identifies a participating build. Each machine checks the installed
documents against its release catalog and reports the two digests
and any problem. The elected operator reports its protocol and pod
UID. A template alone cannot say which binary won the election.

For a request, the machine operator verifies every release artifact
and both deployment layers in the background. It reports `checkedID`
only for that request and boot. A slot change invalidates the result.
After adoption, a matching local retirement and acknowledgement
let a restarted operator skip reading the two images again.

The API blocks adding `spec.fluxSyncTransfer` to a running fleet.
This build cannot approve a new request. It can resume a transfer
approved by a later release, including after a rollback.

1. Keep the immutable transfer ID, original machine UIDs and both
   object UIDs in the Cluster document, even while Flux is off.
   The machine operator requires the matching approval before staging.
   Adding the request alone uses a k3s restart turn.
2. Before stopping k3s or rendering a seed, `init` checks both slot
   documents. It writes `flux-sync-retired` on `machineState` first
   and flushes a guard with that ID at each slot root. A consistent
   decision can repair a missing guard. A surviving guard with no
   decision, a conflict or an unreadable record blocks launch.
3. After k3s exits, remove `flux-sync.yaml` from the top level and
   the `liken` subdirectory before every launch. Never write an empty
   replacement. It could cause k3s to prune the pair. Keep the
   namespace, permissions and controller bootstrap available locally.
4. Wait for `READY=1` from that child. Publish the ID and boot ID
   together in `/run/liken/facts/fluxSyncTransfer`. An older proven
   document or a credentials-only restart cannot turn seeding back
   on. Refuse a trial of a release that cannot honor the decision.
5. The elected writer also needs the matching active ID. Before
   adoption it checks both original UIDs. Each stamp includes the
   `Lease` UID and transition count and the Cluster UID and generation.
   A delayed write can outlive an edit even within one election term.
   The [activation plan](110e-transfer-system-manifests.md) describes
   conflicts, interruption and safe resumption.

Keep leaders and features fixed between approval and adoption. Leave
`spec.version` editable so the fleet can roll back to a compatible
release. Activation waits for every machine to run the target and
prove both installed slots again.

Once both documents carry the same valid transfer, the machine
operator checks for adoption on the Cluster and retirement on this
boot. With both confirmed, a change only to the parameters of an
enabled Flux feature leaves the proven document alone. The elected
operator reads the live Cluster. The machine operator reports
`ClusterConverged=True` with reason `HostSettingsMatch`, withdraws
any unused stage and asks for no turn, even during a compatible
release rollback. An attempted stage keeps its trial protection.
Without confirmation, the ordinary document comparison applies.
Other host edits still follow their rollout rules. Enabling or
disabling Flux changes local manifests and needs a k3s restart.

A joining or reinstalled host cannot wait for an operator to tell it
to retire. The installer requires a current seed, durable state and
a compatible release for a transferred fleet. It puts the verified
release and deployment layer on both slots, keeping A first. Without
a transfer it still leaves B empty. A current recovery seed also
constrains older documents on restored disks. Without a matching
retirement decision an older document cannot authorize launch.
The fleet owner must discard old installation and recovery media.
The operator cannot inventory them.

## Evidence to keep

The [host tests](../../init/fluxretirement_test.go) cover interrupted
guard writes, both stale paths, a lost decision on fallback and a
late readiness notification. [Installer fixtures](../../init/fluxinstall_test.go)
exercise a new seed on UEFI and BIOS. The [teardown tests](../../cluster-operator/fluxteardownerrors_test.go)
deny the pod list and finalizer patch, check the warning and allow a
later pass to finish.

On 2026-12-15 the [five-machine drill](../../dev-cluster/flux.md)
upgraded the lab from 2026.12.14-002 on UEFI and BIOS. Each run
elected the new binary on the old template and the old binary on the
new template. The fleet completed its turns. Both Flux objects and
the ConfigMap kept their UIDs and the inventory still named the
ConfigMap. On UEFI the observer reported a changed interval without
repairing it. Git advanced, and the ConfigMap survived explicit
removal after a denied finalizer patch and retry. On BIOS the API
rejected an attempt to add a transfer request on preparation.

In the disposable BIOS lab we also tested preparation as the fallback.
A second local build enabled approval with a Go overlay. We removed
the preparation admission rule on the lab API only. Upgrading every
machine left the local files in charge. After an explicit request,
we held one follower on Manual. Four machines retired their files.
We deleted the elected pod and verified that its successor still
waited for the follower before adopting the pair in place.

Changing branch and path together advanced the same ConfigMap.
All five machines refused a target without the protocol, then
returned to preparation. Each machine kept the same ID in its
decision and both guards. Neither local sync file came back.
The elected preparation binary repaired a changed interval. The
first branch edit had left every machine waiting for its next boot.
After we fixed that, changing the branch and path back kept all five
machines Ready. The ConfigMap changed in place. Boot times and k3s
restart counts stayed the same.

Repeat the [recovery drills](110a-test-boot-and-upgrade-recovery.md)
and prove the fallback with an approved transfer before the second
release can activate it. Keep the
[older leader problem](../open-problems/an-older-leader-applies-its-manifests-over-a-newer-leaders.md)
open through activation.
