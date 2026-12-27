---
name: rollback
description: "Return a machine or the fleet to a version that works: the automatic fallback after a failed first boot, and the deliberate rollback that points the Cluster at an earlier release. Use when an upgrade fails or misbehaves."
---

This skill is the guide at https://liken.sh/docs/guides/rollback/, emitted for agents. Before the first command that reaches a cluster, run `kubectl config current-context` and confirm that it names the cluster the person means. A `liken` command that takes a deployment directory reaches that directory's cluster, whatever the context is.

# Roll back

When a new version fails its first boot, the machine returns to the
previous version on its own. To move the fleet back to an earlier
version on purpose, point the Cluster at that version.

## The automatic fallback

Every machine has two boot slots, A and B. The machine runs from one
slot and writes a downloaded release into the other. An upgrade boots
the new slot once, as a trial:

* If the new kernel panics, the machine resets, and the firmware boots
  the proven slot. No `liken` software runs for this.
* The ten-minute deadline starts when `init` identifies the trial,
  before network setup. If the operator cannot prove the release in
  time, `init` rechecks the records and reboots locally. A stalled
  wifi join, a lost file watch or a k3s restart cannot extend it.
* If the trial cannot load the system image, finish switching root
  or find k3s, `init` can reset immediately when the disk records
  confirm the attempt and a different proven slot.

If the records are unreadable, a running machine waits for evidence
instead of guessing which slot to boot. A machine that cannot start
and cannot identify a safe fallback powers off. Check the serial
console. A machine without a connection cannot update its status.

