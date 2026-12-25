# 107, Drop the hand-written hardware labels

Proposed on 2026-12-25. Nothing is built.

[Plan 106](completed/106-hardware-labels.md) made `liken` label each
`Node` with its hardware. The device `DaemonSets` still honor the older
labels that a person wrote, such as `audio.liken.sh/sound-card: none`,
so that a cluster could upgrade `liken` and the operators in either
order. A later release will drop the older labels.

- **When.** After a release of `liken` that writes the new labels is out,
  and in the release notes of that later release. A cluster that
  upgrades its operators first gets its `Pending` pods back.
- **What goes.** The older expression in the node affinity of each
  `DaemonSet`, its paragraph in each install guide, and its part of the
  `operators` skill.
- **What needs an answer first.** The CEC guide of `equipment-operator`
  stops the pod on one node with `equipment.liken.sh/cec=none`, to check
  an adapter by hand. `liken` corrects an edited `liken.sh/cec`, so that
  check needs another way to stop the pod.
