# 110d, Move live inventory to the machine operator

Milestone 110d. Proposed and built on 2026-12-14.

> [!WARNING]
> **One release with the existing mounts. Keep the set of leaders
> fixed during the upgrade.** Older operators can grant two voting
> machines turns at once. Pause live driver edits before downgrading.
> Check pending changes and loaded modules after each machine
> returns. See [milestone 110c](110c-identify-each-machine-change.md).

## What changed

`machine-operator` now owns the live disk list, driver suggestions
and device offers. `init` still identifies the system disks, holds the
serial lines and writes a boot snapshot. It publishes a
[driver catalog](../../hardware/catalog.go) for the running kernel at
`/run/liken/hardware.gz`. Both templates already mount `/run/liken`
read-only. Booting the previous slot recreates `/run` and restores
the host watch.

The [operator](../../machine-operator/inventory.go) uses the same
PCI and USB observations for suggestions and offers. It reads the
disks independently and reports the request sizes it reads back.
When a read fails, `InventoryCurrent` becomes `Unknown` and names the
source. Each affected list keeps its last reliable values. Revision
18 of the `Machine` schema adds observation times. Writing a time
on every pass would trigger another pass, so the operator publishes
them only when something else changes.

An incomplete device walk leaves the `ResourceSlice` in place, even
on the first pass after a pod restart. The scheduler can still
allocate a stale offer. [Claim preparation](../../machine-operator/draplugin.go)
checks the device again. Only a complete walk can confirm an unplug.
A retained disk list cannot authorize a write or a storage change.
Missing storage roles protect every block device.

Two changes keep one device from interfering with other claims.

- A long `modalias` could invalidate the entire slice. Selectors now
  see the first 64 characters. Driver matching uses the full value.
- A DisplayPort CEC adapter could turn a shared GPU into one exclusive
  device. Its `-cec` offer includes only the adapter nodes and inputs
  the kernel identifies as CEC remotes. An unknown input still makes
  the GPU exclusive. A previous whole-GPU allocation stays exclusive.
  After the split, new containers using that name get only the render
  node. Running containers keep their nodes.

## Measurements on 2026-12-14

We ran the [upgrade drill](../../dev-cluster/upgrade.md) against
`2026.12.14-001` at `770ed7f4b`. The lab builds used `f562d6cd9` with
the 110d changes in progress. Each digest identifies the served
`release.yaml`.

| Build | Version | SHA-256 |
| --- | --- | --- |
| Previous release | 2026.12.14-001 | `5685c28ab9a42e279d5cd0b133bab7d342ed9f628a8afce532a193cc8f317ec7` |
| Missing mount | 2026.12.14-951 | `0f8a0225b13b074923d312f7ca71a194a0d14a5f724c9a26d7e641f2f23f3ca9` |
| First comparison | 2026.12.14-952 | `4cf9e10e603b259ce1473bfc6a8f4e9bc8b0e0bf0ebea474b4eb8937b47c7e84` |
| Corrected comparison | 2026.12.14-953 | `c9b2dd722939ff8331d05cde4a9f9580d28381bba49ed70340b681a8f8168914` |
| Operator owns live inventory | 2026.12.14-954 | `a9d6f49eb2819cb6dbb7cdae7b039da61f075c420a6cbed15cd6c2a1b238bf95` |

On UEFI and BIOS the [negative control](../../dev-cluster/recovery.md)
briefly showed a Ready container on the old template. Build `951`
logged `missing mount /drill-required` and exited. The `node-4`
heartbeat stopped while `node-5` renewed twice. Only `node-4` took
a turn.

### Before removing the host watch

The comparison builds left the host in charge and logged the
operator's proposed results. On UEFI, all six initial comparisons
in `952` failed. The emulated optical drive returned `ENXIO` for
`device/serial`. SCSI uses that error when the drive lacks the
corresponding vital product data page. The
[disk reader](../../hardware/disks.go) accepts it for `device/serial`
or `device/wwid` only after checking that the SCSI device is still
present.

