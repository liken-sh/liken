# 110c, Identify each Machine change from request to result

Milestone 110c. Proposed and built on 2026-12-14.

> [!WARNING]
> **One release. Keep leader membership fixed throughout the upgrade.**
> Check the running images and the cluster operator's Lease before
> changing leaders. Old operators can grant overlapping leader turns.
> The new controller can reclaim an unused grant, but it cannot undo
> two claims that already won. Pause live driver edits before rolling
> back and check the pending changes and running modules after rejoin.
> **These lab builds are private to the drill.** Before publishing,
> repeat the interrupted download, power cut and failed trial cases
> from [the recovery drill](../../dev-cluster/recovery.md) on both
> firmware types.

## What changed

The [host comparison](../../machine/changes.go) tells both `/liken`
and `machine-operator` which settings the running host can apply.
The [operator](../../machine-operator/proposals.go) stages each
document, then [chooses one action](../../machine-operator/action.go)
and checks the files, approval, turn and boot again before writing
its request. A reboot applies all staged edits. An operator approval
covers the exact inputs its action consumes, even a reorder that
would have waited for another boot. A personal approval names the
boot to end and includes edits staged later.

The two approvals have different lifetimes. For example, adding
a driver during a pending change to the file limit changes what
the operator asks to apply.

```mermaid
sequenceDiagram
    participant API as Kubernetes API
    participant M as machine-operator
    participant H as /liken
    API->>M: Approve limit edit A
    API->>M: Add a driver, making edit B
    M->>API: Replace request A with B
    Note over M,H: No intent for A
    API->>M: Approve B and grant a turn
    M->>API: Claim the turn and drain the Node
    M->>M: Check boot, approval and staged bytes
    M->>H: One reboot request
    H->>M: Boot facts for B
    M->>API: Report the applied hash and finish the turn
```

The [loader](../../init/liveloadproof.go) proves the bytes it read,
even if another edit has already replaced the staged file. After
a partial load it reports what ran and retries only missing work.
Pending writes of module facts hold up comparison even if a later
edit has a different hash. Failed loads can give back a finished
turn. An approved personal reboot can interrupt a stuck load or
restart after the operator checks the reserved inputs.

The [restart](../../init/reboot.go) reserves the Cluster and registry
files until the replacement k3s reports readiness or the host finishes
a refusal or no-op. A failed render defers the restart. A successful
retraction proves the empty credential document. The optional
`restartProtocol` fact reports host support. The operator respects an
existing reservation even if the fact is missing. Both programs use
the existing mounts and intent formats.

## Protect the proven slot

[Release staging](../../machine-operator/release.go) requires a durable
record that agrees with the running slot and version. An operator
running on the other slot requests a normal turn to return before
downloading. Under `Manual` the return and trial have separate
approvals. The existing `attempted` file records `return:<boot ID>`
just before the return request. A second boot on the wrong slot
stops with `ReturnFailed`. Older trial readers compare only document
hashes. A failed promotion preserves the stage. Changing the target
withdraws the obsolete stage even without a download source.
`DeploymentLayerInvalid` distinguishes a local failure from a bad
catalog digest.

## Protect a turn

The [leader limit](../../cluster-operator/departure.go) includes
desired and reported leaders. After a demotion it waits for the
machine to report a follower with a clean Node. This uses the evidence
available through Kubernetes. It does not query etcd directly.
A pending grant can race a new controller, so `RebootTurnDeferred`
advances the Machine version before another turn can use the budget.

The [drain](../../machine-operator/drain.go) lists pods after the
cordon and retries failed reads. A pod can still bind after that list.
Each drain gets its own deadline, including on a person's cordon.
Changing policy cannot release an active hold. A failed Disruption
list cannot authorize a reboot or lift the cordon. The host keeps
accepting a reboot even while the live load queue is full.

## Measurements on 2026-12-14

The previous release was `2026.12.14-001` at `770ed7f4b`. The lab
builds used that commit with the 110c changes in progress. Each
digest below is the SHA-256 of the served `release.yaml`.

