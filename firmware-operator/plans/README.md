# Plans

This directory holds the design documents of `firmware-operator`, the
add-on that loads and updates the firmware of the devices on `liken`
machines. Root [plan 81](../../plans/completed/81-firmware.md) records which
component owns each kind of firmware.

Follow the example of the OS plans in `liken/plans/`. Describe the
problem, the design you chose, and the alternatives you considered.
Distinguish what you measured from what you learned by reading
the source or documentation. Say where you took each measurement.

Follow the [repository instructions](../../plans/README.md) to
number and close plans. Move a plan to `completed/` in the commit
that implements it. Date the header and record any lab results.
List pending drills in the header and close the plan without
waiting for them. If you implement part of the plan, close that
part and describe the rest in a plan or an open problem.

## The component

A single `Deployment` in `liken-system` watches every machine in
the cluster. Like `cluster-operator`, it uses the leader election
procedure in root plan 80.

The operator creates short-lived pods on the machine that has the
device. An upload pod claims the device it writes to. A scan pod
(plan 03) runs with elevated privileges and no device claim because
fwupd needs to read from many devices. Scanning is read-only.

Install `firmware-operator` separately from the OS by following its
manual. In CI it builds alongside the other hardware operators.
Its `package.toml` declares dependencies on `kubernetes`, `notices`,
and `trust`, and uses `firmware` as the documentation prefix.

The operator and the scan pods use `trust` to read a
`FirmwareCatalog` over HTTPS. To verify the Kubernetes API server,
the operator uses the CA from its `ServiceAccount`.

## The plans

| Plan | Status |
|---|---|
| [01](completed/01-uploads.md) | Built: the `Firmware` resource and its `upload` action, which writes firmware into a device each time the device appears |
| [02](rejected/02-updates.md) | Replaced by plans 03, 04, and 05 before it was built |
| [03](completed/03-discovery.md) | Built: the `FirmwareCatalog` resource, the scan pod that runs fwupd on each machine, and a discovered `Firmware` for each catalog component with the releases a catalog offers for it |
| [04](completed/04-approval.md) | Built: `spec.update.version` and `spec.update.cabinet`, a person's approval of one release pinned to its cabinet, with the `Approved` condition and the count of pending machines |
| [05](completed/05-rehearsal.md) | Built: a rehearsal of each approved install against a copy of the machine's firmware variables, with the `Rehearsed` condition |
| [06](completed/06-applying-a-database-update.md) | Built: the write of a Secure Boot database update inside a reboot turn that the OS grants and holds, with the `Applied` condition |
| [07](completed/07-rehearsing-a-capsule.md) | Built: the rehearsal of a capsule against copies of the firmware tables and of the ESP of the next boot |
| [08](completed/08-applying-a-capsule.md) | Built: the write of a capsule inside a turn, with the one-shot boot that the OS hands over, drilled on the `lab` fleet |
| [09](09-cleaning-up-after-a-capsule.md) | Proposed: the record of the firmware's own result for a capsule, and the removal of fwupd's boot entry and updater after it |
