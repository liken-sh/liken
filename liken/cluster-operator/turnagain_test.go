package main

// These tests cover a machine that requests a turn again after
// cluster-operator reclaimed its grant. Its entry in
// status.rebootTurns stays, because one of the entry's Disruptions is
// still open.

import (
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/liken-sh/liken/liken/api"
	"github.com/liken-sh/liken/liken/cluster"
	"github.com/liken-sh/liken/liken/disruption"
)

// The entry stayed after the grant was reclaimed, because its request
// is still open. The rollout grants node-4 again in the same entry, at
// the Machine's current resourceVersion, and node-5 still waits for the
// budget.
func TestAMachineWhoseEntryOutlivedItsGrantIsGrantedAgain(t *testing.T) {
	machines, renewals := rolloutInputs(
		rolloutEntry{"node-4", api.PhaseUpdatePending, fresh, true, -1},
		rolloutEntry{"node-5", api.PhaseUpdatePending, fresh, true, -1},
	)
	machines = autoPolicy(atVersion7(machines))
	since := passTime.Add(-time.Minute)
	clusterDoc := withTurns(1, cluster.RebootTurn{Machine: "node-4", MachineResourceVersion: "6", Since: since,
		Disruptions: []string{"node-4.reboot-0c1e9a2b77b0"}})
	person := request("node-4.reboot-0c1e9a2b77b0", "node-4")
	person.Spec.Requester = "kubernetes-admin"

	r := decideRollout(machines, renewals, heartbeatTrust{}, clusterDoc, "", fleetRequests{disruptions: []disruption.Disruption{person}}, passTime)

	if !slices.Equal(r.grant, []string{"node-4"}) {
		t.Errorf("grants = %v, want node-4 again and not node-5", r.grant)
	}
	if len(r.turns) != 1 || r.turns[0].MachineResourceVersion != "7" || !r.turns[0].Since.Equal(since) {
		t.Errorf("turns = %+v, want node-4's entry at version 7, since %s", r.turns, since)
	}
}

// node-3 has held its grant for 20 minutes while it boots, so the
// rollout is stalled, and node-4 is not granted again even though its
// entry is still in status.rebootTurns.
func TestAStalledRolloutGrantsNoEntryAgain(t *testing.T) {
	machines, renewals := rolloutInputs(
		rolloutEntry{"node-3", api.PhaseBooting, fresh, false, 20 * time.Minute},
		rolloutEntry{"node-4", api.PhaseUpdatePending, fresh, true, -1},
	)
	machines = autoPolicy(atVersion7(machines))
	clusterDoc := withTurns(2, turnAt("node-3", "7"), cluster.RebootTurn{Machine: "node-4", MachineResourceVersion: "6",
		Since: passTime.Add(-time.Minute), Disruptions: []string{"node-4.machine-operator"}})

	r := decideRollout(machines, renewals, heartbeatTrust{}, clusterDoc, "",
		fleetRequests{disruptions: []disruption.Disruption{request("node-4.machine-operator", "node-4")}}, passTime)

	if len(r.grant) != 0 || !strings.Contains(r.waits["node-4"], "stalled") {
		t.Errorf("grants = %v and node-4 waits for %q; want none, for the stall", r.grant, r.waits["node-4"])
	}
}

