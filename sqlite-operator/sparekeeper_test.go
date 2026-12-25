package main

import (
	"slices"
	"strings"
	"testing"
	"testing/synctest"

	apps "k8s.io/api/apps/v1"
	core "k8s.io/api/core/v1"
	policy "k8s.io/api/policy/v1"

	"github.com/liken-sh/liken/kubernetes/conditions"
	"github.com/liken-sh/liken/sqlite-operator/sqlite"
)

// says sets why the copy of a node is not safe to evict.
func (a *controlAPI) says(d sqlite.Database, node, reason string) {
	a.change("databasecopies", aCopy(d, node, sqlite.DatabaseCopyStatus{Conditions: []sqlite.Condition{
		{Type: sqlite.SafeToEvict, Status: conditions.False, Reason: reason}}}))
}

// run has the keepers that the scheduler and the kubelet would show. The one of b
// is not ready.
func (a *controlAPI) run(t *testing.T, ready ...string) {
	keepers := only[apps.Deployment](t, a, "deployments")
	a.ready(keepers, ready...)
	waits := keeperOn(keepers, "b")
	waits.Status = core.PodStatus{}
	a.change("pods", waits)
}

// allowed is how many keepers can be evicted now, as the disruption controller counts.
func (a *controlAPI) allowed(t *testing.T, ready int) int {
	keepers := int(*only[apps.Deployment](t, a, "deployments").Spec.Replicas)
	most := only[policy.PodDisruptionBudget](t, a, "poddisruptionbudgets").Spec.MaxUnavailable.IntValue()
	return max(0, ready-max(0, keepers-most))
}

// TestADrainBesideACopyThatWaits has a full disk on b, where the file is damaged, and
// nobody looks for a week. The other nodes get their updates.
func TestADrainBesideACopyThatWaits(t *testing.T) {
	for _, tc := range []struct {
		name   string
		nodes  []string
		copies int32
		before []string // the ready keepers before the disk of b is full
		during []string // and when the Deployment has what it asks for
		drains int      // how many of them can go
		after  int      // and how many more after that one
	}{
		{"every node has a keeper", []string{"a", "b", "c"}, 3, []string{"a", "c"}, []string{"a", "c"}, 1, 0},
		{"a node without a keeper gets one", []string{"a", "b", "c"}, 2, []string{"c"}, []string{"a", "c"}, 1, 0},
		{"with five nodes", []string{"a", "b", "c", "d", "e"}, 5, []string{"a", "c", "d", "e"}, []string{"a", "c", "d", "e"}, 1, 0},
		{"no other node", []string{"b", "c"}, 2, []string{"c"}, []string{"c"}, 0, 0},
	} {
		t.Run(tc.name, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				d := example()
				d.Spec.Durable.Copies = tc.copies
				var nodes []core.Node
				for _, name := range tc.nodes {
					nodes = append(nodes, node(name, "x"))
				}
				a := startControl(t, d, nodes...)
				a.run(t, tc.before...)
				equal(t, a.allowed(t, len(tc.before)), 0) // b can be ready again in a moment.

				a.says(d, "b", sqlite.DamagedFileNotKept)
				equal(t, a.allowed(t, len(tc.before)) < len(tc.before), true) // The new keeper is not there yet.
				a.run(t, tc.during...)
				equal(t, a.allowed(t, len(tc.during)), tc.drains)
				// The new keeper makes a copy on a node that had none, so somebody is told.
				equal(t, slices.Contains(a.reasons(), "SpareKeeperAdded"), len(tc.during) > len(tc.before))
				says := condition(t, only[sqlite.Database](t, a, "databases"), "EvictionSafe")
				equal(t, says.Status == conditions.True, tc.drains > 0)
				equal(t, strings.HasSuffix(says.Message, ": b"), true)
				equal(t, strings.Contains(says.Message, "Wait"), false)
				a.run(t, tc.during[1:]...)
				equal(t, a.allowed(t, len(tc.during)-1), tc.after)

				// b becomes ready while the operator is down, and still one stays.
				equal(t, a.allowed(t, len(tc.during)+1) <= len(tc.during), true)
				a.says(d, "b", sqlite.Repairing)
				equal(t, only[policy.PodDisruptionBudget](t, a, "poddisruptionbudgets").Spec.MaxUnavailable.IntValue(), 1)
				equal(t, *only[apps.Deployment](t, a, "deployments").Spec.Replicas, tc.copies)
			})
		})
	}
}

// TestAnOldNumberOfKeepers has a watch that is behind the last write of the operator.
func TestAnOldNumberOfKeepers(t *testing.T) {
	d := example()
	for _, tc := range []struct {
		name            string
		seen, wrote     int32
		plan            keeperPlan
		replicas, might int32
	}{
		{"nothing written yet", 3, 0, keeperPlan{count: 3, stuck: 1}, 3, 2},
		{"more keepers that the watch does not show", 2, 3, keeperPlan{count: 3, stuck: 1}, 2, 1},
		{"fewer keepers that the watch does not show", 3, 2, keeperPlan{count: 3, stuck: 1}, 2, 1},
		{"no copy waits", 3, 3, keeperPlan{count: 3}, 3, 1},
	} {
		t.Run(tc.name, func(t *testing.T) {
			o := &operator{}
			if tc.wrote > 0 {
				o.wrote(d.UID, func(w *written) { w.replicas = tc.wrote })
			}
			current := keeperDeployment(&d, keeperPlan{count: tc.seen}, "example:v1")
			equal(t, o.replicas(&current), tc.replicas)
			equal(t, tc.plan.unavailable(o.replicas(&current)), tc.might)
		})
	}
}

// TestTheWarningNamesWhatACopyWaitsFor has one ready keeper, and another whose copy
// cannot catch up.
func TestTheWarningNamesWhatACopyWaitsFor(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		d := example()
		a := startControl(t, d, node("a", "x"), node("b", "x"))
		keepers := only[apps.Deployment](t, a, "deployments")
		a.ready(keepers, "a", "b")
		a.ready(keepers, "a")
		a.change("databasecopies", aCopy(d, "b", sqlite.DatabaseCopyStatus{Conditions: []sqlite.Condition{
			{Type: sqlite.CaughtUp, Status: conditions.False, Reason: "WaitingForDurableCopies", Message: "The copy waits for node-9"}}}))
		says := condition(t, only[sqlite.Database](t, a, "databases"), "EvictionSafe")
		equal(t, says.Status, conditions.False)
		equal(t, strings.HasSuffix(says.Message, "wait for: b (The copy waits for node-9)"), true)
	})
}
