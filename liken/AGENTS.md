# Working on liken

`liken/` contains the OS programs in one Go module, along with the
scripts, manifests, and pins that build the image. `README.md`
describes the API kinds and the programs. `plans/00-design.md`
explains the boot archives, the A/B slots, the machine plane in
`init`, and how a reboot applies changes. Read the relevant numbered
plan before changing behavior.

## How it runs

An installed UEFI machine has no bootloader. `init` writes a boot
entry for each slot, and the firmware starts the kernel's EFI stub
from it directly. A BIOS machine boots through GRUB, and the install
stick boots through systemd-boot.

`init` puts a tmpfs overlay over `liken.sqfs` and copies the
deployment layer onto it before it switches root. The deployment
layer is the manifests and the cluster's identity.

`init` and `machine-operator` pass state through files. `init` writes
the facts it finds about the machine to `/run/liken`, and
`machine-operator` reads them and writes the `Machine`'s status.
For a planned reboot, `machine-operator` writes an intent after
`cluster-operator` grants the machine's `Disruption` and the node
drains. A failed release or network trial may leave no API to
request a turn. PID 1 handles that recovery locally.

The disk list and driver suggestions in `/run/liken/facts` are boot
snapshots. `machine-operator` watches kernel events and reads sysfs
for the live inventory. Use the same bus observations for driver
suggestions and the `ResourceSlice`, since a driver can bind between
reads. A failed read can leave an old list in status. Never use that
list to prepare a claim, change a disk setting or stage a storage
change. Only the storage roles that `init` assigned at boot identify
the system disks.

`init/main.go` selects the boot path. `prepare.go` applies the host
configuration once. `host.go` starts the watches and hands the
reboot queue to the supervisor. Recovery starts before network
setup. Keep lease renewal, the clock, module loading and recovery
alive across k3s exits.

`machine-operator` compares host settings with `machine.CompareHost`,
as does `init` before a live load. Only the bytes that `init` applied
can become proven. Keep a later staged edit for the operator to
compare again. The operator stages the documents before it selects
one action in `machine-operator/action.go`. A reboot applies all
staged changes. A k3s restart reserves the Cluster and registry
documents until the new k3s is ready. It installs a release only when the `Cluster`'s catalog
lists the digest of the release's `release.yaml`. It renews the
machine's heartbeat `Lease`, and `cluster-operator` marks the machine
`Lost` when the `Lease` is stale.

`cluster-operator` changes the cluster only through the Kubernetes
API. It grants each `Disruption` when the `MachineDisruptionBudget`s
allow it. Its one other connection is to the release source that
`spec.releases.source` of the `Cluster` names, such as
`releases.liken.sh`. It reads the channel there to report the newest
release, and it makes no connection while the field is empty.

## Keep Flux transfer compatible across releases

The activation build may approve an explicit request after preflight.
Preserve compatibility with the preparation release, `2026.12.15-001`,
the minimum rollback target after retirement starts.
On an ordinary fleet `init` still seeds `flux-sync.yaml` and the
elected operator compares the live pair. Use `FluxConfig.SyncObjects`
for both paths. Flux's own conditions report whether the repository
synced.

Before initial approval, compare the Nodes eligible to run the operator
with the requested Machines and check every Flux Kustomization inventory.
The preparation release lacks both list permissions. Keep those reads
out of the path that resumes an approved transfer.

A fallback to preparation must continue an already approved
transfer. The machine operator stages it only with matching approval.
A replacement needs the same request in its seed, so its installer
fills both slots. Keep `flux-sync-retired` on `machineState` and
at both slot roots. An older proven Cluster document must never
restore rendering. Clean both manifest paths while k3s is stopped
and publish `facts/fluxSyncTransfer` only after that child signals
readiness. The [preparation plan](plans/completed/110e1-prepare-the-flux-sync-transfer.md)
covers interrupted retirement and the release protocol.

Once the elected operator has adopted the two sync objects and this
boot confirms retirement, a change to Flux parameters alone needs
no staged host document or disruption. The elected operator reads
the live Cluster. Enabling or disabling Flux still needs a k3s
restart. Keep deploy keys, engine bootstrap and teardown distinct
from the two sync objects.

## Check both versions of a system pod

A follower can boot the new binary before a leader publishes the
new pod template. Kubernetes can also replace a pod on an older
machine after the template changes. Keep the local `:installed`
images and the DaemonSets’ `OnDelete` strategy.

When changing either side, compare mounts, arguments, environment,
configuration and permissions with the previous published release.
Explain how each pairing starts, keeps turns moving and completes
deferred work when versions match. Run the [upgrade drill](dev-cluster/upgrade.md)
and exercise the changed behavior in both directions.

**Stop the rollout if either pairing fails or went untested.**
Ship prerequisites first, such as a mount the binary can still do
without. Test a skipped release and the older fallback slot before
requiring it. Enforce any required intermediate release before staging.

## Design

Each component of `init` runs as a goroutine in PID 1, as root.
`init` restarts a component that returns an error or panics. It
cannot catch a fatal runtime error, such as concurrent map access or
running out of memory. That error ends PID 1, and then the kernel
panics. The project accepts this because the root filesystem is in
RAM, `init` verifies manifests before it trusts them, and a reboot
returns the machine to a known state. Run a component in a child
process if it parses untrusted network input, needs fewer privileges
than PID 1, or must be able to fail without taking down the machine.
The comment at the top of `init/components.go` explains the rule.

`machine-operator` serves the `liken.sh` DRA driver, which publishes
each machine's hardware as devices. A device's attributes record the
facts about it that no other layer can observe. An extension operator
claims a device through the standard DRA interfaces, the same ones
that work with any other DRA driver. No code in the OS reads an
operator's kinds. When an operator needs a new fact about a device,
the OS adds the fact as an attribute, and the logic of the feature
stays in the operator.

`machine-operator` also labels the `Node` with the hardware that the
machine has (`hardwarelabels.go`), because a `DaemonSet` reads labels
and never devices. A label may be `present` only when the claims of the
pods that read it can match. `liken.sh/midi` has no such claim until
`midi-operator` exists (`unclaimedLabels` in the test). A new label
needs an entry in `labelClaims` of its
test, and the manifests of that claim in the go job's `reads` in
`package.toml`.

## Finding things

- When you change a CRD's schema, raise its `liken.sh/schema-revision`
  annotation. `TestTheSeededCRDsPinTheirSchemaRevision` in `init/`
  fails when you don't. `init` applies whichever copy of a CRD has the
  higher revision. So a machine that boots an older slot does not
  replace the cluster's schema with an older one.
- The ordinary lab guests have virtio devices, which need no kernel
  module. `dev-cluster/hardware/README.md` describes a lab guest that
  does load its storage and network modules.
- The scripts in `licensing/` write each release's `LICENSES.md` from
  `licensing/NOTICES.md`. `licensing/sources.sh` copies the source of
  each copyleft component to the release channel.