| Build | Version | SHA-256 |
| --- | --- | --- |
| Previous release | 2026.12.14-001 | `5685c28ab9a42e279d5cd0b133bab7d342ed9f628a8afce532a193cc8f317ec7` |
| Missing mount | 2026.12.14-971 | `68b5c2478dcbdc09d312abdd464ff5b31085de45422637bc94cb78b201e5604e` |
| First UEFI run | 2026.12.14-972 | `50c702cab50543ab0a977fb0dfbd4f01612ab2d0662178cbc09fc6613ce78ede` |
| First BIOS run | 2026.12.14-973 | `ddbb8b72aa917c676e005252ce379bb06097b0d7b7e1c124d43438a363b9d1d6` |
| Hold checks | 2026.12.14-975 | `12780b05f0268504e849bf13fe7a4f92da3b8d54fd15ded82f6d7d1deed1f050` |

The single-machine smoke tests reached Ready after 13 seconds on
UEFI, 16 on BIOS and 21 on the UEFI hardware guest. On both
firmware types the negative control stopped on the old template with
`missing mount /drill-required`. Only `node-4` had taken a turn.

The [upgrade drill](../../dev-cluster/upgrade.md) used five guests
with four virtual CPUs each, 4096 MiB during install and 1024 MiB
on disk. On both UEFI and BIOS we checked the running images against
their OCI digests, moved the cluster operator's Lease to each mixed
combination and observed the next turn. To repeat the exercise,
use the three hook calls in the drill.

1. With the new image and old template on `node-4`, set `Manual` and
   append `crc7` after `dummy`. The console reported a live load.
   The proven Machine hash changed from `b8d90fbb62b9` to
   `715aaef19cb9`. The boot time stayed the same.
2. After the pod refresh, set `spec.rlimits.nofile` to `"1048576"`.
   The Machine reported `RebootPending` for `93f904281132`.
   `liken approve-reboot` approved request `5dc37ea9d551`. We saw
   one turn, `TurnClaimed`, one reboot into B and the pending hash as
   proven. The status watch did not capture a separate drain event
   on this empty Node.
3. On `node-5`, with the old image and new template, append `dummy`
   to `usb-storage` and `uas`. The first UEFI edit replaced the old
   list, so we restored the two entries before checking the addition.
   The hash changed from `80448342e081` to `8965fbd02e36` without
   a reboot. Allow `node-3` to upgrade and check its turn.

The first two compatible runs each reached five Ready machines on B.
We selected the previous release, watched all five return to A with
the same Machine hashes, checked new heartbeats and found no remaining
turn. The API watches reconnected when the founding leader rebooted.
The drill cleared the target and restored the original policies.

On both UEFI and BIOS we repeated the five-machine upgrade and
rollback with build `2026.12.14-975` and an extra hold check.
After the limit reboot we set `Auto` and submitted a separate reboot
request with `spec.hold` set. Once `Held` was true we switched to
`Manual`. The Node stayed unschedulable and the Machine stayed
`Updating` with a turn. Deleting the request released the cordon and
turn without changing the boot time. The API fixtures also checked
the same switch during a stuck driver load and a failed request list.

The race tests passed for `machine`, `cluster`, `init`, both operators
and the CLI. `make test` passed with 87.7% total coverage in the OS
module. The slot return, including a second boot that missed the
proven slot, was exercised with disk stores and simulated boot facts.
The firmware drills selected slots through normal releases.

## Original proposal

> [!WARNING]
> **Release gate. One release only with compatible readers.**
> Keep the existing disk and request formats readable by both slots.
> Test the previous template on a new node and the new template on an
> old node. If a reader needs new fields to act safely, ship the reader
> first and withhold the new writes until support is observable.
> An older init can reboot on a malformed reboot request.

Today `machine-operator/reconcile.go` can ask for a k3s restart before
it knows a reboot is coming. Once `/liken` has read the request, the
operator cannot take it back. A second problem is independent of the
order of the requests. While `/liken` loads a driver from Machine M1,
the operator can write M2. `ManifestStore.Promote` will rename M2 to
`proven.yaml` even though the host ran M1.

This part of [milestone 110](../110-refactor-the-boot-path.md) will select
one host action per pass. For live Machine changes we will also match
the result to the exact input. It will work with the existing boot
sequence, inventory and cluster manifests. We can ship it without
changing any of them.

