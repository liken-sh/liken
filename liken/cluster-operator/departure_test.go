package main

import (
	"slices"
	"testing"

	"github.com/liken-sh/liken/liken/api"
	"github.com/liken-sh/liken/liken/cluster"
	"github.com/liken-sh/liken/liken/disruption"
	"github.com/liken-sh/liken/liken/machine"
)

func TestDepartingLeaderStillVotes(t *testing.T) {
	for _, tc := range []struct {
		name    string
		role    api.Role
		current api.ConditionStatus
		want    int
	}{
		{"before reboot", api.RoleLeader, api.ConditionTrue, 1},
		{"follower awaiting cleanup", api.RoleFollower, api.ConditionFalse, 1},
		{"clean follower", api.RoleFollower, api.ConditionTrue, 2},
	} {
		t.Run(tc.name, func(t *testing.T) {
			machines, renewals := rolloutInputs(
				rolloutEntry{"node-1", api.PhaseUpdatePending, fresh, true, -1},
				rolloutEntry{"node-2", api.PhaseReady, fresh, false, -1},
				rolloutEntry{"node-3", api.PhaseReady, fresh, false, -1},
				rolloutEntry{"node-4", api.PhaseUpdatePending, fresh, true, -1},
			)
			machines[3].Status.Role = tc.role
			machines[3].Status.Conditions = api.SetCondition(machines[3].Status.Conditions, api.Condition{Type: "NodeCurrent", Status: tc.current}, passTime)
			c := labCluster(2)
			c.Spec.Leaders = []string{"node-1", "node-2", "node-3"}
			r := decideFor(machines, renewals, heartbeatTrust{}, c, "", passTime)
			if len(r.grant) != tc.want {
				t.Errorf("grants %v, want %d", r.grant, tc.want)
			}
		})
	}
}

func TestDepartingLeaderAndExistingTurns(t *testing.T) {
	for _, tc := range []struct {
		name, version string
		granted       bool
	}{
		{"regrant", "old", false},
		{"pending confirmation", "", false},
		{"grant missing entry", "", true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			machines, renewals := rolloutInputs(
				rolloutEntry{"node-1", api.PhaseUpdating, fresh, false, fresh},
				rolloutEntry{"node-4", api.PhaseUpdatePending, fresh, true, -1})
			machines[1].Status.Role = api.RoleLeader
			c := labCluster(2)
			c.Status.RebootTurns = []cluster.RebootTurn{{Machine: "node-1"}}
			if tc.granted {
				machines[1].Status.Conditions = api.SetCondition(machines[1].Status.Conditions, api.Condition{Type: machine.RebootApprovedCondition, Status: api.ConditionTrue}, passTime)
			} else {
				c.Status.RebootTurns = append(c.Status.RebootTurns, cluster.RebootTurn{Machine: "node-4", MachineResourceVersion: tc.version, Disruptions: []string{disruption.OwnName("node-4")}})
			}
			r := decideFor(machines, renewals, heartbeatTrust{}, c, "", passTime)
			if slices.Contains(r.grant, "node-4") || slices.Contains(r.confirm, "node-4") || (tc.granted && len(r.turns) > 1) {
				t.Errorf("overlapping leader turns: %+v", r)
			}
		})
	}
}

func TestDepartingFactsUnreadable(t *testing.T) {
	machines, leases := rolloutInputs(
		rolloutEntry{"node-1", api.PhaseUpdatePending, fresh, true, -1},
		rolloutEntry{"node-4", api.PhaseUnknown, fresh, false, fresh},
	)
	m := &machines[1]
	m.Status.Conditions = api.SetCondition(m.Status.Conditions, api.Condition{Type: "NodeCurrent", Status: api.ConditionFalse, Reason: "DemotionPending"}, passTime)
	m.Status.Conditions = api.SetCondition(m.Status.Conditions, api.Condition{Type: "FactsPublished", Status: api.ConditionFalse, Reason: "FactsUnreadable"}, passTime)
	c := labCluster(2)
	c.Status.RebootTurns = []cluster.RebootTurn{{Machine: "node-4"}}
	r := decideFor(machines, leases, heartbeatTrust{}, c, "", passTime)
	if len(r.grant) > 0 {
		t.Fatalf("granted %v during unresolved demotion, turns: %+v", r.grant, r.turns)
	}
}

func TestOrdinaryFollowerNodeMissing(t *testing.T) {
	machines, leases := rolloutInputs(
		rolloutEntry{"node-1", api.PhaseUpdatePending, fresh, true, -1},
		rolloutEntry{"node-4", api.PhaseReady, fresh, false, -1},
	)
	m := &machines[1]
	m.Status.Role = api.RoleFollower
	m.Status.Conditions = api.SetCondition(m.Status.Conditions, api.Condition{Type: "NodeCurrent", Status: api.ConditionTrue, Reason: "NodeMatchesRole"}, passTime)
	m.Status.Conditions = api.SetCondition(m.Status.Conditions, api.Condition{Type: "NodeObserved", Status: api.ConditionFalse, Reason: "NodeNotFound"}, passTime)
	c := labCluster(2)
	r := decideFor(machines, leases, heartbeatTrust{}, c, "", passTime)
	if len(r.grant) == 0 {
		t.Fatalf("refused despite no departure: %+v", r.waits)
	}
}