// A turn granted again waits for the leader limit and the budgets as a
// first grant does. cluster-operator removes the entry of the machine
// that waits, because machine-operator would act on the entry, and the
// machine's request reports the wait. When the other machine is back,
// a later pass grants it a turn in a new entry, as it would a first
// request.
func TestATurnGrantedAgainWaitsForTheLeaderLimitAndTheBudget(t *testing.T) {
	cases := []struct {
		name    string
		machine string
		other   string
		limit   int
		waits   string
	}{
		{"a leader waits while the other leader is Lost", "node-1", "node-2", 2,
			"Another leader is out of service, and only one leader is out of service at a time"},
		{"a worker waits while a full budget counts another machine", "node-4", "node-3", 1,
			"The default budget allows 1 out of service, and node-3 is out"},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			machines, renewals := rolloutInputs(rolloutEntry{c.machine, api.PhaseReady, fresh, false, -1},
				rolloutEntry{c.other, api.PhaseLost, -1, false, -1})
			machines = autoPolicy(atVersion7(machines))
			clusterDoc := withTurns(c.limit, cluster.RebootTurn{Machine: c.machine, MachineResourceVersion: "6",
				Since: passTime.Add(-time.Minute), Disruptions: []string{c.machine + ".machine-operator"}})
			d := request(c.machine+".machine-operator", c.machine)
			q := fleetRequests{disruptions: []disruption.Disruption{d}, budgets: []disruption.Budget{budget("default", c.limit, nil)}}

			r := decideRollout(machines, renewals, heartbeatTrust{}, clusterDoc, "", q, passTime)
			_, granted := requestConditions(&d, &machines[0], r, r.turns)

			if len(r.grant) != 0 || len(r.turns) != 0 {
				t.Errorf("grants = %v and turns = %v while %s is Lost, want none", r.grant, turnNames(r.turns), c.other)
			}
			if granted.Status != api.ConditionFalse || granted.Reason != "AwaitingTurn" || granted.Message != c.waits {
				t.Errorf("Granted = %s %s %q, want False AwaitingTurn %q", granted.Status, granted.Reason, granted.Message, c.waits)
			}

			later := passTime.Add(time.Minute)
			machines[1].Status.Phase, renewals[c.other] = api.PhaseReady, later
			renewals[c.machine] = later
			clusterDoc.Status.RebootTurns = r.turns

			r = decideRollout(machines, renewals, heartbeatTrust{}, clusterDoc, "", q, later)

			if !slices.Equal(r.grant, []string{c.machine}) || len(r.turns) != 1 ||
				r.turns[0].MachineResourceVersion != "7" || !r.turns[0].Since.Equal(later) {
				t.Errorf("grants = %v and turns = %+v once %s is back, want a fresh entry for %s at version 7, since %s",
					r.grant, r.turns, c.other, c.machine, later)
			}
		})
	}
}

// A leader whose entry stayed after its grant was reclaimed is granted
// again when its own entry is the only leader and the only machine
// that the budget counts.
func TestATurnGrantedAgainDoesNotWaitForItsOwnEntry(t *testing.T) {
	machines, renewals := rolloutInputs(
		rolloutEntry{"node-1", api.PhaseReady, fresh, false, -1},
		rolloutEntry{"node-2", api.PhaseReady, fresh, false, -1},
	)
	machines = autoPolicy(atVersion7(machines))
	clusterDoc := withTurns(1, cluster.RebootTurn{Machine: "node-1", MachineResourceVersion: "6",
		Since: passTime.Add(-time.Minute), Disruptions: []string{"node-1.machine-operator"}})

	r := decideRollout(machines, renewals, heartbeatTrust{}, clusterDoc, "",
		fleetRequests{disruptions: []disruption.Disruption{request("node-1.machine-operator", "node-1")}}, passTime)

	if !slices.Equal(r.grant, []string{"node-1"}) || r.waits["node-1"] != "" {
		t.Errorf("grants = %v and node-1 waits for %q, want node-1 granted again", r.grant, r.waits["node-1"])
	}
}

// Leader node-1 waits because leader node-2 is Lost, so
// cluster-operator removes node-1's entry. The budget of two then
// counts node-2 alone, so worker node-4 takes the room in the budget
// that node-1's entry used.
func TestAnEntryRemovedForTheLeaderLimitFreesItsPlaceInTheBudget(t *testing.T) {
	machines, renewals := rolloutInputs(
		rolloutEntry{"node-1", api.PhaseReady, fresh, false, -1},
		rolloutEntry{"node-2", api.PhaseLost, -1, false, -1},
		rolloutEntry{"node-4", api.PhaseReady, fresh, false, -1},
	)
	machines = autoPolicy(atVersion7(machines))
	clusterDoc := withTurns(2, cluster.RebootTurn{Machine: "node-1", MachineResourceVersion: "6",
		Since: passTime.Add(-time.Minute), Disruptions: []string{"node-1.machine-operator"}})
	q := fleetRequests{disruptions: []disruption.Disruption{request("node-1.machine-operator", "node-1"), request("node-4.machine-operator", "node-4")},
		budgets: []disruption.Budget{budget("default", 2, nil)}}

	r := decideRollout(machines, renewals, heartbeatTrust{}, clusterDoc, "", q, passTime)

	if !slices.Equal(r.grant, []string{"node-4"}) {
		t.Errorf("grants = %v, want node-4 in the place that node-1's entry held", r.grant)
	}
}
