# 110a, Test boot and upgrade recovery

Milestone 110a. Proposed and built on 2026-12-14. The Go tests,
[five-machine upgrade](../../dev-cluster/upgrade.md) and
[recovery procedures](../../dev-cluster/recovery.md) are available.
The interruption, power cut, panic, wedged k3s and deliberate downgrade
drills have not run under either firmware. The incompatible operator
ran only under UEFI. **These results do not clear the release gate.**

## Measurements on 2026-12-14

The OS at `15c30c24b` passed `make test`. In temporary builds, removing
the attempted marker, skipping artifact checks or staging before
verification each failed the corresponding test. The single-machine
smokes reached Node Ready after 23 seconds under UEFI, 17 under BIOS
and 18 on the UEFI hardware shape. All reported kernel settings and
applied the k3s manifests.

The five guests each used four virtual CPUs, 4096 MiB for installation
and 1024 MiB on disk. Each release below names the SHA-256 digest of
its served `release.yaml`.

| Build | Version | SHA-256 |
| --- | --- | --- |
| Published baseline, `b673d51a1` | 2026.12.13-001 | `20704218150afde9744ffb68ba6bd4b713773bbda8c2f277b21ef93817a62155` |
| Local build | 2026.12.14-901 | `762d2bc84e5d0adab5b9d195ea3432f80ea14b2f9975b01c03568d0227413fb0` |
| Missing mount at startup | 2026.12.14-902 | `8603e45e5518b9c49a56434559da3a526258afd66c4c716dcedaf4b362797432` |

Under UEFI the negative control stopped on `node-4` with
`missing mount /drill-required` before a leader took a turn. With
fresh disks and the compatible build, the follower promoted B under
the old template. After `node-2` upgraded, the steward replaced the
follower's pod. On `node-5` the old image ran with the new template
without a reboot. All five machines reached Ready on B. Editing the
script while it ran caused a shell error after the last watch. A
separate verification on the same fleet confirmed all five running
builds, templates, renewed leases, Ready status and no remaining turn.

Under BIOS, `fleet.sh` ran from fresh disks through cleanup. It checked
both combinations, reconnected when the founding leader rebooted,
and confirmed five Ready machines on B with new templates, matching
image IDs, renewed leases and no outstanding turn.

## Original proposal

> [!IMPORTANT]
> **Release gate. No OS release is required for this milestone.**
> Run the baseline before a refactor and the candidate before rollout.
> The tests may ship alongside 110b. A single-node smoke result or
> a rollout that missed one mixed combination cannot clear this gate.

This first part of [milestone 110](../110-refactor-the-boot-path.md)
will give any OS change a repeatable test of what survives a restart
and what still works during an upgrade. It will deliver Go regression
tests, a QEMU drill under `liken/dev-cluster/`, and contributor
instructions. It will leave the running OS, disk formats, scheduling
and reboot rules unchanged. Run commands from `liken/`.

## What has to work across releases

This carries forward the decision of milestone 108 on 2026-12-13.
A follower can boot before a leader publishes the new pod templates.
A pod recreated on an older node can get a newer template. In the
[recorded failure](../open-problems/system-pods-lag-the-booted-release.md),
a new binary needed a missing mount. The rollout stopped before a
leader could supply it. [Milestone 54](54-system-pod-template-lag.md)
fixed that case.

`AGENTS.md` will ask contributors changing a system pod or its binary
to compare mounts, arguments, environment, configuration and permissions
with the previous published release in both directions. They will
explain how each combination starts, keeps the rollout moving and
finishes pending work when the versions match. If either would break,
they will stage the change across releases, for example by shipping a
mount before requiring it. Versioned image references could name an
image missing from the node. Static pods would need another way to
supply credentials. We will keep the local `:installed` images and
the DaemonSets' `OnDelete` strategy.

## Reopen the files after each interrupted write

