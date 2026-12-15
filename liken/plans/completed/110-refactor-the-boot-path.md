# 110, Refactor the boot path one responsibility at a time

Milestone 110. Proposed on 2026-12-14. Milestones 110a through 110d
were built that day. On 2026-12-15 we built [110e1, preparation](110e1-prepare-the-flux-sync-transfer.md).
Built on 2026-12-15. [110e](110e-transfer-system-manifests.md) opens
the opt-in transfer in a separate build. The preparation release
`2026.12.15-001` is the minimum rollback target once retirement starts.
The other system manifests remain local.

## Release order

> [!WARNING]
> **Do not transfer system objects just because a leader upgraded.**
> A tag publishes a build. It cannot tell us which binary, pod
> template or fallback slot will run on any machine. A second tag
> alone will never authorize a transfer.

| Work | Earliest safe release | Stop if |
| --- | --- | --- |
| 110a | No OS release required. Capture the old behavior before moving code. | Either mixed combination was missed or recovery was unobserved. |
| 110b | Can ship with 110a. We recommend running this release before 110c. | The move changes a boot path, file, proof point or restart from the corrected baseline. |
| 110c | One release if the old slots and both pod templates still work. | An old reader could act on a new request or a new writer requires a missing reader. |
| 110d | One release using the existing mount, independently of 110c. | The pod needs a new mount. Ship it as optional first and keep the old owner until compatibility is proved. |
| 110e | Budget two OS releases. Ship support everywhere, then retire the local files and activate the elected writer. | Any running, fallback, joining or recoverable boot source can restore the old writer. |

**During a 110c upgrade keep the set of leaders fixed.** An older
cluster operator can still give two voting machines turns at once.
Wait for every machine to run the new release before editing the set.
Pause live driver edits before rolling back to the previous operator.

**Recommended rollout.** Run 110a on the baseline and candidate.
Ship 110b and observe a normal upgrade and rollback. Ship 110c and
110d in separate changes, repeating the drills for each. They have
no required release boundary between them. Keep 110e independent.

**Required compatibility checks.** Before publishing a change with
a prerequisite, record the supported upgrade sources, fallback
versions, new fields and mounts, how to detect readiness and how
far rollback remains possible in the release instructions. Exercise
a node that skipped the preparation release. If it cannot upgrade
directly, the rollout must stop before it stages the incompatible
change and name the intermediate release it needs. Put that check
and its test in the implementation. Do not rely on someone remembering
to read a plan. A missing test is not permission to proceed.

## Why split the work

A machine has to start Kubernetes before a pod can help it. It also
has to recover when that pod cannot start. We will keep `/liken` as
PID 1 and keep the files that let it boot without the API. We will
separate the work the host does once, the work it must keep doing
through a k3s restart, and the work Kubernetes can restart for it.

## How to use the plans

Start with the stopping points below, then follow the
linked plan in order. Each plan will list its own prerequisites.
A release boundary is required only where the plan says so.
For each new contract, test both sides together before removing
the older behavior. Keep the last complete implementation if an
experiment fails. A comparison that no one checks or a second
writer left running will not count as completing a transfer.

## Where the work is today

On an installed boot, `init/main.go` switches root and runs `/liken`
again. `prepareHost` prepares the machine once. The supervisor in
`init/host.go` starts watches once and keeps them across k3s exits.
k3s starts a `machine-operator` pod on each machine. One elected
`cluster-operator` coordinates the fleet.

`/liken` publishes observations in `/run/liken/facts`. The machine
operator reads them and writes requests in `/run/liken/operator`.
Those files last one boot. When the machine has a `machineState`
partition, `/var/lib/liken/machine` survives both reboot and a change
of OS slot. Each document there has its own candidate (`staged.yaml`)
and reusable copy (`proven.yaml`). The [store](../../machine/staging.go)
makes individual writes durable.

For a staged network edit with a fallback, the machine operator must
see the running manifest and this boot's Node through the API. Init
keeps the previous configuration available until that happens. The machine operator promotes an OS
release when its running slot and version match the trial. Image
imports have a separate readiness check. We will preserve these
distinctions when moving code and name each change to them separately.

## Five places we can stop

Each row will be a separately reviewable change with its own tests,
rollback and useful result. Each milestone will work with the other
components as they exist when work starts. No release will depend on
finishing the next row.

