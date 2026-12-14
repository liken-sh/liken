# A departing leader can reboot alongside another leader

Open bug, recorded and reproduced by a unit test on 2026-12-14.

When you [replace a leader](../../docs/content/docs/guides/remove-nodes.md#1-if-the-machine-is-a-leader),
you promote its replacement before you remove the old leader from
`spec.leaders`. As soon as you remove that name, `cluster-operator`
can grant the departing leader and a remaining leader turns together
if the disruption budgets allow two machines down.

Four voting members of etcd need three votes. If both machines stop
before etcd removes the departing member, the two remaining votes
cannot form a majority. The test reproduced the grants. It ran
neither etcd nor a reboot.

## Evidence

- The [upgrade guide](../../docs/content/docs/guides/upgrade.md)
  promises one leader down at a time regardless of the budgets.
  The default limit of one machine hides this case.
- In `cluster-operator/rollout.go:199-208,291-307`, `decideRollout`
  counts an existing turn against the leader limit and queues a
  waiting leader based on `spec.leaders` alone. It uses that same
  list for regrants and grants missing a turn entry (lines 364-395).
- In lines 332-343 and 417-441, the departing machine gets a turn
  as a worker. It leaves `leaderBusy` false, so `limitRefusal` lets
  another leader through.
- As `machine-operator/demotion.go:3-17` explains, even after the
  machine boots as a follower, its `Node` can still have the control
  plane labels. Deleting that `Node` triggers k3s member removal.

## The reproduction

At `b673d51a1`, save this as `liken/cluster-operator/boot_review_test.go`.
From `liken/`, run
`go test -count=1 -run '^TestReviewDemotingLeaderStillVotes$' ./cluster-operator`.
The `decideFor` fixture gives the waiting machines approved requests
and sets the default budget from `labCluster(2)`. All four machines
report that they run as leaders, so at most one should get a turn.

```go
package main

import (
	"github.com/liken-sh/liken/liken/api"
	"testing"
)

func TestReviewDemotingLeaderStillVotes(t *testing.T) {
	machines, renewals := rolloutInputs(
		rolloutEntry{"node-1", api.PhaseUpdatePending, fresh, true, -1},
		rolloutEntry{"node-2", api.PhaseReady, fresh, false, -1},
		rolloutEntry{"node-3", api.PhaseReady, fresh, false, -1},
		rolloutEntry{"node-4", api.PhaseUpdatePending, fresh, true, -1},
	)
	machines[0].Status.Role = api.RoleLeader
	machines[1].Status.Role = api.RoleLeader
	machines[2].Status.Role = api.RoleLeader
	machines[3].Status.Role = api.RoleLeader
	c := labCluster(2)
	c.Spec.Leaders = []string{"node-1", "node-2", "node-3"}
	r := decideFor(machines, renewals, heartbeatTrust{}, c, "", passTime)
	if len(r.grant) > 1 {
		t.Errorf("concurrent grants to running leaders %v during demotion", r.grant)
	}
}
```

```text
--- FAIL: TestReviewDemotingLeaderStillVotes (0.00s)
    boot_review_test.go:23: concurrent grants to running leaders [node-4 node-1] during demotion
```

The test is not in the tree, because a failing test cannot land on
`main`.

## What a fix has to decide

What evidence lets the next leader take a turn? The rollout could
count both desired and reported leaders and keep the departing
machine under the limit until the operator reports cleanup complete.
That requires deciding whether `Node` deletion establishes enough
about membership. Alternatively, require confirmation that etcd has
removed the member and decide who can report it through Kubernetes.
Either rule has to cover existing turns, regrants and new grants.
