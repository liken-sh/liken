---
name: troubleshoot
description: "Diagnose a liken machine from its phase, conditions and status fields. Use when a machine is Lost, Blocked, crashed, on the old version, waits for a reboot turn, reports ClockSynchronized False, Draining, NodeObserved False or InventoryCurrent Unknown, does not finish a k3s restart, stays drained without a reboot, refuses a disk, cannot join its wifi network, or would run another Cluster document at its next boot. Also use when a pod with a device claim cannot start, Flux reports drift, or Flux removal or transfer stops."
---

This skill is the guide at https://liken.sh/docs/guides/troubleshoot/, emitted for agents. Before the first command that reaches a cluster, run `kubectl config current-context` and confirm that it names the cluster the person means. A `liken` command that takes a deployment directory reaches that directory's cluster, whatever the context is.

# Troubleshoot

A `liken` machine reports its problems in the Machine resource. Read
the phase first, then any conditions that are `False` or `Unknown`,
then the status fields that their messages name.

    kubectl get machines
    kubectl describe machine <name>

A machine can show `Ready` while an informational condition such as
`NodeObserved` is `False`. `Blocked` means the machine
refuses to apply a change, and waiting does not fix it. `Lost` means
the machine stopped sending its heartbeat. Each section below starts
from a symptom.

## The machine stays at the stick menu

The menu has no timeout, so the machine waits there until you select
an entry.

If the machine returned to the menu after an installation, the stick
is still connected and is first in the boot order. Power the machine
off, remove the stick, and power it on again. It then boots from its
own disk.

## The installation refuses a disk

Check that each disk named in `spec.storage` is present, writable
and large enough for its roles. If the console reports a conflicting
partition label on another disk, inspect that disk before proceeding.
Use the hardware report to check disk names and sizes. Correct the
machine manifest and rebuild the stick if the layout is wrong.

## The installation fails and stops

If the selected machine name disagrees with `metadata.name`, check
the filename and the name inside the manifest. They must match.
Correct the manifest and rebuild the stick.

If the menu has two entries per machine, an older toolkit built the
stick. The current installer refuses the old `install as <name>`
entry before changing disks. Rebuild the stick with the matching
toolkit or use the old `wipe and reinstall as <name>` entry only if
you can erase every disk in the machine's `spec.storage`.

