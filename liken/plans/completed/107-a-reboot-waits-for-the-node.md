# 107, A reboot waits for the Node

Milestone 107. Proposed and built on 2026-12-13.

Before this change, a test gave `machine-operator` a reboot turn
and a 500 response when it read the Node. The operator requested
the reboot without trying to evict any pods. A single API error
could take down pods that a `PodDisruptionBudget` protected.

## When to wait

Every ordinary reboot on a granted turn will require a successful
Node read in that pass. This includes a reboot that a person requests
and one that applies a staged change. If the read fails, the operator
will keep the change pending. It will neither claim the turn for that
reboot nor write a reboot intent. It will leave any cordon in place.
An existing hold will stay in force, and the operator will give no
new requester a signal that the drain has finished.

The affected convergence condition will say `Draining` and explain
that the operator could not read the Node. Checking before the claim
matters because the claim itself can publish `RebootRequested`. The
Machine's `NodeObserved` condition will report whether the read
succeeded on this pass. It will carry the current generation and
will be informational so it cannot change the fleet’s disruption
budget by itself. Conditions that depend on the Node will keep
their previous values and `observedGeneration`. The manual will
explain how to tell which pass supplied those values.

A timeout or server error will use the operator's existing retry
schedule. A missing Node, whether absent from the watch or from a
direct read, will wait for the Node watch to report its return.
On the next pass the operator will check the turn again. If the
machine still has its turn and the read succeeds, the usual drain
and hold rules will apply. A requester working on an already drained
Node must be able to finish without its pod being evicted.

The five-minute limit on waiting for pods will still run from the
recorded start of the drain. A failed read will neither start that
clock nor reset it. Even after the limit expires the operator must
read the Node successfully before proceeding. Standalone machines,
k3s restarts and reboot approval policy will keep their current rules.

## Why demotion needs no exception

A 404 cannot tell the operator who deleted a Node. Demotion already
has its own reboot path. After reading the stale leader labels and
securing its turn, `carryOutDemotion` writes the reboot intent before
deleting the Node by UID. Deletion can terminate the operator pod.
The machine can then reboot and register as a follower without
another pass through the ordinary gate. The intent lives on tmpfs
and will still be lost on power failure.

## How to check it

Replace the test that expects a reboot on a failed read. Cover a
timeout, a 500, a 404 and a missing watched Node. Check both an
explicit reboot and a staged change. Verify the reported conditions,
no reboot intent and no eviction. Repeat with an expired drain and
both an existing hold and a new request for a hold. Restore
the Node and check both a retained turn and a revoked turn.

On the QEMU lab fleet, fail one Node read during an approved reboot.
Verify that the boot ID stays the same until a successful read and
that the drain respects a pod's budget. Separately demote a leader
and verify that it registers again as a follower.

## What the tests showed

After a direct read failed, an unrelated event could wake the
operator while its watch still held an older Node. With an expired
drain that was enough to reboot. The operator now remembers the
result of the direct read across passes until the watch catches up.

On the QEMU lab fleet a test build failed one Node read on a granted
turn. The Machine reported `NodeReadFailed`, then `NodeRead`. The
boot ID and pod UID stayed the same while the budget allowed no
evictions. Removing the budget let the machine reboot.

The first demotion drill exposed a separate startup failure. The
operator chose port 6443 from the image's original list of leaders
after k3s had started a follower on port 6444. Both the client and
the watches now use the role init recorded at boot. On a fresh fleet
we promoted a fourth machine, then demoted one of the original
leaders. It registered again with a new Node UID and no leader labels.