In `953` we tested both images with both pod templates. We
attached a 32 MiB virtio disk, checked its names and offer, set a
256 KiB request limit, read it back, then removed the disk and
checked that the offer disappeared. We also replaced the disk
during a pod restart. The replacement operator caught up without
a reboot.

The two disk lists differed in 8 of 47 recorded comparisons on UEFI
and 9 of 46 on BIOS. In every case the operator saw the disk change
before the host report caught up. All settled lists agreed. We saw
no difference in driver suggestions, request size decisions or
staging.

On both firmware types all five machines promoted the previous
release on slot A. On UEFI the rollback check missed the promotion
log after Kubernetes replaced the pod. We confirmed promotion from
the serial consoles. On both runs we attached and removed the disk
again after rollback and saw the status and offer follow it.

### After removing the host watch

On UEFI and BIOS we repeated the disk exercise with `954` and
checked all four combinations of image and template. On `node-4` the
new image ran under the old template, promoted B, renewed its
heartbeat and returned its turn. On `node-5` the old image ran under
the new template after we replaced its `OnDelete` pod.

Revision 17 of the schema accepted `InventoryCurrent` and pruned
the three observation times. After a leader installed revision 18,
all three first appeared when attaching the disk caused a status
write.

We waited for the operator on `node-4` to exit, then replaced the
32 MiB disk with a 64 MiB disk. The new pod removed the old disk
from status and the slice and added its replacement without a reboot.
We then hid the catalog. Both the running operator and its replacement
kept updating disks and offers. The `Machine` stayed Ready with
`InventoryCurrent` set to `Unknown`. Driver suggestions and their
observation time stayed fixed. We saw a new heartbeat after restart.
Restoring the catalog advanced the time and cleared the error.

All five machines returned to A with their proven `Machine` and
`Cluster` hashes unchanged. We saw new heartbeats and repeated the
attach and remove checks on A.

### Cost on the same guest

Each QEMU guest had four virtual CPUs and 1024 MiB of RAM on disk
boots. Each run paired a fresh install of `001` on A with an upgrade
to B. We sampled `node-4` after the same disk exercise on each boot,
before replacing the old pod template. RSS covers the machine operator
process alone. Pass times cover that process since startup. The last
column counts gaps between renewals by that process while the watch
stayed connected.

We timed the first usable offer from boot until we saw the current
boot in `Machine` status, a ready operator, the extra disk in the
slice and a Ready, schedulable Node. We did not time a pod starting
with a claim.

| Firmware | Build | RSS (MiB) | Passes | Mean / longest pass (ms) | Boot to offer (s) | Longest `Lease` gap (s) |
| --- | --- | ---: | ---: | ---: | ---: | ---: |
| UEFI | 001 | 34.9 | 9 | 144 / 277 | 15.745 | 12.001 |
| UEFI | 953 | 42.4 | 10 | 101 / 330 | 15.188 | 8.032 |
| BIOS | 001 | 34.0 | 10 | 73 / 195 | 15.541 | 12.001 |
| BIOS | 953 | 42.1 | 10 | 104 / 327 | 13.409 | 11.998 |
| UEFI | 001 | 34.6 | 10 | 96 / 311 | 15.724 | 11.998 |
| UEFI | 954 | 41.1 | 8 | 127 / 350 | 13.577 | 12.000 |
| BIOS | 001 | 35.1 | 9 | 90 / 236 | 16.731 | 12.001 |
| BIOS | 954 | 41.8 | 8 | 114 / 307 | 8.363 | 11.996 |

Across the whole comparison drill, the longest observed gaps between
renewals were 23.805 seconds on UEFI and 18.246 seconds on BIOS.
Both spanned the reboot into B.

In the `954` drills the longest gaps spanned watch reconnects,
36.001 seconds on UEFI and 23.997 seconds on BIOS. We cannot tell
how many renewals the watch missed. With the watch connected, the
longest gaps spanned the reboot into B, 15.885 seconds on UEFI and
17.051 seconds on BIOS.

### What the guests did not exercise