A failed installation prints its error, lists the machine's disks
and leaves the error on the console. Some disks may already have
been wiped. Inspect them with rescue media if you need data from
them. [Trying again](https://liken.sh/docs/guides/install/#to-reinstall-a-machine-that-liken-installed)
wipes every disk in the layout, even after a power loss.

If the error says that a disk needs a driver that the installer does
not have, run the hardware report. It names the driver and leaves
that disk out of the layout it proposes.
[Install a cluster](https://liken.sh/docs/guides/install/#first-run-the-hardware-report)
describes the report.

## An installed machine stops at an unrecognized filesystem

If the console reports a missing partition, check that the right
disk is attached and that its partition table still names each
storage role. If `init` leaves a partition intact for recovery, it
found the partition but could not recognize its filesystem.

An installed machine can grow an existing partition. It refuses to
create a missing partition or format an unrecognized filesystem.
The operator rejects adding a role that had no partition assigned
on this boot, even if an attached disk has its old label.
Use rescue media to inspect the disk and recover your data.
[Reinstalling](https://liken.sh/docs/guides/install/#to-reinstall-a-machine-that-liken-installed)
erases every disk in `spec.storage`.

After a machine retires its local Flux sync file, keep `machineState`,
`systemA` and `systemB` in `spec.storage`, even if you disable Flux.
Each boot checks the retirement records on all three partitions. If
`SpecConverged` reports `StagingRejected` after you remove one of
these roles, restore it in the Machine spec. You can still grow the
partitions.

## A machine does not join the cluster

Install the first leader first. A follower that boots before any
leader is running waits until one is.

If the console reports a wait for declared disks, check which
`Machine` manifest the boot selected. A state disk that attaches
during the wait can supply the previous installation's configuration.
On an ordinary boot, the initial manifest cannot overwrite an
existing `proven.yaml`. An install wipes the declared disks and
uses the manifest selected on the stick.

A network port in the manifest with no cable delays each boot, because
the machine waits up to 30 seconds for that port. Remove the port from
the manifest, or connect the cable.

If the machine still does not appear in `kubectl get machines`,
watch its console. Each step of the boot prints there, and a boot
that fails leaves its reason on the screen.

## A follower waits for the time or reports ClockSynchronized False

After network setup, a follower gives its time sources up to 90
seconds to answer. If wifi joins during that wait, the follower can
use the new connection. The first valid reply ends the wait. Before
it starts k3s, `init` can set the clock in one jump if it is off by
128 ms or more. If no source answers in time, the follower starts
k3s on its hardware clock.

Check the console for `liken: time:` messages. If no source answers,
check that the follower can reach a leader on UDP port 123. A leader
with upstream time sources must hear from one before it can serve
time. Check the leader's `status.time` with
`kubectl describe machine <name>`.

Once k3s starts, `init` corrects the clock gradually, even across a
restart of k3s. Graph [the clock offset](https://liken.sh/docs/reference/metrics/#the-clock).
If the offset is moving toward zero, allow about 33 minutes per
second of error. The condition can stay false for a few more minutes
while the machine confirms the improvement.

If the clock is years behind, k3s can reject the cluster certificate
as not yet valid. A gradual correction would take too long. Restore
access to a working time source first, then reboot the affected
follower so it can set its clock before it starts k3s.

`init` saves the time to the hardware clock after a successful jump
or once it measures an error within 128 ms. At clean shutdown it
saves the time again only if the latest measurement is still fresh
and the clock is within that limit.

## A machine reverts a network change

When a staged `Machine` changes `spec.network`, the machine keeps
its last working manifest and tries the new one once. The ten-minute
deadline starts before network setup, so time spent waiting for wifi
and the clock counts. If the machine cannot confirm the change in
time, it rejects the edit and reboots using the previous manifest.
A power loss during the trial also returns the machine to the
previous manifest on the next boot.

The machine operator reads the `Node` directly from the API. It checks
that the kubelet reported the current kernel boot ID and that the
running manifest matches the staged hash before it saves the change.
While it waits, `SpecConverged` can show `Proving`. An API outage
can cause a fallback even when the network settings are correct.

Check the interface names, cabling and API availability before
changing `spec.network` again. For a wireless interface, also check
that an access point uses the `bands` and the `security` of the edit.
If the machine cannot reach the API, check its console. After it
returns, look for `RejectedLastBoot` in the output of
`kubectl describe machine <name>`.

## A radio does not join its network

`kubectl describe machine <name>` shows the `WirelessJoined` condition,
with the reason that each radio has not joined. If the radio is the
machine's only path to the cluster, read the same message on the
console.

When the message says that no access point answered, the access point is
off or out of range, or the radio ignores it because of the manifest.
When the manifest limits the radio, the message also names the limit,
such as `The manifest allows only 5GHz and requires WPA3`. Compare it
with the access point's settings:

* `bands` must list a band that the access point uses near the machine.
* `security: wpa3-sae` needs an access point that offers WPA3. Use
  `wpa-psk` for one that offers only WPA2.

The message does not name these two causes, so check them too:

* A network that does not broadcast its name needs `hidden: true`.
* An access point can use a channel that the machine's country rules do
  not allow. Set `spec.network.country`.

A radio that joined before can stop for the same reasons, for example
when an access point's 5 GHz radio is turned off. The supplicant keeps
trying, and the machine joins again when an access point that the
manifest allows returns. If the machine cannot reach its cluster until
then, connect a cable, or turn the band or WPA3 on again, and then edit
the manifest. [Add machines](https://liken.sh/docs/guides/add-nodes/#a-machine-on-a-wireless-network)
describes each field.

If the message says that the access point refused the passphrase,
correct the passphrase file in your identity directory and
[build the install stick again](https://liken.sh/docs/guides/add-nodes/#3-rebuild-the-install-stick),
because the running machine cannot change its passphrase.

## A DHCP lease expires

The machine first asks the server that issued the lease to renew it.
If the server does not answer, the machine broadcasts a request to
any server on the link. Check `status.network.interfaces` for the
address, gateway, nameservers and lease expiry on each port.

When the lease expires or the server rejects it, the machine removes
the leased address, route and nameservers and tries to get a new
lease locally. If it loses its last address, it stops k3s until it
has an address again. Check the console and the DHCP server if the
machine shows `Lost`. The API can only show the last status the
machine sent.

When the node address changes, the machine rewrites the k3s settings
and restarts k3s. If `spec.network.nodeCIDR` on the `Cluster` selects
the same address on the same port, changes on another port leave k3s
running. Without a matching address, k3s chooses its own node address
at startup, so a changed lease address triggers a restart.

## A machine shows Lost

`cluster-operator` marks a machine `Lost` when the machine's
heartbeat lease in `liken-system` has not changed for 40 seconds.
A granted machine can be silent while it reboots. It shows
`Updating` until ten minutes after the grant. If its heartbeat is
still stale then, it shows `Lost` and the rollout stalls.
`cluster-operator` times this on its own clock, so a wrong clock on
the machine does not cause `Lost`, and the `MachineLost` event gives
the time of the last heartbeat on that clock. Either the machine is
powered off, or it cannot reach the cluster. When the machine comes
back, it writes its own phase again.

If the machine is running and `Lost`, check its network path to the
leaders. Also check whether `liken-machine-operator` restarted on that
node. The operator stops its heartbeat and exits when its reconcile
loop has been busy for 60 seconds, and the kubelet then starts it
again.

A `Lost` machine counts against every
[`MachineDisruptionBudget`](https://liken.sh/docs/reference/machinedisruptionbudget/)
that selects it, so it can stop other machines from taking their
reboot turns. If the machine will not come back, remove it as in
[Remove machines](https://liken.sh/docs/guides/remove-nodes/#a-machine-that-is-already-gone).

## A machine shows Blocked

The machine refuses to stage a change. While it reboots or restarts
k3s for another change, it shows `Updating`, and it shows `Blocked`
again after that. The condition that is `False` gives the reason:

* `StagingRejected`: the spec asks for something the machine cannot
  do. A common case is a reinstallation with a different layout, after
  which the spec gives a storage role a smaller size than its
  partition on the disk. The
  condition's message gives the sizes.
  [Install a cluster](https://liken.sh/docs/guides/install/#to-reinstall-a-machine-that-liken-installed)
  gives the order of the fixes.
* `RejectedLastBoot`: the machine booted the change once, and the
  boot failed. See the next section.
* `DigestMismatch`: the `release.yaml` that the machine downloaded
  does not match the `digest` of its entry in the catalog. A second
  download gets the same bytes, so the machine stays on its release
  until you correct the entry. Compute the digest again as
  [Upgrade the fleet](https://liken.sh/docs/guides/upgrade/#1-find-the-release)
  shows.
* `DeploymentLayerInvalid` means the machine could not verify its
  local deployment layer. Check both slots. Repair the layer or
  reinstall the machine. After repair, restart the machine operator
  pod to retry the same target.
* `ReturnFailed` means the machine tried to reboot to its proven slot
  and came back on the other one. The operator stops trying. Check
  the boot order and select the proven slot in the boot menu.
* `SlotMismatch` means the proven slot reports a different version
  from its record. Check the slot contents before upgrading.
* Any other reason: the condition's message says what to change,
  such as the spec, the catalog, or a credentials `Secret`.

## A machine returned to the old version

The machine booted the new version once, the boot failed, and the
machine went back to the slot that it had booted successfully before.
Its conditions show `RejectedLastBoot`, and
[`status.boot.systemRejection`](https://liken.sh/docs/reference/machine/#statusbootsystemrejection)
records what happened. The machine does not boot that version again
until [`spec.version`](https://liken.sh/docs/reference/cluster/#spec--version)
points at a different release. [Roll back](https://liken.sh/docs/guides/rollback/)
describes the fallback and how to fix it.

## The fleet stays on the old version

`kubectl get machines` shows each machine's version in the LIKEN
column. For a machine that did not change version, read its
conditions:

* `RebootPending`: the machine's `rebootPolicy` is `Manual`, which is
  the default, and the machine waits for you to approve the reboot.
  Read what it waits for, then approve the reboot with
  [`liken approve-reboot`](https://liken.sh/docs/reference/cli/#liken-approve-reboot).
* `AwaitingTurn`: the machine waits for a reboot turn.
  [A machine waits for its reboot turn](#a-machine-waits-for-its-reboot-turn)
  shows how to find what it waits for.
* If the reason is `Draining`, the machine has its turn.
  [A reboot waits for the Node](#a-reboot-waits-for-the-node)
  shows how to check whether the drain can proceed.
* `Downloading`: the machine is still downloading or verifying the
  release. While it downloads, the machine takes no reboot turn for
  any other change, so the other changes and the release share one
  reboot.
* `DownloadRetrying`: a download failed, and the machine retries it
  on its own. The phase is still `Downloading`. A download that
  receives no bytes for one minute stops and retries. The first retry
  waits 10 seconds, and each later one waits twice as long, up to 2
  minutes. When the target release changes, the new download starts
  at once. The message gives the reason for the last failure and the
  time of the next retry. Unlike `Downloading`, this reason does not
  hold back a reboot turn, so the machine's other changes can still
  reboot.
* `StagingFailed`: the machine could not write or remove a staged
  record, and the message gives the error. When the target release
  changes while another release is staged, the machine downloads the
  new release only after it removes the old record.
* `AwaitingPodRefresh`: the machine runs the new release, and its
  `liken-machine-operator` pod still runs the old template.
  `cluster-operator` deletes that pod after a leader boots the
  release, and the DaemonSet creates it again from the new template.

If the Cluster's `Progressing` condition is `False` with the reason
`RolloutStalled`, a machine that was granted a reboot turn has not
come back within 10 minutes. The cluster grants no more turns until
that machine is back or removed, so the rest of the fleet stays as it
is. A k3s restart that does not finish stalls the rollout the same
way, as [A k3s restart does not finish](#a-k3s-restart-does-not-finish)
describes.

## A machine waits for a change

If a condition reports `RequestsUnavailable`, check that the
machine operator can list and watch `Disruption` objects. A missing
API or a denied read can hide a hold. The machine keeps its cordon
and waits until it can read the requests again.

`LoadRetrying` means some drivers or serial attachments failed.
Check `status.modules` and `status.serio` on the Machine. The host
retries the missing additions. An incomplete load leaves the previous
manifest proven and releases any finished turn.

`HostBusy` means the host is finishing an earlier action. For a k3s
restart, check `K3sRestartSettled`. The operator leaves later edits in
the API until the replacement k3s reports readiness. If the inputs
changed during a drain, `InputsChanged` means the operator will read
them again before it acts.

If a driver load or a k3s restart stalls while the operator can
still reach the API, you can request a reboot. Approving that reboot
also approves the files already staged on this machine. The operator
checks those files and leaves them in place for the reboot. Edits
that arrived in the API during the stall can still be waiting when
the machine returns.

## A machine waits for its reboot turn

A machine that reports `AwaitingTurn` has a request that the cluster
has not granted yet.
[The reboot turn](https://liken.sh/docs/concepts/how-liken-works/#the-reboot-turn)
explains the requests and the budgets. Start with the requests:

    kubectl get disruptions -o wide

The wide listing adds the COMPLETE and REASON columns. Read the
request of the machine:

* APPROVED is `False`: the machine's `rebootPolicy` is `Manual`, and
  the request waits for your approval. Run
  [`liken approve-reboot`](https://liken.sh/docs/reference/cli/#liken-approve-reboot).
* APPROVED is `True` and GRANTED is `False`: the request waits for a
  turn. The message of the `Granted` condition gives the cause:

      kubectl describe disruption <request>

  The cause can be a budget that has no room, with the machines that
  fill it, another leader that is out of service, a release that is
  still downloading, a stalled rollout, or a machine whose heartbeat
  lease `cluster-operator` has not seen renewed in the first 40
  seconds after it starts. When the machine itself is out of
  service, the message gives its phase, such as `Lost` or `Degraded`,
  and the request waits until the machine is back. A message that
  says the request waits for the next `cluster-operator` pass clears
  within seconds.

When a budget has no room, read the budgets:

    kubectl get mdb

The OUT column counts the selected machines that are out of service,
and ALLOWED is how many more can go out of service. The
`DisruptionAllowed` condition of a full budget is `False` with the
reason `BudgetFull`, and its message lists the machines that fill it:

    kubectl describe mdb <name>

A machine counts against a budget while it holds a reboot turn, and
also while it is `Lost`, `Degraded`, or unavailable for any other
reason. Bring that machine back, or remove it as in
[Remove machines](https://liken.sh/docs/guides/remove-nodes/#a-machine-that-is-already-gone).
To allow more machines out of service at the same time, raise the
budget's `spec.maxUnavailable`.

The Cluster's
[`status.rebootTurns`](https://liken.sh/docs/reference/cluster/#statusrebootturns)
lists each machine that holds a reboot turn, with the requests that
the turn covers. Each entry counts against the budgets.
`machine-operator` drains and reboots its machine only while the
machine has both an entry and the `RebootApproved` condition.
`cluster-operator` writes the entry first and the condition second,
so for a moment a machine can have an entry and no condition.

`TurnClaimed` means the machine has reserved the turn and still has
checks to make before asking the host to act. If a departing leader
needs a cleanup turn, `RebootTurnDeferred` can briefly appear on
another leader. It prevents a delayed grant from the previous
cluster operator from taking effect. Check `NodeCurrent` on the
departing leader and [finish its demotion](https://liken.sh/docs/guides/remove-nodes/).

`cluster-operator` removes an entry when the `Machine` no longer
exists. It also removes an entry when the machine has no
`RebootApproved` condition, the `Machine` has changed since the entry
was written, and either the entry lists no request or the machine is
available and none of the entry's requests is still open. So a
machine that goes down during its turn keeps an entry that lists a
request until the machine comes back.

When the machine comes back with a request still open, it asks for a
turn again. `cluster-operator` grants it again in the same entry when
the leader limit and the `MachineDisruptionBudget`s allow it. When
they do not, `cluster-operator` removes the entry, and the request's
`Granted` condition says which limit the machine waits for. A later
pass of `cluster-operator` gives the machine a turn in a new entry.
While the rollout is stalled, or before `cluster-operator` has seen a
renewal of the machine's heartbeat `Lease`, the machine keeps its
entry and waits.

If the `Progressing` message says that reboot turns wait for a Cluster
schema that stores `status.rebootTurns`, the API server is serving the
Cluster CRD of an older release and drops that field from each write.
This happens briefly after the first leader boots a new release, and
while a leader on an older release restarts k3s. `cluster-operator`
grants no turn until the newer CRD is back. Each leader applies it
again when it boots the newer release.

## A reboot waits for the Node

When a machine has its turn but still reports `Draining`, read the
message on the condition for the change, such as `VersionConverged`
for an upgrade or `RebootRequestHonored` for a reboot you requested.
It says how many pods remain or what prevents the drain.

    kubectl describe machine <name>
    kubectl get node <name>

Check `NodeObserved` on the `Machine` to see whether
`machine-operator` could read the `Node` on the last pass that
reported status.

* `False` with `NodeNotFound` means the `Node` was absent from the
  watch or the API server returned a 404. The operator watches for
  the `Node` to appear again.
* `False` with `NodeReadFailed` means the read failed for another
  reason. The message gives the error. The operator retries after
  a timeout or server error.
* `True` with `NodeRead` means the read succeeded. The operator checks
  the turn again on each pass and can resume the drain if the
  machine still has its turn.

On a pass that cannot read the `Node`, the operator leaves any
cordon in place, evicts no pods and keeps the reboot pending. An existing
[hold](#a-machine-stays-drained-and-does-not-reboot) stays in effect.
No new request gets `Held` set to `True`.

`NodeObserved` records the current `Machine` generation even when
the read fails. In that case, `NodeHealthy`, `NodeCurrent`,
`NodeLabelsApplied`, and `NodeTaintsApplied` still describe the last
successful read. Each keeps its own `observedGeneration`. A matching
generation alone cannot tell you whether the read succeeded, because
several passes can run between edits to the spec.

Changes to `NodeObserved` produce `Normal` events. The condition
alone changes neither `Ready` nor the phase. A machine with a reboot
waiting on the drain shows `Updating` and still counts against its
budgets.

## A k3s restart does not finish

`init` applies a change to a cluster feature or to the registry
credentials by restarting k3s. The restart's turn ends only after the
new k3s sends `READY=1`
([The reboot turn](https://liken.sh/docs/concepts/how-liken-works/#the-reboot-turn)
explains why). The `K3sRestartSettled` condition reports the state of
the last restart:

    kubectl get machine <name> -o jsonpath='{.status.conditions[?(@.type=="K3sRestartSettled")]}{"\n"}'

* `WaitingForK3s`: `init` started the new k3s, and k3s has not sent
  `READY=1`. The phase is `Updating`. The machine's k3s log shows
  why k3s does not become ready, as
  [Reading logs](#reading-logs) shows. Until `READY=1`, the machine's
  status still names the documents of the previous run, and the
  staged credentials stay staged.
* `K3sDidNotStop`: the old k3s did not exit 30 seconds after
  `SIGKILL`, and the message gives its pid. A process in
  uninterruptible sleep, such as on hung storage, does not end on
  `SIGKILL`. `init` waits for it to exit, and starts the new k3s only
  after that, because two k3s processes would share one data
  directory. While it waits, `init` ignores restart intents, and it
  still reboots when `machine-operator` asks. The phase is `Updating`.
* `IntentNotDeleted`: `init` could not delete a restart intent file,
  and the message gives the error. `init` acts on each intent once, so
  the restart is not affected, and the phase does not change. The next
  delete that succeeds clears the reason, and so does the next boot.

While a restart waits, the machine keeps its turn. After 10 minutes, the Cluster's
`Progressing` condition is `False` with the reason `RolloutStalled`,
and `cluster-operator` grants no other turn, so the rest of the fleet
stays as it is. `init` does not roll back on its own. Reboot the
machine with
[`liken request-reboot`](https://liken.sh/docs/reference/cli/#liken-request-reboot).
The request joins the turn that the machine holds. If the machine
cannot reach the API server, reset it from its console or its power
button.

The boot after a restart that never became ready rejects the staged
`Cluster` document, because the restart marked it attempted, and
the k3s that ran under it never sent `READY=1`, so the document was
never promoted. The boot runs the proven copy, which is the
document from before the restart, and
`status.boot.clusterRejection` names the staged document:

    kubectl get machine <name> -o jsonpath='{.status.boot.clusterRejection}{"\n"}'

If `ClusterConverged` reports `RejectedLastBoot`, change the `Cluster`
to correct the problem. The machine stages the changed document.
Staged registry credentials have no such trial, so the boot applies
them.

If the only change was an approved [Flux sync transfer](#a-flux-sync-transfer-stops),
leave the request in place. A power cut can interrupt the restart
before the machine records success. On the previous proven document
the machine checks the approval and both slots again, then requests
a turn to retry the same transfer. Other rejected edits still need
a correction.

## A machine stays drained and does not reboot

A request with `spec.hold` pauses its machine's reboot turn after the
drain, until the component that created the request removes the hold.
Once the HELD column reads `True`, changing the reboot policy or
withdrawing approval leaves the hold and cordon in place. Check the
request with

    kubectl get disruptions

The `Held` condition's message gives the component that the machine
waits for, and the condition's time is when the hold began:

    kubectl describe disruption <request>

The component's own resource says why its work has not finished. For
`firmware-operator`, that is the `Firmware` that the request refers
to. While the machine is held, it counts against its budgets, so the
other machines' reboot turns wait too. To reboot without waiting for
the component, remove the hold:

    kubectl patch disruption <request> --type=json -p '[{"op":"remove","path":"/spec/hold"}]'

`Held` turns `False` with the reason `Released`. The reboot
still [waits for the Node](#a-reboot-waits-for-the-node) if
`machine-operator` cannot read it.

## A reboot did not keep a component's BootNext

A component that sets `spec.keepBootNext` on its request, such as
`firmware-operator` for a UEFI capsule, expects the reboot to boot its
own entry once. When its resource reports that the update did not run,
check whether `init` kept `BootNext` for the reboot:

    kubectl get machine <machine> -o jsonpath='{.status.firmware.bootOrderKept}'

`init` keeps `BootNext` only when this reads `true`. Each reboot puts
the slot that the machine last booted successfully first in
`BootOrder`. `false` means that slot was not first at power-on, so
either the firmware did not keep the order through the reset, or
someone changed it in the firmware's menu. `init` then cannot tell
which entry boots after the component's boot, so it does not keep
`BootNext`. An empty value means the machine has not yet booted a
release successfully: upgrade it once, and the next boot sets the
value. The machine's console log gives the request and the reason in
a line that starts with
`liken: system: init does not leave BootNext as the Disruption`.

## A machine crashed

A kernel crash record survives the reboot. The next boot reads the
crash from the machine's crash journal and reports it in the Machine's
[`status.lastCrash`](https://liken.sh/docs/reference/machine/#statuslastcrash), with
the log lines that the kernel wrote as it failed:

    kubectl get machine <name> -o jsonpath='{.status.lastCrash}' | jq

## A module parameter did not take

Read the parameter values that the kernel reports for the module:

    kubectl get machine <name> -o jsonpath='{.status.modules}' | jq

Each declared parameter that the kernel exposes as a readable file
appears under the module's `parameters`, with the value written the
way the kernel writes it. A parameter that is missing there usually
has a wrong name. The kernel still loads the module, and logs
`unknown parameter ... ignored` once, in the machine's log at the
time of the load. If that line is in the log, check the parameter's
spelling against the driver's documentation and correct the spec. If
the line is not in the log, the name is right, and the driver
registers the parameter with no readable file. The kernel still
applied the value when the module loaded.

If the parameter's name is right but the `ModuleParametersApplied`
condition is `False`, the condition's message gives the cause:

* The module is built into the kernel, so it is never loaded and the
  parameter must be set another way.
* Something loaded the module before the declared modules ran, so it
  did not load with your parameters. The message names what loaded it
  first.

## The hardware inventory looks out of date

Check `InventoryCurrent` on the `Machine`. This condition reports
whether the machine operator could read the hardware. By itself,
it changes neither the phase nor `Ready`.

    kubectl describe machine <name>

When a read fails, `InventoryCurrent` changes to `Unknown` and the
operator posts an `InventoryIncomplete` warning. The message names
each failed read and gives the error. The operator retries and keeps
the last complete result for each affected list. If the first read
failed, a missing list tells you nothing about what's attached.

| Failed read | What can be stale | Time of the last successful check in `status.hardware` |
| --- | --- | --- |
| Disks | `status.hardware.blockDevices`, including request sizes | `blockDevicesObservedAt` |
| Driver catalog or host serial declarations | Driver suggestions in `status.hardware.unclaimed` | `unclaimedObservedAt` |
| Device delivery | The devices offered in the node's `ResourceSlice` | `devicesObservedAt` |
| Device buses | Both the suggestions and the offers | `unclaimedObservedAt` and `devicesObservedAt` |

The operator publishes these times when something in status changes.
An old time alone doesn't mean the list is stale. During an upgrade
the times can be absent until the API server has the new `Machine`
schema and the operator next writes status.

If only the driver catalog failed, the operator still updates the
disks and device offers. Check the boot console for a hardware
catalog error. `init` builds `/run/liken/hardware.gz` at boot from
the running kernel's modules. A missing, damaged or incompatible
catalog can leave a device in `unclaimed` even after its driver
loads. Check the node's `ResourceSlice` before editing `spec.modules`.

Each successful read replaces its list, even when the new list is
empty. Once all the reads succeed, `InventoryCurrent` returns to
`True` and the operator posts a normal `InventoryObserved` event.

## A disk setting did not take

If `DiskSettingsApplied` is `Unknown` with reason
`DiskInventoryUnavailable`, check the
[hardware inventory](#the-hardware-inventory-looks-out-of-date).
The last reported sizes can be stale. If the reason is
`FactsUnreadable`, check `FactsPublished` for the error that kept
the operator from reading the storage roles.

Read the request size the operator saw on each disk and its hardware
limit.

    kubectl get machine <name> -o jsonpath='{.status.hardware.blockDevices}' | jq '.[] | {name, maxRequestSize, maxHardwareRequestSize}'

When the `DiskSettingsApplied` condition is `False`, its reason and
message name each entry of `spec.disks` that the machine skipped:
`DiskNotFound` for a name that no attached disk has,
`AboveHardwareLimit` for a value above `maxHardwareRequestSize`,
`InvalidSetting` for an entry that the machine cannot use, and
`ApplyFailed` for a write that the kernel refused. The disk of a
skipped entry keeps the default.
[Disk settings](https://liken.sh/docs/reference/disks/#when-a-value-is-refused) has
the fix for each reason.

## A machine needs a reboot and nothing is staged

On its own, a machine reboots only to apply a staged change, so a
machine that already matches its documents does not reboot. Some faults clear only
at boot. A kernel driver that bound the wrong device keeps it until
the machine restarts, and no edit changes that. To reboot such a
machine, run
[`liken request-reboot`](https://liken.sh/docs/reference/cli/#liken-request-reboot):

    ./liken request-reboot mycluster <name>

The command creates the request `<name>.reboot-<boot>`, which
`kubectl get disruptions` lists. The machine waits for its reboot
turn, cordons, and drains, the same as a machine that applies a
staged change. If its `rebootPolicy` is `Manual`, it reports
`RebootPending` and waits for
[`liken approve-reboot`](https://liken.sh/docs/reference/cli/#liken-approve-reboot).
The `RebootRequestHonored` condition reports the progress of the
request, and the request reads `Complete` when the machine has booted
again.

## The next boot would run another Cluster document

Each machine keeps copies of the `Cluster` document on its
`machineState` disk: a staged copy that waits for the restart or the
reboot that applies it, and a proven copy that the next boot runs when
nothing is staged. `status.boot.clusterManifestHash` is the document
that the machine runs now, and `status.nextBoot.clusterManifestHash`
is the one that its next boot would run:

    kubectl get machine <name> -o jsonpath='{.status.boot.clusterManifestHash}{"\n"}{.status.nextBoot}{"\n"}'

The `ClusterProven` condition compares the two. It is `True` with the
reason `Current` when they are the same document. While a `Cluster`
edit waits to apply, it is `False` with `ChangeStaged`, and
`ClusterConverged` reports how the edit is applied.

`NextBootDiffers` means that the proven copy is not the document that
the machine runs, so the next boot would run an older document, and
k3s would remove the features that the older document turns off until
the machine applies the current one again. The machine operator
replaces the proven copy with the running document in the pass that
finds the difference, and posts a `ClusterProvenRepaired` `Event`, so
`NextBootDiffers` stays only while the operator cannot write the
`machineState` disk. The log of the `liken-machine-operator` pod on
that machine has the error of each write that failed, as
[Reading logs](#reading-logs) shows. Do not reboot the machine while
`ClusterProven` is `NextBootDiffers`.

## Flux does not follow the Cluster

    kubectl describe cluster
    kubectl -n flux-system get gitrepository flux-system -o yaml
    kubectl -n flux-system get kustomization flux-system -o yaml

Read `FluxSyncReady` on the Cluster. `FluxSyncMatches` means the two
objects match the settings that `liken` manages. Check their own
conditions and revisions for a failed fetch or apply.

After the handoff, a Machine can report `ClusterConverged=True` with
reason `HostSettingsMatch` while its proven document still names an
older branch or path. The host settings match and this boot confirmed
the handoff. The elected cluster operator reads Flux settings from
the live Cluster. Check `FluxSyncReady` there before investigating
the Flux controllers. You do not need to reboot for this difference.

| Reason | What to check |
| --- | --- |
| `FluxSyncStarting` or `FluxSyncUnavailable` | Wait for the operator's first read. If the watch fails, check the Flux CRDs and the operator's access in `flux-system`. An older template can lack the grant during an upgrade. |
| `FluxSyncMissing` | Check whether the named object is missing or being deleted. On first enablement, wait for the leader restarts to finish. |
| `FluxConfigInvalid` | Correct the reported parameter in `spec.features.flux`. |
| `FluxSyncDiffers` | Compare the named fields with the Cluster. Check for a second copy in git or a leader still running an older Cluster document. Before transfer the cluster operator only reports the difference. |
| `FluxSyncPending` or `FluxSyncBlocked` | After activation, read the message for the object, source revision or permission the writer is waiting for. Check the transfer below. |

If the repository manages its own `flux-system` Kustomization,
**do not remove it from git while pruning is on**. Flux can prune
the Kustomization itself and delete the workloads it applied. Set
`spec.features.flux.prune` to `"false"` and verify the live
Kustomization has `spec.prune: false` before changing its inventory.

## A Flux sync transfer stops

Read the reason and message for `FluxSyncTransferReady` on
the Cluster and check [the installed slots](https://liken.sh/docs/guides/upgrade/#prepare-for-flux-sync-transfer).

    kubectl describe cluster
    kubectl get machines -o custom-columns='NAME:.metadata.name,CHECKED:.status.fluxSyncTransfer.checkedID,RETIRED:.status.fluxSyncTransfer.retiredID,PROBLEM:.status.fluxSyncTransfer.problem'
    kubectl get disruptions

For a pending request, the machine operator checks each artifact
against `release.yaml` and each deployment layer against its sidecar.
The checks run in the background. CHECKED shows the transfer ID
once both slots pass.
If a slot changes, the operator checks again. A machine with an
adopted transfer and a matching local retirement can leave CHECKED
empty. RETIRED records the handoff on the current boot.

* `FluxTransferBlocked` names a failed check. Resolve the reported
  problem on the named machine or object. Before approval you can
  correct a wrong UID or withdraw the request. Once
  `status.fluxSyncTransfer.approvedID` is set, keep the entire request
  unchanged and resume that transfer. Do not edit status to advance it.
* `FluxTransferApproved` means the operator is waiting for every
  participating host to stop writing the local file. The host
  reports the ID only after k3s starts without that file and signals
  readiness. Check [a stalled restart](#a-k3s-restart-does-not-finish)
  and any outstanding approval.
* `FluxTransferActive` means the elected writer is marking both
  original objects. Leave their UIDs, finalizers and annotations
  alone. Keep membership and features fixed until
  `FluxTransferAdopted` confirms the handoff. If you need to change
  `spec.version` to [roll back](https://liken.sh/docs/guides/rollback/#flux-sync-transfer),
  use a compatible release. The transfer waits for the rollout.

Keep a backup of the cluster datastore that includes the adopted
Cluster status. Restoring just the original request loses the record
of adoption. The operator then checks the original membership and
object UIDs again. A replaced Machine or a pair recreated after
disabling Flux can block those checks. Restore a consistent datastore
backup before resuming. Never invent an approval from one machine's
retirement record.

If k3s cannot start, read the path and error on the console. A slot
guard with a missing or different decision on `machineState` stops
boot. A failed removal of `flux-sync.yaml` also stops k3s. Keep the
machine offline while repairing it.

1. Obtain the approved `spec.fluxSyncTransfer.id` from the live Cluster
   and compare it with your current Cluster document. Use compatible
   recovery media bearing that same request. Keep k3s stopped.
2. Identify the affected machine's `machineState` volume and both
   system slots from its disk configuration. Mount them offline. Read
   `flux-sync-retired` at each volume root. Each surviving record must
   contain exactly the approved lowercase UUID. If any surviving ID
   disagrees, verify the machine, disks and backup before writing.
3. For a lost or damaged `machineState` record, restore its
   `flux-sync-retired` file from a verified matching slot guard or
   backup. Its contents are the approved UUID followed by a newline.
   Flush the restored file and filesystem, unmount cleanly and leave
   the slot guards in place. For a manifest removal error, repair the
   reported filesystem or permissions while offline. At launch `init`
   removes the local sync file from both manifest directories.
4. Boot a compatible installed slot. Verify that `RETIRED` matches
   the request on this boot. The elected operator resumes the same
   transfer. Preserve the live Flux objects and the k3s Addon inventory.

A [replacement or reinstall](https://liken.sh/docs/guides/rollback/#flux-sync-transfer)
requires compatible media with the current request. A wipe and install
erases every declared disk.

## Flux removal stops

    kubectl describe cluster
    kubectl -n flux-system get deployments,pods
    kubectl -n flux-system get gitrepositories,kustomizations

When `FluxTeardown` is `False`, read its reason and message.
`NotPlantedByLiken` means the namespace lacks the
[ownership annotation](https://liken.sh/docs/guides/gitops/#what-liken-owns).
For a failed API request the first warning names the operation,
path and HTTP status when available. For example, `FluxPodListFailed`
can mean the operator cannot confirm the controller pods stopped.
`FluxFinalizerPatchFailed` means it could not release a Flux
finalizer. For HTTP 403, restore the cluster operator's permissions.
It retries and checks ownership again.

Before each removal the operator checks the current Cluster.
`FluxClusterReadFailed` means it could not read that object. Check
the reported API error. `FluxTeardownStale` means the live Cluster
no longer confirms the removal. Check whether someone enabled Flux
again or edited or replaced the Cluster. If a transfer is in progress,
wait for adoption. The next pass checks the current declaration.

With `FluxFinalizersPending`, inspect the remaining finalizers and
the controller that owns each one. Do not force deletion or strip
finalizers. Deleting a Kustomization while its controller still
runs can remove everything the repository applied.

## A pod with a device claim stays Pending

[Give a workload a device](https://liken.sh/docs/guides/devices/#when-a-claim-does-not-schedule)
gives the checks, in order.

## A device operator has no pod on a machine

A device operator, such as `audio-operator`, makes no pod on a `Node`
whose [hardware label](https://liken.sh/docs/reference/devices/#hardware-labels) is
`absent`:

    kubectl get nodes -L liken.sh/sound,liken.sh/bluetooth,liken.sh/cec,liken.sh/gpu,liken.sh/display,liken.sh/midi
    kubectl describe machine <name>

The `HardwareLabelChanged` events on the `Machine` show the changes of
the last hour. If the machine has the hardware, `liken` does not publish
its device, usually because no driver is bound to it.
[Load the drivers for a machine's hardware](https://liken.sh/docs/guides/hardware-modules/)
gives the steps, and the label becomes `present` when the device
appears.

If a label does not change, read two conditions of the `Machine`:

* `InventoryCurrent` is `Unknown` when the machine operator cannot read
  the [hardware](#the-hardware-inventory-looks-out-of-date). It leaves
  the labels as they are until it can.
* `NodeLabelsApplied` is `False` when the API server refused the change.
  The message names the labels and gives the error.

A machine that was rolled back to an older release can keep
[labels that nothing updates](https://liken.sh/docs/guides/rollback/#hardware-labels-that-an-older-release-does-not-update).

## A pod with an allocated claim stays in ContainerCreating

    kubectl describe pod <pod> -n <namespace>
    kubectl describe machine <node>

If the pod's events mention a failure to prepare the claim or
`/dev/liken.sh/device-withheld`, check the
[hardware inventory](#the-hardware-inventory-looks-out-of-date).
The scheduler can allocate a device from an old `ResourceSlice`.
The kubelet retries while the machine operator cannot verify which
device nodes the container should receive. For a disk, also check
`FactsPublished` and `status.storage`. A disk that backs a storage
role belongs to the machine.

## A pod with a device claim was evicted

When a device is unplugged, the pods whose claim held it are evicted,
and the `Machine` shows a `DeviceUnplugged` event with the device and
the claim. A pod that a `Deployment`, a `DaemonSet`, or another
controller owns is created again, and its claim is allocated to a
matching device on any machine. If the new pod stays `Pending`, no
device matches, so plug the device in again. A pod that no controller
owns is not created again, so create it yourself.

A device operator's own pod, such as the pod of `audio-operator`, goes
away when the machine has no other device for it. The machine's
[hardware label](https://liken.sh/docs/reference/devices/#hardware-labels) becomes
`absent` 30 seconds after the unplug, and the `DaemonSet` then deletes
the `Pending` pod. When you plug the device in again, the label becomes
`present` and the `DaemonSet` creates the pod.

A pod that uses a named `ResourceClaim` that holds an unplugged device
is not evicted. Its container fails to start, and its events mention
`/dev/liken.sh/device-absent`. Delete the pods that use the claim,
then delete the claim and create it again. The new claim is allocated
to the device at its current location. The
[device reference](https://liken.sh/docs/reference/devices/#an-unplugged-device-evicts-its-pods)
gives the rules.

## The recent history of a machine or the cluster

The operators post a Kubernetes `Event` for each change of a
condition, on a `Machine`, a `Cluster`, a `Disruption`, or a
`MachineDisruptionBudget`, and for each action they take, such as
marking a machine `Lost`, granting a reboot turn, refusing a spec,
or finding a kernel crash. `kubectl describe` lists the events of the last hour below the
status:

    kubectl describe machine <name>
    kubectl describe cluster <name>
    kubectl describe disruption <request>

A `Machine`, a `Cluster`, a `Disruption`, and a
`MachineDisruptionBudget` are cluster-scoped, so their events are in
the `default` namespace. `kubectl events` lists them only with
`-n default` or `-A`:

    kubectl events -n default --for machine/<name>

A `Warning` event reports a problem. Check the current condition to
see whether it still needs attention. A `Normal` event records a
change that went as expected. The API server deletes an event one hour
after its last repeat, so facts that must last longer are in the
conditions and the status fields.

The event for a condition change has the condition's reason, such as
`StagingRejected` or `RejectedLastBoot`, and its message starts with
the condition's name. The other events are these:

| Reason | Object | Type | Meaning |
| --- | --- | --- | --- |
| `MachineJoined` | `Machine` | `Normal` | The machine's operator created the `Machine` from the boot manifest, because the cluster had none. |
| `MachineLost` | `Machine` | `Warning` | The heartbeat stopped. The message gives the time of the last heartbeat, on the cluster operator's clock. |
| `KernelCrashed` | `Machine` | `Warning` | The boot found a new kernel crash record. [`status.lastCrash`](https://liken.sh/docs/reference/machine/#statuslastcrash) holds it. |
| `BootRefused` | `Machine` | `Warning` | `init` refused a boot and powered the machine off. [`status.lastFailStop`](https://liken.sh/docs/reference/machine/#status--lastfailstop) holds the reason. |
| `Cordoned` | `Machine` | `Normal` | The operator cordoned the machine's `Node` before a reboot. |
| `Uncordoned` | `Machine` | `Normal` | The operator made the `Node` schedulable again, after the reboot or after the request was removed during the drain. The message says which. |
| `Roamed` | `Machine` | `Normal` | A radio moved from one access point of its network to another. The message gives both access points, with the channel and the band of each. |
| `Associated` | `Machine` | `Normal` | A radio associated with an access point, at boot or after it lost its previous one. The message gives the access point and the reason for the loss. |
| `DeviceUnplugged` | `Machine` | `Warning` | A device that a prepared claim held was unplugged, or appeared again at its address. The machine taints the device `liken.sh/unplugged`, and Kubernetes evicts the claim's pods. The message gives the device and the claim. The [device reference](https://liken.sh/docs/reference/devices/#an-unplugged-device-evicts-its-pods) says what follows. |
| `HardwareLabelChanged` | `Machine` | `Normal` | The operator set a [hardware label](https://liken.sh/docs/reference/devices/#hardware-labels) of the machine's `Node`, because the hardware appeared, was missing for 30 seconds, or someone edited the label. The message gives the label, both values, and the hardware. |
| `BackstopRepaired` | `Machine` | `Warning` | The operator's periodic backstop pass found and corrected a change that no event had started a pass for. The machine is correct again. A missed event is a bug in `liken`, so report it with the message, which names each step that wrote. |
| `ClusterProvenRepaired` | `Machine` | `Normal` | The machine's proven copy of the `Cluster` document was not the document that the machine runs, so its next boot would have run another document. The operator wrote the running document as the proven copy. The message gives the hash of both documents. [The next boot would run another Cluster document](#the-next-boot-would-run-another-cluster-document) explains the copies. |
| `RebootTurnGranted` | `Machine` | `Normal` | The cluster granted the machine a reboot turn. |
| `RebootTurnReclaimed` | `Machine` | `Normal` | The cluster reclaimed a turn that finished or could conflict with another leader’s turn. |
| `DisruptionDeleted` | `Disruption` | `Normal` | `cluster-operator` deleted a request that completed more than a day ago. |
| `MachineDisruptionBudgetCreated` | `Cluster` | `Normal` | `cluster-operator` created the `default` budget, which allows one machine out of service at a time. Edit the budget to change that limit. |
| `FluxSyncStamped` | `Cluster` | The elected operator marked one sync object for its current term. |
| `FluxSyncCreated` | `Cluster` | The elected operator created a missing sync object after adoption. |
| `FluxSyncSuspended` | `Cluster` | The operator paused the Kustomization before changing the source. |
| `FluxSyncUpdated` | `Cluster` | The operator changed fields of one sync object. |
| `FluxSyncResumed` | `Cluster` | The operator resumed the Kustomization after checking the source. |
| `FluxDeployKeyMinted` | `Cluster` | `Normal` | The cluster operator created the deploy key. Register its public key at the forge. |
| `FluxEngineSeeded` | `Cluster` | `Normal` | The Flux engine was missing, so the cluster operator installed it from the manifest that the release includes. |

## Reading logs

[`liken stern`](https://liken.sh/docs/reference/cli/#liken-stern) tails the logs of
many pods at once, with the deployment's credential:

    ./liken stern mycluster <pod-name-pattern>

When the logs do not explain a problem, the Cluster's
[`spec.runtime`](https://liken.sh/docs/reference/cluster/#specruntime) section raises
the log level of k3s or containerd, with one field for each, and
describes what each level costs.

## Reaching a machine's filesystem

A `liken` machine has no shell and no SSH, and each of its own images
has one binary, so `kubectl exec` has nothing to run. `kubectl debug`
starts a shell on the node itself, with the host's processes visible
and the host's filesystem mounted at `/host`:

    kubectl debug node/<name> -it --profile=sysadmin --image=busybox:1.38.0

The pod runs privileged in the host's PID namespace, so `ps` lists
every process on the machine and `kill` can signal them. Delete the
debug pod when you are done, because `kubectl debug` does not remove
it.
