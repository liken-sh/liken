package main

import (
	"errors"
	"slices"
	"strings"
	"testing"
	"testing/synctest"

	apps "k8s.io/api/apps/v1"
	core "k8s.io/api/core/v1"
	policy "k8s.io/api/policy/v1"
	meta "k8s.io/apimachinery/pkg/apis/meta/v1"

	"github.com/liken-sh/liken/kubernetes/conditions"
	"github.com/liken-sh/liken/sqlite-operator/sqlite"
)

func checkTestSchema(accepted, proposed string) error {
	if !strings.HasPrefix(proposed, accepted) || proposed == "invalid" {
		return errors.New("cannot drop a table")
	}
	return nil
}

func example() sqlite.Database {
	d := sqlite.Database{TypeMeta: meta.TypeMeta{APIVersion: "sqlite.liken.sh/v1alpha1", Kind: "Database"}, ObjectMeta: meta.ObjectMeta{Name: "example", Namespace: "test", UID: "id", Generation: 1}}
	d.Spec.Schema = "CREATE TABLE t (id TEXT PRIMARY KEY NOT NULL);"
	return d
}

func node(name, pool string) core.Node {
	return core.Node{TypeMeta: meta.TypeMeta{APIVersion: "v1", Kind: "Node"}, ObjectMeta: meta.ObjectMeta{Name: name, Labels: map[string]string{"pool": pool}}}
}

func condition(t *testing.T, d sqlite.Database, key string) conditions.Condition {
	t.Helper()
	c, ok := conditions.Find(d.Status.Conditions, key)
	equal(t, ok, true)
	return c
}

func TestSchemaRefusalKeepsTheAcceptedSchema(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		d := example()
		a := startControl(t, d, node("a", "x"))
		got := only[sqlite.Database](t, a, "databases")
		equal(t, got.Status.Schema, d.Spec.Schema)
		got.Generation++
		got.Spec.Schema = "invalid"
		a.change("databases", got)
		got = only[sqlite.Database](t, a, "databases")
		equal(t, got.Status.ObservedGeneration, int64(2))
		equal(t, got.Status.Schema, d.Spec.Schema)
		c := condition(t, got, "SchemaAccepted")
		equal(t, c.Status, conditions.False)
		equal(t, strings.Contains(c.Message, "cannot drop a table"), true)
		equal(t, slices.Contains(a.reasons(), "SchemaRejected"), true)
		equal(t, *only[apps.Deployment](t, a, "deployments").Spec.Replicas, int32(1))
	})
}

func TestNoKeeperBeforeFirstAcceptance(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		d := example()
		d.Spec.Schema = "invalid"
		a := startControl(t, d, node("a", "x"))
		equal(t, len(a.all("deployments")), 0)
		equal(t, only[sqlite.Database](t, a, "databases").Status.Schema, "")
	})
}

// TestARepairHoldsUpTheDrainOfItsDatabase has a third keeper, so that enough of
// them are ready.
func TestARepairHoldsUpTheDrainOfItsDatabase(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		d := example()
		a := startControl(t, d, node("a", "x"), node("b", "x"), node("c", "x"))
		a.ready(only[apps.Deployment](t, a, "deployments"), "a", "b")
		safe := func() string { return condition(t, only[sqlite.Database](t, a, "databases"), "EvictionSafe").Reason }
		report := func(database sqlite.Database, reason string) {
			a.change("databasecopies", aCopy(database, "c", sqlite.DatabaseCopyStatus{Conditions: []sqlite.Condition{
				{Type: sqlite.SafeToEvict, Status: conditions.False, Reason: reason}}}))
		}
		equal(t, safe(), "SpareKeeperReady")
		report(d, "NotHeldElsewhere")
		equal(t, safe(), "SpareKeeperReady")
		report(d, sqlite.Repairing)
		equal(t, safe(), "CopyRepairing")
		report(d, "NotHeldElsewhere")
		equal(t, safe(), "SpareKeeperReady")

		other := d
		other.Name, other.UID = "other", "other"
		report(other, sqlite.Repairing)
		equal(t, safe(), "SpareKeeperReady")
	})
}

func TestKeeperDrain(t *testing.T) {
	for _, tc := range []struct {
		nodes          int
		shortage, safe conditions.Status
	}{
		{2, conditions.False, conditions.True}, {1, conditions.True, conditions.False},
	} {
		t.Run(string(rune('0'+tc.nodes)), func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				nodes := []core.Node{node("a", "x"), node("b", "x")}
				a := startControl(t, example(), nodes[:tc.nodes]...)
				deployment := only[apps.Deployment](t, a, "deployments")
				a.ready(deployment, []string{"a", "b"}[:tc.nodes]...)
				nodes[0].Spec.Unschedulable = true
				a.change("nodes", nodes[0])
				equal(t, *only[apps.Deployment](t, a, "deployments").Spec.Replicas, int32(tc.nodes))
				budget := only[policy.PodDisruptionBudget](t, a, "poddisruptionbudgets")
				equal(t, budget.Spec.MaxUnavailable.IntValue(), 1)
				equal(t, *budget.Spec.UnhealthyPodEvictionPolicy, policy.IfHealthyBudget)
				d := only[sqlite.Database](t, a, "databases")
				equal(t, d.Status.ReadyKeepers, int32(tc.nodes))
				equal(t, condition(t, d, "InsufficientNodes").Status, tc.shortage)
				equal(t, condition(t, d, "EvictionSafe").Status, tc.safe)
				a.ready(deployment, []string{"a", "b"}[2-tc.nodes+1:][:tc.nodes-1]...)
				equal(t, condition(t, only[sqlite.Database](t, a, "databases"), "EvictionSafe").Status, conditions.False)
				a.remove("nodes", nodes[0].Name)
				equal(t, *only[apps.Deployment](t, a, "deployments").Spec.Replicas, int32(tc.nodes-1))
			})
		})
	}
}

func TestBrokenSelectorReportsTheCauseAndPreservesKeepers(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		a := startControl(t, example(), node("a", "x"))
		dep := only[apps.Deployment](t, a, "deployments")
		d := only[sqlite.Database](t, a, "databases")
		d.Generation++
		d.Spec.Durable.NodeSelector = &meta.LabelSelector{MatchLabels: map[string]string{"invalid label": "x"}}
		a.change("databases", d)
		d = only[sqlite.Database](t, a, "databases")
		equal(t, condition(t, d, "Ready").Reason, "InvalidNodeSelector")
		equal(t, d.Status.ObservedGeneration, d.Generation)
		equal(t, only[apps.Deployment](t, a, "deployments").ResourceVersion, dep.ResourceVersion)
	})
}
