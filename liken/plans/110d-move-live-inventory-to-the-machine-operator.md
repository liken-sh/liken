# 110d, Move live inventory to the machine operator

Milestone 110d. Proposed on 2026-12-14. Nothing is built.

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

This part of [`liken` milestone 110](110-refactor-the-boot-path.md)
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

First reproduce [the lost slice](open-problems/an-empty-device-walk-deletes-the-resourceslice.md)
with `isolatePass`, `plugInSoundCard` and `passClients` in
`machine-operator`. Publish a device, replace a bus directory with
a regular file to force a read error even as root, then restore it
empty. Only the final successful walk can establish removal. An
optional bus absent on this kernel is valid. Check the sysfs root
first so a missing mount cannot pass as a machine without buses.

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
for [slice loss](open-problems/an-empty-device-walk-deletes-the-resourceslice.md).
Verify the previous slice survives a failed first read after a pod
restart and a confirmed unplug still reaches the API after recovery.

Reproduce the [oversized modalias](open-problems/the-modalias-attribute-is-not-cut-to-the-api-limit.md).
Decide how selectors should see a value beyond the API limit. Require
a valid slice with the other offers intact. Exercise the
[DisplayPort CEC case](open-problems/a-gpu-with-displayport-cec-publishes-whole.md)
with and without the adapter. Check that render sharing and display
claims survive, that only the adapter's own input follows it and that
an unknown input still gets conservative treatment. Verify existing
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

Repeat the [`liken` milestone 110a](completed/110a-test-boot-and-upgrade-recovery.md)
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