## 1. Give both callers the same answer

Start with the edit before a read
and the edit during a load.
Reproduce both in `init/liveload_test.go`. Keep the operator's
validation of the API input separate from the host's check of what
the running kernel can apply.

In `machine`, alongside `drift.go`, compare the desired Machine with
the boot settings and subsequent live results. Return the kinds of
changes and the actual additions in declaration order. Derive messages
from the result. Never classify by counting lines in a message.
`machine-operator/converge.go` and `init/liveload.go` will consume
that same decision. Give the loader the boot's declared rlimits too.
It currently has no way to check them.

| Change to settings the host applies | Decision |
| --- | --- |
| No difference | No host request. Preserve the existing cleanup of a reverted edit. |
| Only the order of resident modules changed | Stage for the next boot without requesting a turn. |
| Only additions of modules or serial attachments | Load live. Include parameters for the new modules. Record the actual order and leave any reorder pending. |
| Changed storage, network settings read at boot, rlimits, parameters of a resident module, or any removal of a module or attachment | Require a boot, even if a driver was added too. |
| Missing comparison input or a field whose effect is unknown | Refuse a live load. Report missing evidence separately from a known need to reboot. |

Preserve the separate paths for live operator settings such as
sysctls and Node labels. Keep `cluster.RestartApplies` for the Cluster
document. Give each host field a test with that field changed alone
and with one added driver. Retain `BootMismatch` for an old proven
hash with unresolved drift. A matching hash will never be a reason
to clear an observed mismatch or start a reboot loop.

## 2. Finish deciding before asking the host to act

Keep the decisions per document. Separate the following effects in
`machine-operator`, starting at `reconcile` where it reads Disruptions.

1. Read the running facts, stores, requests and desired documents for
   this pass. Keep the existing settlement of the running boot. A
   failed promotion will leave that store available for retry. Never
   clean it up as converged in the same pass. Separate starting a
   download in `release.go` from deciding whether a verified release
   is available. A pending download cannot authorize a reboot.
2. Build the complete list of proposals for the Machine, Cluster,
   release, registries, explicit reboot requests and demotion. Preserve
   each condition, rejection and `status.pending` entry. Keep the
   existing display order. Use `requests.go` to compare the proposed
   aggregate request with the approved hash on a Manual machine.
   If the set changed, update the request and wait for approval of the
   new set. Preserve the separate approvals of people's requests.
   `ownRequest` currently hashes only disruptive pending entries
   and demotion. Include the hashes of other staged inputs the
   proposed action will consume, even a module reorder applied on
   the next boot. Such entries alone must never create a turn.
   Compute the same set when validating approval, listing its
   coverage for a person and writing the request. A prior approval
   whose coverage changed must be renewed.
3. Apply the necessary withdrawals and writes to the existing stores
   before publishing an intent. A required write or read that fails
   will block the action that depends on it. A reboot can consume
   every staged document, and a restart can consume both a Cluster
   and registry change. Include those stores in the check. Keep
   successful writes and reconcile again from disk. Never report a
   request as sent when the final write failed.
4. Select at most one eligible action. Apply the grant, claim, hold
   and drain rules once for that action. Immediately before publishing,
   check that the boot and selected hashes still match. On conflict,
   abandon the decision and read again. Only this last step will
   write an intent. Keep status updates, Lease renewals and unrelated
   work running when an action waits.

| When more than one action is possible | What the operator will publish |
| --- | --- |
| A granted turn has an active hold | Keep the drain and Held handshake. Send no disruptive intent until release. An unreadable request list cannot release the cordon or authorize action. |
| Demotion cleanup is due | Run it alone. Keep the claim, write the reboot intent before deleting the stale Node, and retain the UID precondition in `demotion.go`. Do not run it through the ordinary drain a second time. |
| An ordinary authorized reboot covers other edits | One reboot, preserving the firmware handover. No separate restart or load. |
| A restart and a live load are eligible | One restart. Recompute the load after the replacement k3s reports readiness. |
| Only an additive Machine edit is eligible | One load, without taking a turn. |