The tests will start with a proven A and target B. They will reconstruct
the state immediately before and after each rename and firmware change,
discard in-memory state and run the existing recovery paths against
those files. Each case will check the next boot choice and the records
left for the boot after it. The tests will use temporary directories,
`testing/synctest` for deadlines and the following fixtures.

1. With `makeRelease` and `serveRelease` in
   `machine-operator/download_test.go`, interrupt a download during an
   artifact, the deployment copy and publication of `release.yaml`.
   Check the proven files byte for byte. Retry with the same target,
   then repeat with a different target. Only a complete verified slot
   matching the staged digest may boot. Include the mixed files from
   [milestone 73](73-a-staged-slot-stays-the-release-it-names.md).
2. Use `stagedRelease`, `slotFirmware` and `installedGRUBHome` in
   `init/`. Before the attempted marker, A will keep B pending. Between
   the marker and the one-shot write, A can reject B without B ever
   running. Record that distinction. After arming, check that
   `BootNext` or `try_slot` selects B once while `BootOrder` or
   `default_slot` still prefers A. Simulate consumption and a reset.
   A will reject the attempted hash and leave it disarmed.
3. Reopen the store after promotion but before the firmware update.
   Boot A and check that `settleSystemRelease` restores preference for
   B. Boot again and confirm B. Repeat after the preference write.
   Extend `init/provingwatch_test.go` to distinguish a lost operator
   during a trial from a promotion before the deadline.

These checks will cover logical state transitions. A temporary directory
cannot establish [what survives a BIOS power cut](../open-problems/the-bios-arm-has-no-device-flush.md).
For each passing characterization test, temporarily break the behavior,
observe the failure and restore the code. Run `make test`. Keep the
guest drills separate from Go tests and leave the single-node smoke
tests intact.

## Run a follower through both template combinations

The [drill skill](../../../.agents/skills/dev-cluster-drills/SKILL.md)
will link to the new drill. It will extend the
[cross-version procedure](../../../.agents/skills/dev-cluster-drills/references/cross-version-drills.md).
Check that the lab is free first. Save logs outside the checkout.
Run `make smoke-uefi`, `make smoke-bios` and `make smoke-hardware`
separately before installing the fleet. Use fresh guest disks for each
run. Build the lab inputs with a distinct unused serial for each build.

```sh
make kubeconfig dev-cluster/image/deployment.cpio
version=$(date +%Y.%m.%d)-901
timeout 3000 make release VERSION="$version"
```

Use the previous published release's bundled toolkit to compose
`image/old-install.cpio` under `dev-cluster/`. Use `old` and the channel
directory from the linked procedure. Override the kernel too. Otherwise
QEMU pairs the current kernel with the older modules. Update the
procedure with this override.

```sh
firmware=uefi
timeout 600 make -C dev-cluster install NODE=node-1 FIRMWARE="$firmware" \
    VMLINUZ="/tmp/oldchannel/$old/vmlinuz" INSTALL_CPIO=image/old-install.cpio
make -C dev-cluster run NODE=node-1 FIRMWARE="$firmware"
```

Manage `run` and the server as background processes with a deadline
for the whole drill. Repeat for the other guests. Use the same
`FIRMWARE=uefi` or `FIRMWARE=bios` throughout each run.
Before `make serve`, put the fetched baseline version directory beside
the candidate under `releases/dist/`. Verify both served digests against
the catalog and keep the server running for the drill.

1. Wait for all five machines to be Ready on the baseline and for
   each operator to log its first proven release. Save the original
   `spec.rebootPolicy` values. Set the three leaders and `node-5` to
   `Manual`. Check that no approval or turn is outstanding. Leave
   `node-4` on `Auto`. Patch `Cluster` `lab` through `dev-cluster/kubectl`,
   keeping both versions and their `release.yaml` digests in
   `spec.releases.catalog` and setting `spec.version` to the candidate.
2. On `node-4`, prove the candidate image runs with the old template.
   Exercise the change. Work may wait for a refresh. Require fresh
   status, heartbeat `Lease` renewals, promotion and return of the turn.