We tested DisplayPort CEC, existing GPU allocations, partial reads
and corrupt catalogs with Go fixtures. The guests had no physical
GPU or CEC adapter.

### Disk links and final boot checks

After building `954` we fixed [disk links](../../init/disklinks.go)
on a partial disk walk. The kernel can reuse a name such as `sda`
for a replacement disk. `init` now keeps only links whose targets
it confirmed and retries before adding or redirecting a link.
The [fixtures](../../init/disklinks_test.go) passed with the race
detector. They covered a reused name with an unreadable WWID on
another disk and an iSCSI logout during a partial walk.

With the disk link fix, we repeated fresh installs and disk boots.
The UEFI and BIOS virtio guests reached Ready in 17 and 14 seconds.
The hardware guest took 20 seconds and the eMMC guest took 133.
The eMMC guest reported one card, excluded the special hardware
areas and placed all nine roles on the card.

## Original proposal

> [!WARNING]
> **Release gate. One release only with the existing mounts.**
> Prove the new operator can start with the old template before
> retiring the host watch. If a new mount proves necessary, stop.
> Ship the mount as optional with the old writer still in charge.
> Require it only in a later release after testing skipped versions,
> replacement pods, and fallback. A new template does not replace
> existing `OnDelete` pods.

A driver can bind between two walks of sysfs. Today `init/hardware.go`
can report an unclaimed device while `machine-operator/dra.go` offers
it to pods. The host also starts its disk inventory watch only when
it loads a driver catalog. A missing alias file can hide a late disk.

This part of [`liken` milestone 110](../110-refactor-the-boot-path.md)
will leave one live inventory owner on each upgraded machine.
`machine-operator` already receives kernel events and writes both
`Machine` status and the Dynamic Resource Allocation (DRA)
`ResourceSlice`. Another daemon would need another way to deliver
observations to that pod. The transfer will work independently of
changes to boot supervision, intents and system manifests.

## Compare before switching

Keep today's writers in charge throughout the comparison. First run
both paths against the same temporary sysfs and module tree. Then
run the candidate in the lab with its proposed results recorded
locally and its extra writes disabled. Compare after each burst
settles. Record the inputs when results differ so a second hotplug
cannot explain away a repeatable discrepancy.

1. At boot, `init` will publish a compact catalog by atomic rename
   under `/run/liken`, outside `facts/` and `operator/`. The existing
   read-only mount in `machine-operator/manifests/machine-operator.yaml`
   reaches it. Include a format version, running kernel release,
   ordered aliases, built-ins and shipped modules. Follow
   `hardware/unclaimed.go` for normalization and verify each path
   from `modules.dep` against the image. An absent module can be
   intentional. A failed index read or permission error cannot
   establish absence. Reject incomplete, incompatible or wrong-kernel
   catalogs. Keep PCI names optional.
2. Use the filtered listener in `machineevents.go` before the first
   read. Preserve its burst settling and process restart on reader
   loss. The replacement will subscribe and read everything again.
   Test `hardware.InventoryEvent` with physical block, bind, unbind
   and removal events and keep virtual network noise out.
3. In each refresh, read PCI devices and USB interfaces once in
   `hardware`. Feed that observation to `Catalog.Unclaimed` with the
   host's effective serial declarations. Extend it with whole USB and
   board devices for `inventoryDevices`. Preserve device names,
   attributes, delivery checks, reservations, virtualization, slice
   limits and the broader `serioInEffect` protection. A prepare call
   outside reconciliation will still check current hardware.
4. Read `/sys/block` independently. Share the discovery rules in
   `init/disks.go`, `diskids.go` and `diskpaths.go` with the pod.
   Compare real disk selection, eMMC exclusions, sizes, serials,
   stable names in order and request limits. In `reconcile.go` give
   `applyDiskSettings` and `validateStaging` the live disks. Report
   the values read back after writes. Keep the boot role assignments
   from `facts.Storage` authoritative for protection.

## When a read fails