After a successful fallback, the machine runs the version it ran before. Its phase
is Blocked, its `VersionConverged` condition has the reason
`RejectedLastBoot`, and
[`status.boot.systemRejection`](https://liken.sh/docs/reference/machine/#statusbootsystemrejection)
records what happened. The machine does not try the failed release
again until you point
[`spec.version`](https://liken.sh/docs/reference/cluster/#spec--version) at a
different version.

A release is never republished under the same version. To fix a bad
release, publish a release with the next serial number, add it to the
catalog, and point `spec.version` at it.

## Flux sync transfer

**Once the first machine retires its local Flux file, never boot
a release that lacks Flux sync protocol `1`.** Check the
[release document](https://liken.sh/docs/reference/release-channel/#the-release-document)
before choosing a target. The minimum rollback release is
`2026.12.15-001`. The machine operator refuses an incompatible
download. The host also checks a staged release before it arms
a trial. An older release can recreate the file and overwrite the
live sync settings.

The preparation release can resume a transfer approved by the activation
build. Keep its ID and participants in `spec.fluxSyncTransfer`.
Do not clear the request or recreate the two sync objects to repair
a stalled transfer. [Check its progress](https://liken.sh/docs/guides/troubleshoot/#a-flux-sync-transfer-stops)
first.

Discard old installation and recovery media. Build fresh media with
a compatible release and the current `cluster.yaml`, including the
approved request. A detached stick can boot before any operator
checks it. The cluster cannot verify it or ask for confirmation.

## Deliberate rollback

To move the fleet back to an earlier release, point `spec.version` at
that release:

    kubectl edit cluster

The version must still be in
[`spec.releases.catalog`](https://liken.sh/docs/reference/cluster/#specreleasescatalog),
so keep old entries in the catalog. A rollback runs like an upgrade:
each machine downloads the older release into its inactive slot,
verifies it, and reboots when it gets its reboot turn. The `default`
[`MachineDisruptionBudget`](https://liken.sh/docs/reference/machinedisruptionbudget/)
allows one machine at a time unless you raised its limit. The cluster
keeps serving during the rollback.

### The oldest release you can roll back to

The API refuses an edit that sets `spec.version` to a release older
than `2026.09.28-001`. A rollback runs `cluster-operator` with the
RBAC of the target release, and `2026.09.28-001` is the first release
whose RBAC lets `cluster-operator` create and update its
leader-election `Lease`. Only the replica that holds the `Lease`
grants reboot turns. Under an older release's RBAC, no replica could
take the `Lease`, no machine would get a reboot turn, and the rollback
would stop.

A `Cluster` that already has an older version keeps it. The API
checks the rule only when an edit changes `spec.version`.

A release from before
[`status.rebootTurns`](https://liken.sh/docs/reference/cluster/#statusrebootturns)
does not record its grants in that list. While it runs, its
`cluster-operator` writes the Cluster's status without the field, so
the list is empty. Without the list, two replicas of
`cluster-operator` can grant turns from the same budget slot. This
happens when the replica that holds the `Lease` pauses, another
replica takes the `Lease`, and the first replica resumes and writes a
grant. So more machines can reboot at once than the budget allows.
When you roll forward, a newer `machine-operator` does not act on a
grant that has no entry. The newer `cluster-operator` counts each
grant of the older release against the budgets and the leader limit.
It removes the grant when the machine is available and requests no
turn. When the machine requests a turn, `cluster-operator` adds an
entry for the grant only when the leader limit and the budgets allow
a turn, the rollout is not stalled, and `cluster-operator` has seen a
renewal of the machine's heartbeat `Lease`.

A release from before the
[`Disruption`](https://liken.sh/docs/reference/disruption/) and
[`MachineDisruptionBudget`](https://liken.sh/docs/reference/machinedisruptionbudget/)
kinds reads neither of them. Its `cluster-operator` limits the
rollout only with
[`spec.disruption.maxUnavailable`](https://liken.sh/docs/reference/cluster/#specdisruption),
and its `machine-operator` ignores `Disruption`s. So before you roll
back to such a release, set `spec.disruption.maxUnavailable` to the
limit you want. The current release ignores that field, so the edit
has no effect until the older release runs. The older release ignores
`MachineDisruptionBudget`s, so a budget with a selector has no effect
until you roll forward again. `liken request-reboot` and
`liken approve-reboot` only write `Disruption`s, so while the older
release runs, use that release's `liken` CLI to request or approve a
reboot.

### Hardware labels that an older release does not update

A release from before the
[hardware labels](https://liken.sh/docs/reference/devices/#hardware-labels), such as
`liken.sh/sound`, does not know them. After a rollback to such a
release, the labels stay on each `Node` with their last values, and
nothing changes them. If you then add hardware to a machine, its label
still says `absent`, and the operator for that hardware makes no pod
there. To remove the labels from a machine that runs the older release:

    kubectl label node <name> liken.sh/bluetooth- liken.sh/cec- \
      liken.sh/display- liken.sh/gpu- liken.sh/midi- liken.sh/sound-

A `Node` without the labels gets a pod of every device operator that you
installed, and a pod with no hardware to claim stays `Pending`. To keep
such a pod off, set only that label by hand, as in
`kubectl label node <name> --overwrite liken.sh/cec=absent`. When the
machine runs a newer release again, `liken` sets every label from the
hardware.

### Before you roll back past a spec field

A release later than `2026.10.08-002` can boot a proven manifest that
has fields it does not know. It ignores those fields, and the console
lists them, for example `the proven manifest names fields this release
does not know, and this boot leaves them out: spec.serio`. The
machine keeps its storage, network, and every other field. That
release's operator also removes conditions that only a newer release
writes, such as `SerioAttached` and `ClockSynchronized`, so an
outdated condition does not make the machine `Degraded`. You can roll
back to such a release without the steps below, unless the machine
uses one of the
[wireless settings](#before-you-roll-back-past-a-wireless-setting) that
the release does not know.

A release up to and including `2026.10.08-002` refuses a manifest
that has a field newer than the release. `spec.serio` is such a
field. When a machine that declares `spec.serio` boots such a release,
the release cannot use the proven manifest, and it falls back to the
seed manifest, the machine's manifest from install time, which the
release's image on that slot has:

* If the image has a seed manifest for the machine, the machine boots
  with it. Its storage and network can be out of date, and the boot
  records it as the new proven manifest.
* If the image has no seed manifest for the machine, the machine boots
  with an empty `Machine`.
* If the seed manifest also declares `spec.serio`, the older release
  cannot read it either, and the machine powers off. To recover it,
  you need a new install stick.

To roll such a machine back to a release up to and including
`2026.10.08-002`, remove the field first:

1. Remove `spec.serio` from the `Machine`:

       kubectl patch machine <name> --type=json \
         -p '[{"op":"remove","path":"/spec/serio"}]'

2. Wait until the `SpecConverged` condition shows that the removal is
   staged. The reason tells you what the machine waits for:
   * `RebootPending`: the machine has `rebootPolicy: Manual` and waits
     for your approval. Run `liken approve-reboot <deployment-dir>
     <name>`.
   * `AwaitingTurn`: the machine waits for a reboot turn. This happens
     under both policies.
   * With `Draining`, the machine has its turn and
     [waits to read or drain the `Node`](https://liken.sh/docs/guides/troubleshoot/#a-reboot-waits-for-the-node).
   * With `Held`, a [requester has paused the turn](https://liken.sh/docs/guides/troubleshoot/#a-machine-stays-drained-and-does-not-reboot)
     after the drain.
   * With `RebootRequested`, the operator has claimed the turn for
     the reboot.

   Then wait until the condition is `True` after that reboot. The
   serial line stays attached until the boot that applies the
   removal.
3. Point `spec.version` at the older release. The older release boots
   the staged manifest, or the proven manifest that the reboot in step
   2 promoted, and it can read both.

The older release does not know the `SerioAttached` condition, so it
leaves the condition as it was. If the condition was `False`, the
machine shows `Degraded` after the rollback. The same is true of
`ClockSynchronized` and `NodeObserved`. To clear a stale condition,
remove it from the status with
`kubectl edit machine <name> --subresource=status`.

### Before you roll back past a wireless setting

A release from before the `hidden`, `bands`, and `powerSave` fields of a
[`wireless`](https://liken.sh/docs/reference/machine/#specnetworkinterfaceswireless)
entry can take a machine off the network. What it does depends on the
setting:

* `security: wpa3-sae`: the release does not know this value, so it
  refuses the network settings of the proven manifest and brings up no
  interface at all, wired ones included.
* `hidden: true`: the release ignores the field, so the radio cannot
  find the hidden network. Wired interfaces still work.
* `bands`, `powerSave`, and `spec.network.country`: the release ignores
  them, and the machine still joins its network. The radio can then use
  every band.

A release up to and including `2026.10.08-002` refuses a manifest that
has any of the new fields, so also
[remove them first](#before-you-roll-back-past-a-spec-field).

Before you change `spec.version` to such a release:

1. Set `security: wpa-psk` on each interface that has `wpa3-sae`. It
   still joins with WPA3 where the access point offers it, and it reads
   the same passphrase file.
2. If a machine joins a hidden network, give it another path to its
   cluster, such as a wired interface, or make the access points
   broadcast the name.
3. Wait until the machine's `SpecConverged` condition is `True`. The
   change needs a reboot, so with `rebootPolicy: Manual` you approve it
   first.
