# Test an upgrade across two releases

A follower can boot a new OS while every leader still publishes the
old pod template. Conversely, Kubernetes can recreate a pod on an
old machine after a leader updates that template. Test both windows
before rolling out a change to boot or a system pod.

> [!WARNING]
> **Stop if either combination fails or goes unobserved.** A single
> machine can publish its own template and hide the bug. Run the
> [negative control](recovery.md#prove-the-drill-detects-an-incompatible-operator)
> first. Run the compatible build and [recovery cases](recovery.md)
> on fresh disks under UEFI and BIOS. A successful upgrade alone
> leaves recovery untested.

## Prepare a disposable lab

Run in Bash from `liken/` in your own worktree. Follow the
[drill skill](../../.agents/skills/dev-cluster-drills/SKILL.md)
to check that the lab is free before starting. Use Linux with KVM,
the usual lab build tools, kubectl, jq, curl, GNU coreutils,
unsquashfs, inotifywait, setsid and pidwait. Keep logs private.
Captured objects and disk images can include deployment data.

Run `make test`, `make smoke-uefi`, `make smoke-bios` and
`make smoke-hardware` separately. Save each result before the next
smoke replaces the disks. Choose the previous published release as
`old`. Change the example serial for every different candidate.
Run `make release` only once per build. For a fault or the negative
control, substitute the release command in [recovery.md](recovery.md).

```bash
export logs old new firmware
logs=$(mktemp -d /tmp/liken-upgrade.XXXXXXXX)
old=2026.12.13-001
new=$(date +%Y.%m.%d)-901
firmware=uefi
git rev-parse HEAD >"$logs/commit"
printf '%s\n' "$old" "$new" "$firmware" >"$logs/inputs"
make kubeconfig dev-cluster/image/deployment.cpio
timeout 900 cli/dist/liken fetch https://releases.liken.sh "$old" releases/dist
timeout 3000 make release VERSION="$new" >"$logs/release.log" 2>&1
```

Record the release tag's commit too. Both version directories must
remain under `releases/dist/`. To repeat a build in another run,
keep those directories, choose a new `logs` and record the inputs
again. Set `firmware=bios` for GRUB. Confirm the previous QEMUs
have exited and the disks belong to this disposable run before
clearing them. This deletes all five guests.

```bash
make -C dev-cluster clean
timeout -k 7m 105m dev-cluster/fleet.sh >"$logs/drill.log" 2>&1
```

For a recovery case use the interactive command in
[recovery.md](recovery.md) instead of the second line. The shell
opens after `upgrade.sh baseline`. Run the case there and exit that
shell for cleanup. It expires in 75 minutes.
Export the same variables in any second terminal.

## What the drill checks

`fleet.sh` uses the older toolkit, kernel and modules with the lab's
deployment layer. It installs the founding leader first. Each console
log includes QEMU's memory and CPU arguments. `guests.sh` owns a
bounded process group for each guest, server and recorder.

| Step | Required evidence |
| --- | --- |
| Baseline | Five Ready Machines on A. Each operator logs the first proven release. Save reboot policies and hold every machine except `node-4` on Manual. |
| Target | No outstanding disruptions, grants or turns. Compare both served release documents with the local files and submit their SHA-256 digests and the new target together. |
| First follower | `node-4` runs the candidate with the old template. Check its startup version, promotion on B, heartbeat and return of its turn. |
| First leader | Release `node-2`. Require the template to advance and the steward to replace the stale pod on `node-4`. Pending work must finish unaided. |
| Second follower | Delete the held `node-5` operator pod once. Check the replacement UID, old binary, new template, renewed Lease and unchanged boot time. |
| Finish | Release the others. Require five Ready Machines on B, the new images and templates, renewed heartbeats and no outstanding turn. |

For a change to a system pod, export `exercise` as the absolute path
of an executable before starting. It receives `node-4 new-image`,
`node-4 refreshed` and `node-5 new-template` in turn. Save the results
in `$logs`. Exit nonzero on failure. Test the changed operation itself,
including completion after a deferral. Without this hook the drill
checks the machine operator's normal upgrade behavior only.

For the Flux preparation release, use the [Flux drill](flux.md).
It keeps a Git workload running through both upgrade windows, then
checks drift reporting and recovery from a refused finalizer patch.
Use the [activation drill](flux-activation.md) to hand the same live objects to the elected operator.

For each other changed pod capture the template annotation, UID,
startup version, configuration and runtime image ID on each relevant
node. Compare the image ID with the manifest or config digest from
that build's OCI archive as `image_ids` does in `upgrade.sh`. For the
movable cluster operator record the pod's node and the holder of
`lease/liken-cluster-operator` in `liken-system`. Match the holder to
the pod and verify it grants the next turn. Repeat if placement
missed the combination under test.

## Read the evidence and clean up

`record.sh` lists and watches Machines, Clusters, system pods,
DaemonSets and Leases before the first policy change. Each JSONL
entry has `at`, `type` and `object`. After an API disconnect, expect a
fresh list. Check `record.log` for gaps. Compare `catalog` with the
target sent to the API, the `*.ids` with the pod snapshots and the boot times,
slots and versions with the serial logs. A proven release is the
one the operator recorded on disk as the fallback for future boots.
The `:installed` tag alone tells you nothing about its version.

Save `promotion.log` from the first follower before releasing the
first leader. The steward can replace the pod that promoted a
release. Its replacement logs its own startup and may have no
promotion line. For the [rollback](recovery.md#roll-the-fleet-back-deliberately),
keep each guest's serial log through the return to A.

Save the [milestone measurements](../plans/completed/110a-test-boot-and-upgrade-recovery.md#what-will-count-as-done)
before and after each change. Record unavailable measurements and why.
Stop on a missing observation, an unexpected write or a deadline.
Preserve the logs and the reproduction separately from the fix.

`fleet.sh` clears the target before restoring policies. A held machine
must acknowledge the withdrawal first. If the API is unavailable,
leave the fleet offline and report the failed cleanup. With the same
environment and a reachable lab, use `dev-cluster/upgrade.sh restore`
to retry. Stop any remaining owned group with
`dev-cluster/guests.sh stop NAME`. Check the ports, processes and
registry in the drill skill after every run.