In `reader.requests`, distinguish a successful empty list from
a failed list and an absent API or missing permission. Today a 403,
404 or absent watch can look like no holds. When coverage is unknown,
keep the cordon and any existing hold. Report what was unreadable and
retry on permission or watch recovery. Keep the standalone-machine
path independent of the Disruption API.

For a cluster member preserve the entry and grant checks and the
resource version claim in `turn.go`.
An ordinary reboot on a granted turn will still require the Node
read from [milestone 107](107-a-reboot-waits-for-the-node.md).
One request per pass does not imply exactly one execution. On later
passes account for outstanding work, including a pending restart.
Do not overwrite a request in progress with a different action.
Keep the local trial timeout independent of the operator.

## 3. Keep a restart visible until the replacement is ready

`init/reboot.go` clears `restart-intent.yaml` before sending the
request to the supervisor. `init/restart.go` reads the staged bytes
later. A pod that starts in that interval cannot infer completion
from the missing file.

A new host will advertise this protocol with an optional
`facts/boot/restartProtocol` value of `1`. It will atomically
rename the restart intent to `restart-in-progress.yaml` in the same
directory before enqueueing. The operator will check the pending
name first, then the in-progress name, before changing either the
Cluster or registry stage. A read error means wait. Keep subsequent
edits in the API until the restart finishes. A pod replacement will
make the same check before its first cleanup. After publishing the
new running files and facts on matching `READY=1`, or recording a
refusal or no-op, the host will remove the in-progress file. Have the operator
watch the intent directory before checking the names. Recheck after
reconnecting so that removal always starts another comparison. Keep
a reboot request exclusive until the next boot. Keep local recovery
independent of that request.

In `/liken` use the existing intent watch, subscribed before reading. On a
watch restart, reconcile an in-progress file with the supervisor's
pending request before redelivery. Keep one request identity across
that retry. Retry a failed removal without restarting a ready child.
A reboot clears both names. The host will never rename over
an in-progress request, even if an older operator repeats the intent.
A missing protocol fact selects the existing restart behavior.
Neither side may require an extra mount. Never send a second
executable intent as a compatibility fallback.

## 4. Prove the Machine that ran

Keep `modules-intent.yaml` and its existing `ManifestHash`.
`/liken` will read the staged bytes once, hash them with
`machine.ManifestHash` and parse that same buffer. A missing or
unreadable request, missing hash, mismatch or boot-only change will
cause no load and no promotion. Keep the withdrawn case in
`TestLiveLoadToleratesAStaleIntent` and add a different staged hash.
Leave newer work for the operator to evaluate.

During a valid load, retain the buffer until the results are known.
Record individual outcomes and effective parameters even on partial
failure. Keep serial declaration separate from successful attachment.
On incomplete application, retain the prior proven copy and report
what still differs. Retry only missing work. A parameter that cannot
be applied to a now resident module will require a boot.

On success, use `WriteProven` with the retained bytes. Do not rename
or delete `staged.yaml` from the loader. A second hash check followed
by a rename would still leave a gap for another write. Only the
operator will clean up its stage after observing convergence, and
only if the stage still matches the completed input or the operator
has independently decided to withdraw it. Preserve unrelated rejection
and attempt records. A crash before cleanup can leave the same bytes
staged and proven. The next boot must tolerate that state.

Use the existing `facts/boot/manifest` source and hash as the durable
write's acknowledgment on this boot. Publish module and serial facts
before this record. Never publish success after a failed write.
Persist the applied bytes before announcing convergence. If the
module loaded but writing proof or facts failed, the loader will
retain M1 and retry just those writes with backoff. Record pending
proof before exposing changed module facts. Until proof finishes,
the operator will leave the stage alone even when there is no drift.
This check must survive a pod restart. A new boot will use the
durable selection rules and reevaluate its own facts.

Add one optional atomic fact under
`/run/liken/facts/boot/moduleLoad` with the requested hash, observed
hash when known, and outcome (`Pending`, `Superseded`, `Refused`, `Incomplete`
or `WriteFailed`). Clear it on success. Scope it to the current
`machine.BootID` and requested hash. Readers will ignore an absent
or unrelated result. On refusal, re-evaluate the actual drift. On
transient failure, use the existing failed-pass retry with backoff.
A superseded request will wake a new comparison, never promote the
replacement. Keep per-attempt detail in logs.

