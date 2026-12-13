# A reboot skips the drain on any failed Node read

Open bug, of medium priority. A unit test reproduced it on
2026-11-19. When machine-operator's read of the
`Node` fails on the pass that carries out an approved reboot, the
machine reboots without a drain. No `PodDisruptionBudget` protects its
workloads, and status reports a normal reboot.

The survey of 2026-09-11 in
[milestone 66](../completed/66-durability-and-safety.md) found this,
and [milestone 94](../completed/94-durability-and-safety-fixes-that-are-not-built.md)
held it until 2026-11-17. The fix rests on milestone 94's rule: when
the code cannot confirm a state, it must refuse or report, and never
act.

## The evidence

`disruptions.gate` (`machine-operator/disruptions.go`) calls
`gateThroughDrain` only when a reboot is requested, the conductor
granted a turn, and the Node read succeeded. On a timeout, a server error,
or any other read failure, it leaves `requestReboot` set. The comment
gives demotion as the reason, when there is no Node to cordon. The
condition does not distinguish that lifecycle state from an API error
on a node that still runs workloads.

A 500 or a timeout on one pass has the same effect: an approved reboot
skips eviction. The machine then follows its shutdown sequence without
the Eviction API, so no `PodDisruptionBudget` protects its workloads.
The convergence still reports the normal reboot-requested result, and
it reports no drain-read failure.
`TestAGrantedRebootWithNoNodeSkipsTheDrain`
(`machine-operator/disruptions_test.go:13`) asserts the skip on
purpose, with a server error as its input.

A unit test called the gate with a Node read error that names a 500
answer, a granted turn, and a convergence that requested a reboot,
through a fake API server that fails the test on any request. It
asserted that the gate holds the reboot, and failed with:

```
after a Node read that failed with 500, requestReboot is true, want the reboot held until the drain can run
```

The test is not in the tree, because a failing test cannot land on
`main`. It contradicts `TestAGrantedRebootWithNoNodeSkipsTheDrain`,
which the fix changes. This verifies only the gate's behavior. No live
eviction or reboot drill ran. The defect is the decision to skip the
drain, not the eviction step in `machine-operator/drain.go`.

## The decision

On 2026-12-13, [milestone 107](../107-a-reboot-waits-for-the-node.md)
settled the design. Every failed Node read will hold an ordinary
reboot on a granted turn, including a 404. Demotion will use its
own reboot intent. The bug remains open until the fix lands.