First reproduce the lost slice with `isolatePass`, `plugInSoundCard`
and `passClients` in `machine-operator`. Publish a device, replace a
bus directory with a regular file to force a read error even as
root, then restore it empty. Only the final successful walk can
establish removal. An optional bus absent on this kernel is valid.
Check the sysfs root first so a missing mount cannot pass as a
machine without buses.

On a partial or failed bus or delivery walk, keep the last reliable
slice unchanged. Without one, wait for a complete walk before
publishing. Withdrawing offers would hide working devices during a
transient failure. Keeping them can leave a pod waiting after the
scheduler allocates from stale data. Refuse new preparation without
fresh evidence for that device, even after a pod restart. A failed
read alone will never trigger unplug handling, eviction or deletion.
After recovery, publish the complete result and handle real removals.
Preserve checks in `protection.go` at publication, preparation and
refresh of the Container Device Interface (CDI) files.

- Track errors separately for buses, delivery, disks and catalog.
  Retain the last reliable status for each affected view with the
  time of that observation. With no reliable observation, report
  unknown. On recovery replace stale values, including with a
  confirmed empty list. Record the source and error in a condition,
  emit transition events and use the existing pass retry mechanism.
- A catalog failure will affect driver suggestions alone. A disk
  failure will suspend writes and staging that require a disk match.
  Missing role facts will protect every block device. Keep unrelated
  devices available. Never use retained status to authorize an action.
- Check condition ownership and phase handling in `ownedconditions.go`
  and `phase.go`. Add the proposed `InventoryCurrent` condition to
  `reportsOnly`. Report `True` for a complete observation, `Unknown`
  for incomplete evidence, and identify the missing sources in the
  message. Retain observation times per view in optional status fields.
  Publish their schema before relying on them and raise the Machine
  CRD revision. A missing catalog must allow heartbeat `Lease`
  renewal, release promotion and return of the reboot turn. Verify
  the previous schema accepts the status before relying on new fields.
  Update the manual and generated reference with the public contract.

## Fix publication before switching owners

Keep the failed, partial and successfully empty walks as regressions
for slice loss. Verify the previous slice survives a failed first
read after a pod restart and a confirmed unplug still reaches the
API after recovery.

Reproduce the oversized modalias. Decide how selectors should see a
value beyond the API limit. Require a valid slice with the other
offers intact. Exercise the DisplayPort CEC case with and without
the adapter. Check that render sharing and display claims survive,
that only the adapter's own input follows it and that an unknown
input still gets conservative treatment. Verify existing
allocations separately. Fix each case with its regression before
comparing the two owners so they cannot agree on a broken result.

## Prove and finish the transfer

Use `fixtureModuleTree` from `init/hardware_test.go`, the cases in
`hardware/unclaimed_test.go`, `newDRAFixture` and the event tests in
`machine-operator/machineevents_test.go`. Bind and unbind a driver,
unplug a claimed USB device, attach a late disk, lose the reader during
a burst and restart the pod. Check the API objects, protected claims
and disk decisions after each change. Exercise missing and corrupt
catalogs separately. Run `make -C liken test`.

Repeat the [`liken` milestone 110a](110a-test-boot-and-upgrade-recovery.md)
mixed-release drill with the previous published release. The node
supplies the `:installed` image. Test the new host and image under
the old template, then replace an `OnDelete` pod on the old host
under the new template. Check both matched pairs and boot the
fallback slot. The older pair will still use its host watch. A new
reader without a catalog must still refresh disks and DRA. Compare
memory use, boot to first usable offer, pass duration and longest
`Lease` gap against baseline on the same guest.

Switch both live reports together and remove `watchHardware` only
after the comparisons agree, the failure tests pass and no
supported reader needs live host files. Repeat the drill with the
watch gone. Keep the boot snapshot, early console diagnostics,
report, installation, disk links and serial line ownership working
without a pod. Check that restarting the pod recovers changes made
while it was down.

If any check fails, keep the existing owners and withhold the
transfer. If the catalog costs too much memory, evaluate a read-only
module mount separately before requiring it. Ship no comparison
mode or second live publisher. The completed change will need no
persistent conversion. A fallback boot will recreate `/run` and
restore the former host and operator together.