3. Return `node-2` to `Auto` so `node-1` keeps serving the forwarded
   API. Watch the DaemonSet template advance and the pod steward
   replace the stale pod on `node-4`. Verify pending work finishes
   without a manual patch.
4. Delete the machine operator pod on `node-5` once. Verify a new UID,
   the old image, the new template, renewed heartbeat and unchanged
   boot time. Exercise the change again.
5. Release the remaining machines. Require all five at the target
   and Ready without further intervention.

Before each transition, start watches for machines, turns, Leases,
templates and pods. Reconnect and read state again after a disconnect.
Bound every wait and save the last state on failure. Record
`status.boot.time`, `status.boot.slot`, `status.version.liken`, pod UID,
`liken.sh/os-version` and the running container's `imageID`. Match the
ID to the image in that node's build. Also capture the machine
operator's startup version. The shared tag cannot prove the build.
Missing either combination will fail the run.

Exercise any other changed system pod too. For the movable cluster
operator, record its node and election holder and verify it grants the
next turn. As a negative control, first run a disposable build whose
operator requires a mount absent from the old template at startup.
Require the drill to identify the blocked `node-4` and missing mount.
Then run the compatible build from a fresh baseline.

## Interrupt the upgrade and boot the older release

Repeat the successful upgrade and recovery cases under both firmware
types. Isolate each fault in a fresh run with only `node-4` eligible.
Interrupt a download by stopping the release server during an artifact
request. Verify a retry and continued heartbeat, then restore service.
Require promotion followed by another disk boot into the promoted slot.

In another run, cut power to the follower on the console message
that arms B, before the normal reboot. Inspect the stopped guest's
disks and firmware state, then restart from those same disks. Check
the attempted hash and actual slot against the console. A lost arm
with a false rejection will fail this check. A missed interruption
window will require another run.

For separate failed trials, build with `FAULT=panic` and
`FAULT=wedge-k3s` on the release command above. Capture the serial
console from before the trial. Distinguish the kernel reset from the
local proving timeout. Leave the candidate's persistent files in place.
Require a boot of A, readable machine and cluster documents, renewed
heartbeat, `VersionConverged=False` with `RejectedLastBoot` and
`status.boot.systemRejection` with the attempted hash, reason and time.
Check a second boot stays on A. Never wait for convergence to the
faulted version.

In a separate successful run, serve both releases and deliberately
select the older catalog entry after promotion. Verify the older OS
can read the newer persistent state and finish the rollout. Reinstalling
or restoring a disk snapshot would erase the evidence.

## What will count as done

Record the commits, versions, digests, firmware, guest resources and
observed results. Collect these observations on the unmodified OS
and repeat with the same inputs after each change.
Record unavailable measurements and their causes.

| Milestone | Observations before the change |
| --- | --- |
| 110b | Boot mode, console milestones, time to Ready and reset sequence |
| 110c | Applied and proven document hashes, turn, drain, request and resulting boot |
| 110d | Device offers and disk status during hotplug, time to first offer, longest heartbeat gap and memory use |
| 110e | Leader manifest files, elected writer and live object UIDs and versions across an older leader restart |

Stop on unexpected writes, missing evidence or a missed deadline.
Compare against the recorded [slot](../open-problems/a-release-download-can-overwrite-the-proven-slot.md)
and [trial](../open-problems/a-trial-can-miss-its-deadline-or-reboot-after-promotion.md)
failures. Preserve a reproduction for a separate fix. A known failure
will never become a passing expectation. On failure, clear the
lab target before releasing any machines held on `Manual` so a bad
build cannot spread. On every exit restore the saved policies when
reachable, stop the processes started by the drill and check for
leftovers. Report any cleanup that failed.

The tests and drill will stand alone when contributors can reproduce
the blocked follower, distinguish both mixed combinations, and check
recovery without changing production code. Record unrun cases as such
in the header. No later refactor will be needed to use these checks.
