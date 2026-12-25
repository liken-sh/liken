# 10, The conditions of a node that is off

Proposed on 2026-12-24. Nothing is built.

## The problem

Only the agent of a node writes the conditions of its `DatabaseCopy`. When
the machine or the agent stops, `Ready`, `SafeToRemove`, `SafeToEvict`, and
`CaughtUp` stay as they were, for as long as the machine is off. In the lab, a
script saw `Ready` as `True` from before a reboot.

`SafeToRemove` is the one that a person erases a disk for. An edit of the node
itself cannot make it wrong, because a mount waits until the API server has
the `False`. See [the node agent](completed/05-the-node-agent.md). But it also
depends on the other nodes. When one of the durable nodes that hold the data is
erased later, nobody corrects the object of the machine that is off. The manual
asks the person to erase one disk at a time, and says that the conditions of a
machine that is off are as old as its last report.

## The design

**`Ready`, `SafeToEvict`, and `CaughtUp`.** The operator will set them to
`Unknown` with the reason `AgentNotReady` while the agent of the node is not
ready, as the node controller of Kubernetes does for a `Node`. It will learn
that from a watch of the agent's pods and of the `Node` objects, with no timer.
The agent will write its own conditions again when it is back. The operator
needs the right to update `databasecopies/status` for this. Both can write at
the same time, so the operator will write only the version of the object that it
has judged.

**`SafeToRemove`.** It will stay `True` for a node that was drained and then
powered off on purpose, because the person acts on it after that. It will change
to `Unknown` only when the reason for it is gone. So the status will name the
durable copies that counted, each with a value that changes when that copy
starts again from nothing. The operator will compare them with the present
`DatabaseCopy` objects, their nodes, and `spec.durable`. The objects do not
have such a value today: a disk that was erased keeps its `DatabaseCopy`. That
is why this is not a small change.

## What reads the conditions today

`EvictionSafe` of the `Database` reads `SafeToEvict` of the only ready keeper,
and it counts a keeper as ready by its pod. Kubernetes marks the pod of a dead
node as not ready after about 40 seconds. So until then, `EvictionSafe` can come
from an old `True`. No choice of a node for a keeper reads these conditions, and
neither does the `PodDisruptionBudget`.

## What was set aside

- `Unknown` for `SafeToRemove` of each agent that is not ready. A crash and a
  power-off after a drain look the same, so a person could never act on it.
- A lease with a time for each copy. It would write to the API server all the
  time, for every copy.

## Verification

The tests will stop an agent and compare the object before and after, for a
drained node and for a crash. They will erase, relabel, and delete one of the
copies that counted while the machine is off. In the lab, a machine will lose
its power, and `kubectl wait --for=condition=Ready=Unknown` has to return.