No new reboot file, transaction spanning stores or change to how an
ordinary power-on selects documents will be needed. In particular,
the plan will not promise atomicity across a power loss between two
store writes. Older slots must still read the working documents.
An old host can lack the new fact. A new host with an old template
will still receive the existing mounts. Never put a new field into
`reboot-intent.yaml` to negotiate support. An older reader can
reboot on a parse failure.

## Fix the failures along the request path

110c will fix each of these failures alongside the corresponding
step above. Start with the reproduction in its open problem.

1. Before starting a release download,
   boot the other slot with the proven slot still intact and request a
   third release. Require zero fetches and unchanged bytes on both
   slots, including under `Manual`. Decide how to return to the proven
   release. Fail promotion and require the trial to survive for retry.
   Change the target without a source and prove an unrelated reboot
   cannot arm the obsolete stage. Distinguish a bad local deployment layer
   from a catalog digest failure in `VersionConverged`.
2. Reproduce concurrent leader grants
   with a budget of two. Decide what confirms a departing leader has
   stopped voting. Check existing turns, regrants and fresh grants
   through demotion. Only one voting leader may be down at a time.
   Verify the second can proceed once cleanup is confirmed.
3. Run all four drain and approval cases.
   Preserve a person's cordon with a fresh deadline per drain. Check
   pods after cordoning, including a pod bound during the patch. Keep
   the hold on list failure. Require both operators to honor approval
   for the same boot regardless of request names. Document how the
   grant changes the silence threshold for `Lost`.
4. Fill the module queue
   while the loader is blocked. Require reboot delivery and cancellation
   without draining it. In the absence of a reboot, unblock the loader
   and check that pending work is still accounted for.
5. Repeat the registry restart cases
   with the real renderer. Remove the last entry and verify the empty
   document survives readiness, cleanup and reboot. Fail the write
   and require the previous proof, accurate running facts and a retry.
   Decide which other changes can proceed when rendering fails.

## Checks and stopping point

- Use the same table of input pairs in `machine` and exercise the
  callers with `liveLoadFixture` and `decideConvergence`. Replace M1
  with M2 before reading, inside `finitModule` and after applying but
  before cleanup. In the middle case, require M1 proven and reported,
  M2 staged and its limit still pending. Retry M1 after an interrupted
  proven write, a failed facts write and a pod restart. Reopen both
  files after each case. Do not repeat an already successful load.
- Pause a restart after taking the intent but before reading either
  stage. Submit another edit and restart the pod. Require the original
  bytes until readiness, then the new edit on the next pass. Inject
  a watch failure and failed removal. Require one replacement process
  and no stranded request. Check rejection and no-op separately.
- Extend `staging_test.go`, `disruptions_test.go` and `turn_test.go`.
  Observe the files as they appear. Reading only the final directory
  would miss two writes to the same name. Try restart before reboot,
  manual approval followed by another edit, a held turn, a failed
  final stage, a claim conflict and a demotion. Check requests and
  Node mutations through `kubernetes/apiservertest`. Count zero or
  one intent and verify which inputs it covers.
- From `liken/` run `go test -race -count=1 ./machine ./cluster ./init ./machine-operator`
  and `make test`. In the [upgrade drill](110a-test-boot-and-upgrade-recovery.md)
  apply a harmless additive driver edit, then a boot-only edit on a
  Manual node. Observe a live change with no reboot, a pending edit,
  one approved turn and recovery on the previous release. Stop if a
  newer document is proven, an approval is reused for a different
  request or an older boot cannot recover.

Update the manual's change and approval examples and regenerate user
skills. The milestone will finish with a single action decision and
exact live-load proof. Rolling back the binary will leave the same
stores and request formats. It will also restore the old race, so
pause live edits before rolling back and check pending changes after
rejoin.

Run the cluster operator tests for grant changes and repeat the
mixed-version drill with a leadership change. Close each case in
its fixing commit after its regression passes. We can stop here
without converting the other document stores.
