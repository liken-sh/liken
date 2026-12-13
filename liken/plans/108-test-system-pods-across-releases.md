# 108, Test system pods across releases

Milestone 108. Proposed on 2026-12-13. Nothing is built.

A follower can boot a new release before a leader publishes its pod
templates. A pod recreated on an older machine can get a newer
template. The node supplies the image in both cases. In the
[recorded failure](open-problems/system-pods-lag-the-booted-release.md),
a new binary expected a mount that its pod lacked. The rollout stopped
before a leader could supply it. [Milestone 54](completed/54-system-pod-template-lag.md)
fixed that case.

## What contributors will check

`liken/AGENTS.md` will ask anyone changing a system pod or the binary
it runs to check both combinations against the previous published
release. Review mounts, arguments, environment, configuration and
permissions together. Explain how the pod will start, keep the rollout
moving and apply the change once the versions match. If a new
requirement would break either combination, stage it across releases.
For example, ship a new mount before a binary requires it.

This is a rule for developing and testing releases. The running
cluster will keep its current image tags, scheduling and reboot rules.
A versioned image reference can leave a machine unable to start its
own operator when the image is absent. Static pods would also require
a new way to supply credentials. Neither change is part of this work.

## What the drill will prove

The `dev-cluster-drills` skill will point contributors to a repeatable
QEMU test under `liken/dev-cluster/` for changes to this contract.
It will extend the cross-version upgrade procedure. The single-node
smoke tests will stay as they are.

1. Start the lab fleet on the previous published release. Keep both
   releases in the catalog. Before setting the target, set the leaders
   and `node-5` to `Manual`. Check that no approval or turn is
   outstanding. Leave `node-4` on `Auto` to upgrade first.
2. While the leaders still run the baseline, verify that the upgraded
   follower runs the candidate image in a pod with the old template.
   Exercise the changed behavior. A feature may wait for a pod refresh,
   but the operator must keep renewing its Lease and reporting status.
   Verify that `node-4` releases its turn.
3. Return `node-2` to `Auto` so `node-1` keeps serving the forwarded
   API during the leader upgrade. Watch the DaemonSet and its pod
   template advance and the steward replace the stale pod on `node-4`.
   Verify that the pending work finishes without a manual patch.
4. While `node-5` still runs the baseline, delete its machine-operator
   pod once. Verify that its replacement runs the old image with
   the new template and renews the Lease without a reboot. Exercise
   the changed behavior again.
5. Release the remaining machines. Verify that every machine reaches
   the target and becomes Ready without further intervention. Restore
   the original reboot policies and clean up the lab on every exit.

Start watches before each transition. Give every wait a deadline
and save the last observed state on failure. Record the machine's
boot time and release, the pod UID and `liken.sh/os-version` annotation,
and the running container's image ID. Check the ID against the build
for that node. The machine operator also logs its binary version
at startup. The shared `:installed` tag cannot identify the build.
A run that misses either combination cannot pass.

For a change to another system pod, exercise that pod too. For a
movable cluster operator, record the node that ran it and verify
that it can still grant the next turn. A working machine operator
alone cannot prove that.

Check the test with a lab build that needs a mount absent from the
baseline template. It must identify the blocked follower. Run again
with a compatible build and record both combinations and the finished
rollout. Keep this drill separate from the Go tests.
