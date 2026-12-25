# A follower can miss a setting that it reads from a leader

Open bug, recorded on 2026-12-24. It happened in the QEMU lab on
2026-12-24, and two unit tests reproduced the parts of it that are in
liken on the same day.

A k3s agent reads some settings from a k3s server, once, when it
starts. `init` renders those settings only for a leader, because an
agent has no flag for them. When an edit of the `Cluster` changes such a
setting, every machine restarts k3s on its own turn, and followers get
their turns before leaders. So each follower asks a leader that still
runs the old configuration, and keeps the old value until its k3s
starts again. Nothing starts it again, because the follower now runs
the current document.

In the lab, `network-policy` was added to `spec.features` of a cluster
with one leader and four followers. After the rollout, a policy that
denies traffic held on the leader and on no follower. Each machine
reported the feature as `Active`, and the `Cluster` reported
`RolloutComplete`. After a reboot of the followers, the policy held on
every machine.

## Evidence

In k3s v1.37.4+k3s1:

- `pkg/server/handlers/handlers.go:174`: the server answers
  `/v1-k3s/config` with its own running configuration.
- `pkg/agent/config/config.go:693`: the agent sets `DisableNPC` from
  that answer.
- `pkg/executor/embed/embed.go:422`: the agent starts the network
  policy controller only when `DisableNPC` is false.
- `pkg/cli/cmds/server.go:557`: `disable-network-policy` is a flag of
  the server. The agent has none.

In liken:

- `k3sBootConfig` in `init/k3s.go` renders `disable-network-policy` in
  the leader's branch only.
- `decideRollout` in `cluster-operator/rollout.go` grants the oldest
  request first, and a worker before a leader among requests of the
  same second. `TestRolloutGrantsWorkersBeforeLeaders` checks that
  order.
- `actuateFeatures` in `init/features.go` reports an `Embedded` feature
  as `Active` because the document enables it. It does not check what
  k3s does.

In the lab's console logs, `Starting network policy controller` appears
after the restart of the leader, and in the log of no follower.

## Which settings have the fault

| Setting | What the agent does with it | State |
|---|---|---|
| `network-policy` | Starts the network policy controller | Seen in the lab |
| `registries.embedded` | Starts the embedded registry mirror (`config.go:539`, `pkg/agent/run.go:118`) | Read in the code only. `init` reports `status.registries.embedded` from the document (`init/registries.go`) |
| `servicelb` | `disable-cloud-controller` changes a kubelet flag and the address annotations of the Node (`config.go:692`, `pkg/daemons/agent/agent_linux.go:120`, `run.go:386`) | Read in the code only. The effect on a cluster is not measured |

Removing a setting has the same fault in the other direction. Removing
`network-policy` reboots each machine, and a follower that boots before
the leader starts the controller again.

`helm`, `traefik`, `metrics-server`, and `flux` act on leaders or as
workloads, and `iscsi` and `nfs` act on each machine alone. The agent
also reads the cluster's CIDRs and DNS settings from the server, but the
CRD refuses a change of those.

## The reproduction

The first test built a leader and a worker that both request a turn, in
a `Cluster` that enables `network-policy`, and called `decideRollout`.
It asserted that the leader gets the turn:

```
granted [node-4], want the leader node-1 first, because the follower node-4 reads the setting from it
```

The second test called `actuateFeatures` for a follower of a `Cluster`
that enables `network-policy`. It asserted that the state is not
`Active`:

```
a follower whose leader has not restarted yet reports [{Name:network-policy State:Active Message:}], want a state other than Active
```

The tests are not in the tree, because a failing test cannot land on
`main`.

## What a fix has to decide

May a follower wait for the leaders without a time limit? A leader with
the `rebootPolicy` `Manual` can keep the old configuration for weeks.
The follower then either waits and says so, or restarts and misses the
setting.

1. **The follower holds the setting until every leader runs it.** This
   is the recommended remedy. `reduceRetraction` in
   `machine-operator/retraction.go` already keeps one setting out of
   the document that a machine stages until a precondition holds. A
   follower would do the same for each setting in the table, until
   every leader's `Machine` reports the new value in `status.features`
   or `status.registries`. `init` writes those facts when the restarted
   k3s of the leader is ready. The follower does not ask for a turn
   before that, so the turns of the rollout need no new order. A
   follower that loses power during the wait boots the old value and
   still converges later. The held setting is not in its document, so
   its status does not report the setting as `Active`, and a condition
   names the leader that it waits for. It has to wait for every leader,
   because an agent can ask any of them. The operator already has
   permission to watch every `Machine`, and today it watches its own
   only.
2. **`cluster-operator` gives leaders their turns first**, as it does
   while the template of the system pods is older than the release.
   This is a smaller change, but it covers less. Workers go ahead when
   no leader can take a turn, so a `Manual` leader or a leader that is
   down still causes the fault. A follower that reboots for another
   reason applies its staged document before its turn. The status stays
   wrong in both cases.
3. **The follower compares after its start.** `init` would ask a leader
   for its configuration and restart k3s when the value differs. It
   needs a credential of k3s in `init`, and an event that says when to
   ask again, which k3s does not have.

## The drill that proves a fix

On a cluster with one leader and at least two followers, apply a policy
that denies traffic to a pod on each machine. Add `network-policy` to
`spec.features`, and wait for `RolloutComplete`. Check from another pod
that the traffic stops on each machine, and that
`Starting network policy controller` is in the k3s log of each machine
after its last start. Remove the feature, and check that traffic passes
on each machine. Repeat with the leader's `rebootPolicy` set to
`Manual`, and with a power cut of a follower before the leader's turn.
