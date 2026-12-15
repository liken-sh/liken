---
name: upgrade
description: "Move every machine in a fleet to a new release with one edit to the Cluster, and watch the rollout. Use when a new release is on the channel and the fleet should take it."
---

This skill is the guide at https://liken.sh/docs/guides/upgrade/, emitted for agents. Before the first command that reaches a cluster, run `kubectl config current-context` and confirm that it names the cluster the person means. A `liken` command that takes a deployment directory reaches that directory's cluster, whatever the context is.

# Upgrade the fleet

One edit to the Cluster moves every machine to a new release. Each
machine downloads the release, verifies every artifact, and reboots
when the cluster grants its turn. You do not rebuild the media, and
you do not touch the machines.

## Prepare for Flux sync transfer

Upgrade every machine to the preparation release, `2026.12.15-001`.
Wait for every machine to be Ready on that version with no trial or
reboot turn outstanding. Check that Git still advances and
`FluxSyncReady=True`. You can stay on this release indefinitely.

Add the separate activation release to the catalog and upgrade the
fleet again. Wait for every machine to prove it, leaving preparation
in the fallback slot. Keep both catalog entries. Activation introduces
Cluster schema revision 8. Check the live schema after the upgrade.

    kubectl get crd clusters.liken.sh -o jsonpath='{.metadata.annotations.liken\.sh/schema-revision}{"\n"}'