| Milestone | What will change | What we will have if we stop there |
| --- | --- | --- |
| [110a, Boot and upgrade recovery](110a-test-boot-and-upgrade-recovery.md) | Exercise both combinations of system pod image and template, an interrupted upgrade and fallback. This takes over milestone 108. | A repeatable check against the previous release, including evidence of which combinations ran. |
| [110b, Boot and supervision](110b-separate-boot-from-supervision.md) | Separate boot modes, host preparation and supervision inside `/liken`. | We can trace a boot or restart without following both lifetimes through one function. The move will preserve the corrected behavior and existing file formats. |
| [110c, Machine changes](110c-identify-each-machine-change.md) | Share the rules for live changes. Select one action per pass and report exactly which Machine a live load applied. | A later edit can no longer borrow an earlier load’s proof. The operator can finish staging before asking the host to act. |
| [110d, Live inventory](110d-move-live-inventory-to-the-machine-operator.md) | Keep early discovery on the host. Compare the two live views before retiring the duplicate host walk. | One operator observation will supply Machine status and device offers. A failed read will be distinguishable from an unplug. |
| [110e, System manifests](110e-transfer-system-manifests.md) | Transfer the Flux sync objects from per-leader auto-deploy files to the elected cluster operator. | One writer will own the pair. The cluster will retain an offline path to start and repair its operators. Other objects can stay where they are. |

## How we will decide to proceed

1. Before each change, reproduce the behavior that must survive it.
   Keep the Go fixtures with the domain they exercise. For a bug,
   start with the failing assertion in its open problem. Record the
   baseline revision, release pair and relevant observations.
2. Implement one milestone at a time. A review of a code move will
   not also have to approve a new recovery policy. Keep the manual,
   generated user skills and contributor guidance current with each
   visible change. Run `make -C liken test` for product changes.
3. Use the 110a drill for the affected paths before rolling out to a
   fleet. Compare the same observations with the baseline. Record
   what ran, what failed and what was skipped. An untested combination
   will remain unverified even if every node eventually became Ready.
4. If a machine cannot join, finish its turn, keep using its previous
   configuration or recover offline, stop the rollout. Save the
   evidence and exercise that milestone's recovery path. We will
   address the failure before adopting the release. The next
   milestone will never be the recovery procedure.

The image on a node and the pod template in the API can advance
independently. The two OS slots also share persistent state. We will
prefer changes that need no new mandatory mount, API field or disk
format. A new reader will have to work before its writer becomes
necessary. A rollout finishing once cannot prove an older slot can
still boot.

## Fix the bugs where the work belongs

On 2026-12-14 we assigned the boot review findings to the milestones
that change those paths. 110a supplies the baseline and the drills.
110b separated boot and supervision. 110c fixed staging, proof and
disruption turns. 110d moved live inventory to the machine operator.
110e will fix ownership of the Flux sync pair. Each milestone will
include its fixes even if we stop before the next one.

Review each behavior change separately from the code move. Agree on
the recovery decision, reproduce the failure, keep the regression test
with the fix and rerun the affected 110a cases. Record the intentional
difference and use the corrected behavior as the baseline for the move.
If a fix needs a compatibility step, apply the release gates above.
A baseline failure that blocks rollout must be fixed before rollout,
even if its owner would otherwise come later.

In the fixing commit remove each resolved case from its open problem.
Delete the document when the last case is fixed and update its links.
Record pending guest checks separately. A passing Go test cannot prove
what survived a power cut.

## What will stay separate

We will keep one binary on the host and one machine operator per node.
A new DaemonSet would need its own startup, status and recovery paths.
Moving the serial holder would disconnect devices on a pod restart.
Moving the only network recovery path would leave it waiting for the
connection it has to repair. We will keep the single child reaper,
the firmware actuator and the dependency checks in [the Makefile](../../Makefile).

[The console](../97-a-kubernetes-native-boot-console.md) and
[hardware watchdog](../98-init-holds-the-hardware-watchdog.md) remain
separate proposals. Neither will be required for this work. Network
proof, release deadlines and disk preflight are covered by 110b.

Each implementation will close its own milestone and update the links
here. The last implementation will close this overview. If we stop
earlier by design, we will record the stopping point and account for
the remaining proposals under the [plan rules](../../../plans/README.md).