Ownership stays local until you [request the transfer](https://liken.sh/docs/guides/gitops/#transfer-the-sync-objects).

Check the installed slots and the elected operator.

    kubectl get machines -o custom-columns='NAME:.metadata.name,A:.status.fluxSyncTransfer.slotA,B:.status.fluxSyncTransfer.slotB,PROBLEM:.status.fluxSyncTransfer.problem'
    kubectl get clusters -o jsonpath='{.items[0].status.fluxSyncTransfer}{"\n"}'

The slot values are release document digests. An empty fallback slot
after a first install, an older slot or an unfinished trial can leave
a problem here. Normal upgrades can still proceed. Both installed
slots on every machine must support protocol `1` before transfer.
The operator reports its protocol and pod UID. During an upgrade
an older operator or schema can leave these fields absent.

If you skipped preparation, keep the local files until both slots
on every machine contain compatible releases. A release number alone
cannot prove that. Once a machine retires its file, the
[rollback limit](https://liken.sh/docs/guides/rollback/#flux-sync-transfer)
also applies to installation and recovery media.

## 1. Find the release

The channel at [releases.liken.sh](https://releases.liken.sh/) lists
every release. The cluster also polls the channel:

    kubectl get clusters

The AVAILABLE column shows the newest version that the channel
lists. To make the cluster poll the channel now, set the
`liken.sh/check-releases` annotation to a new value:

    kubectl annotate cluster --all --overwrite liken.sh/check-releases="$(date -Is)"

The value can be anything. Each new value makes the cluster poll.

An upgrade needs two facts: the version, and the digest of that
release's `release.yaml`. The release's page on GitHub shows both, as
a catalog entry that you can copy. To compute the digest yourself:

    curl -fsSL https://releases.liken.sh/<version>/release.yaml | sha256sum

Before you add the entry to the catalog, check that `liken`'s CI
signed the release with that digest. [Verify a release or an
image](https://liken.sh/docs/guides/verify/) explains each failure:

    liken verify release -digest sha256:<hex> <version>

## 2. Catalog the release and set the target

    kubectl edit cluster

Add the release to
[`spec.releases.catalog`](https://liken.sh/docs/reference/cluster/#specreleasescatalog),
and set [`spec.version`](https://liken.sh/docs/reference/cluster/#spec--version)
to its version:

    spec:
      version: "2026.10.10-001"
      releases:
        source: https://releases.liken.sh
        catalog:
          - version: "2026.10.10-001"
            digest: sha256:<hex>

If `spec.version` is not the version of a catalog entry, the API
server refuses the edit when you save it. The digest starts
[the trust chain](https://liken.sh/docs/reference/release-channel/#the-trust-chain):
the release document lists the digest of each artifact, so each
machine checks every byte that it downloads.

## 3. The rollout

Keep power connected throughout the upgrade. The OS you are running
prepares the next boot. When upgrading from `2026.12.13-001`, a power
cut just after the machine reports that it selected the trial can
leave the new slot incomplete or lose the GRUB selection. The machine
may report a rejected release even if its kernel never ran. The flush
in step 4 protects upgrades started by a version that includes it.

Each machine that runs a different version:

1. Downloads the release into the boot slot it does not run from, and
   verifies each artifact against the digest chain.
2. Stages the change and requests a reboot turn from the cluster, with
   a `Disruption` named `<machine>.machine-operator`.
3. [Waits until it can read the `Node`](https://liken.sh/docs/guides/troubleshoot/#a-reboot-waits-for-the-node)
   once the cluster grants the turn, then cordons and drains it.
   The drain waits up to 5 minutes for the workloads' disruption
   budgets to allow evictions. It removes
   a pod that holds a DRA claim before the pod that runs the claim's
   driver, because the kubelet calls the driver to unprepare the
   claim's devices when that pod stops.
4. Before asking the firmware to try the new slot, `init` checks
   the release files and the machine's own deployment archive. It
   flushes the slot to disk before recording an attempt. If a check
   or the flush fails, the reboot leaves the proven slot selected.
   Check the console for the file or disk error.
5. Reboots into the new slot once, as a trial. The trial succeeds when
   the OS starts and rejoins the cluster, and the machine then boots
   from that slot. If the trial fails, the machine returns to the other
   slot on its own. [Roll back](https://liken.sh/docs/guides/rollback/) describes this.

The cluster grants turns within the limits of the
[`MachineDisruptionBudget`s](https://liken.sh/docs/reference/machinedisruptionbudget/).
The budget `default` allows one machine at a time unless you change
it. Whatever the budgets allow, only one leader is down at a time,
because the datastore needs a majority of the leaders.
[The reboot turn](https://liken.sh/docs/concepts/how-liken-works/#the-reboot-turn)
explains the requests and the budgets.

When another change already waits for a reboot on a machine whose
release is still downloading, the cluster waits for the download
before it grants the turn, so both changes share one drain and one
reboot. A download that failed and waits to retry does not delay the
turn, so a release server that is down does not hold up other
changes.

`cluster-operator` lists each machine that has a turn in the Cluster's
[`status.rebootTurns`](https://liken.sh/docs/reference/cluster/#statusrebootturns),
and each entry counts against the budgets. It writes the entry before
it grants the turn, and the API server refuses that write when another
write to the Cluster came first. So when a second replica of
`cluster-operator` takes over from one that stalled, the two replicas
cannot give the last place in a budget to two different machines. An
entry leaves the list after the machine's turn ends.

When `cluster-operator` starts, for example after the machine that ran
it loses power, a machine that is already down still shows its last
status. So for its first 40 seconds, `cluster-operator` believes a
machine's status only after it sees the machine renew its heartbeat
lease, which a running machine does about every ten seconds. Until
then, the machine counts against the budget, gets no turn, and keeps
the turn it has. After 40 seconds with no heartbeat, the machine's
status is `Lost`, and it still counts against the budget. A machine
with a grant shows `Updating` during that silence until ten minutes
after the grant. The message
of the Cluster's `Progressing` condition names the machines that
`cluster-operator` has not heard from yet, and the time when the 40
seconds end. A `cluster-operator` that restarts more often than every
40 seconds still moves the rollout, as long as each run lasts long
enough to see every machine renew its lease.

Each machine renews a `Lease` with its name in `liken-system`.
The lease's `spec.holderIdentity` is `boot-` followed by the boot ID
that `init` reported. An older operator or one without a boot ID uses
the machine name. Either form shows that the machine is alive. A
Flux sync transfer also needs the boot ID to match the machine's
acknowledgement, because the first heartbeat can arrive before the
machine updates its status after a reboot.

If a machine's
[`rebootPolicy`](https://liken.sh/docs/reference/machine/#spec--rebootpolicy) is
`Manual` (the default), the machine stages the change and waits for
you. Its STATUS is `UpdatePending`, its `VersionConverged` condition
has the reason `RebootPending`, and the APPROVED column of
`kubectl get disruptions` is `False` for its request. Approve the
reboot with
[`liken approve-reboot`](https://liken.sh/docs/reference/cli/#liken-approve-reboot):

    liken approve-reboot mycluster <machine>

The machine then waits for its turn under the same budgets as an
`Auto` machine, and it drains before it reboots. Set
`rebootPolicy: Auto` on machines that should reboot without your
approval.

During an upgrade, wait for all machines to run the new release
before changing the set of leaders. Older operators can grant a
departing leader and a remaining leader turns at the same time.
Before rolling back to a release without live load checks, pause
driver edits. After each machine returns, check `status.pending` and
the modules in `status.boot` before resuming edits.

If you booted the other slot from the firmware menu, the inactive
slot may be the only proven copy. The machine requests a turn to
return to that copy before downloading an update. Under `Manual`,
approve that return first. After the download, approve the trial
separately. If the machine boots the wrong slot again, it stops
with [`ReturnFailed`](https://liken.sh/docs/guides/troubleshoot/#a-machine-shows-blocked).

You can change `spec.version` again before every machine has
rebooted. A machine that staged the earlier target unstages it, stops
any download in progress, and downloads the new target into the same
slot. If the machine reboots before that download is verified, it
tries neither release and boots its current one. Before each trial,
the machine also checks the slot's release document and every artifact
against the staged release, and it skips the trial when they differ.

The machine also needs a slot to return to if the trial fails. If
the proven release record is missing or unreadable, the machine
skips the trial and the console names the record. If the console
reports a boot order problem, the machine found the record but
could not verify that the firmware would boot the proven slot first.

## 4. Watch the rollout

    kubectl get machines

The LIKEN column changes to the new version one machine at a time, and
the STATUS column shows each machine's step in the rollout:

* `Downloading`: the machine downloads the release into its other
  slot. Its workloads keep running, so the download does not count
  against the budgets.
* `UpdatePending`: the release is staged, and the machine waits for
  its reboot turn, or for you to approve it when its `rebootPolicy` is
  `Manual`.
* `Updating`: the machine drains, reboots into the new slot, and
  runs the trial of the release.

The STATUS of the Cluster is `Updating` during the rollout and `Ready`
when it is complete.

If a pod that needs a GPU stays `Pending` after an upgrade, check
whether another claim still holds the whole GPU. On machines with
DisplayPort CEC, you may need to
[replace an exclusive claim](https://liken.sh/docs/guides/devices/#when-a-claim-does-not-schedule)
before pods can share the render node.

The TURNS column of the wide listing shows each machine that has a
reboot turn:

    kubectl get clusters -o wide

    NAME   STATUS     MACHINES   VERSION          NEWEST           AVAILABLE        LEADERS                        ENDPOINT   AGE   TURNS
    lab    Updating   4/5        2026.10.12-001   2026.10.12-001   2026.10.12-001   ["node-1","node-2","node-3"]   ...        9d    node-4

Each machine's `Disruption` shows the state of its turn. The GRANTED
column is `True` when the machine has its turn:

    kubectl get disruptions

When a request waits, the message of its `Granted` condition says why,
for example that a budget has no room, that another leader is down, or
that a release is still downloading.

    kubectl describe disruption <machine>.machine-operator

If a machine with a granted turn does not come back within 10 minutes,
the Cluster's `Progressing` condition becomes `False` with the reason
`RolloutStalled`. The cluster grants no more turns until that machine
comes back or you remove it.
