package main

// What these tests read: the PodDisruptionBudget a pass stands over the
// durable copies of each store, from the copies it stands.

import (
	"net/http"
	"testing"
	"time"
)

// A copy as the pass stands it, with the scheduler's verdict on it
// written the given time before testNow, or none for a zero age.
func copyRefusedFor(name string, age time.Duration) *Pod {
	pod := &Pod{Metadata: ObjectMeta{Name: name, Namespace: "house"}}
	if age > 0 {
		pod.Status.Conditions = []PodCondition{{
			Type: podScheduled, Status: conditionIsFalse, Reason: podReasonUnschedulable,
			LastTransitionTime: testNow.Add(-age),
		}}
	}
	return pod
}

// The copies of one store, the first of which the scheduler has refused
// for the given time.
func copiesWithOneRefused(count int, refused time.Duration) []*Pod {
	pods := []*Pod{copyRefusedFor("house-catalog-0", refused)}
	for index := 1; index < count; index++ {
		pods = append(pods, copyRefusedFor(catalogStoreOf(housekeepingCatalog()).replicaName(index), 0))
	}
	return pods
}

func TestTheBudgetLetsOneCopyGoAtATime(t *testing.T) {
	cases := []struct {
		name    string
		pods    []*Pod
		suspend bool
		want    int // the minimum, or zero for no budget
	}{
		{name: "three copies", pods: copiesWithOneRefused(3, 0), want: 2},
		{name: "two copies", pods: copiesWithOneRefused(2, 0), want: 1},
		{name: "one copy", pods: copiesWithOneRefused(1, 0), want: 0},
		{name: "a copy refused for the grace", pods: copiesWithOneRefused(3, unplaceableGrace), want: 1},
		{name: "a copy refused a moment ago", pods: copiesWithOneRefused(3, time.Minute), want: 2},
		{name: "two copies, one refused for the grace", pods: copiesWithOneRefused(2, time.Hour), want: 0},
		{name: "suspended", pods: copiesWithOneRefused(3, 0), suspend: true, want: 0},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			cluster := newFakeCluster()
			catalog := housekeepingCatalog()
			if c.suspend {
				catalog.Metadata.Annotations = map[string]string{suspendBudgetsAnnotation: "a drain must take a copy"}
			}

			if err := testOperator(t, cluster).standStoreBudget(t.Context(), catalog, catalogStoreOf(catalog), c.pods, testNow); err != nil {
				t.Fatal(err)
			}

			budget := cluster.budgets["house/house-catalog"]
			if c.want == 0 {
				if budget != nil {
					t.Fatalf("budget = %+v, want none", budget.Spec)
				}
				return
			}
			if budget == nil {
				t.Fatal("the pass stood no budget")
			}
			if budget.Spec.MinAvailable != c.want || budget.Spec.UnhealthyPodEvictionPolicy != ifHealthyBudget {
				t.Errorf("spec = %+v, want minAvailable %d with IfHealthyBudget", budget.Spec, c.want)
			}
			if budget.Spec.Selector.MatchLabels[storeLabelKey] != catalogStoreLabelValue {
				t.Errorf("selector = %+v, want the store label", budget.Spec.Selector)
			}
			if len(budget.Metadata.OwnerReferences) != 1 || budget.Metadata.OwnerReferences[0].Kind != "Catalog" {
				t.Errorf("owners = %+v, want the Catalog", budget.Metadata.OwnerReferences)
			}
		})
	}
}

// A budget that stands is removed when the Catalog suspends its budgets,
// and a second pass over an unchanged store writes nothing.
func TestTheBudgetIsWrittenOnDivergenceAlone(t *testing.T) {
	cases := []struct {
		name       string
		suspend    bool
		wantWrites int
		wantBudget bool
	}{
		{name: "an unchanged store", wantWrites: 0, wantBudget: true},
		{name: "a suspended Catalog", suspend: true, wantWrites: 1, wantBudget: false},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			cluster := newFakeCluster()
			catalog := housekeepingCatalog()
			operator := testOperator(t, cluster)
			pods := copiesWithOneRefused(3, 0)
			if err := operator.standStoreBudget(t.Context(), catalog, catalogStoreOf(catalog), pods, testNow); err != nil {
				t.Fatal(err)
			}
			before := len(cluster.requests)
			if c.suspend {
				catalog.Metadata.Annotations = map[string]string{suspendBudgetsAnnotation: "a drain must take a copy"}
			}

			if err := operator.standStoreBudget(t.Context(), catalog, catalogStoreOf(catalog), pods, testNow); err != nil {
				t.Fatal(err)
			}

			writes := 0
			for _, request := range cluster.requests[before:] {
				if request[:len(http.MethodGet)] != http.MethodGet {
					writes++
				}
			}
			if writes != c.wantWrites {
				t.Errorf("writes = %d, want %d: %v", writes, c.wantWrites, cluster.requests[before:])
			}
			if got := cluster.budgets["house/house-catalog"] != nil; got != c.wantBudget {
				t.Errorf("budget present = %v, want %v", got, c.wantBudget)
			}
		})
	}
}

// A minimum that no longer matches the copies is written back.
func TestTheBudgetFollowsTheCopies(t *testing.T) {
	cluster := newFakeCluster()
	catalog := housekeepingCatalog()
	operator := testOperator(t, cluster)
	if err := operator.standStoreBudget(t.Context(), catalog, catalogStoreOf(catalog), copiesWithOneRefused(3, 0), testNow); err != nil {
		t.Fatal(err)
	}

	if err := operator.standStoreBudget(t.Context(), catalog, catalogStoreOf(catalog), copiesWithOneRefused(4, 0), testNow); err != nil {
		t.Fatal(err)
	}

	if got := cluster.budgets["house/house-catalog"].Spec.MinAvailable; got != 3 {
		t.Errorf("minAvailable = %d, want 3 for four copies", got)
	}
}

// A store on a class that is not per-node stands one copy, and no
// budget.
func TestNoBudgetStandsOnAClassThatIsNotPerNode(t *testing.T) {
	cluster := newFakeCluster()
	seedStorageClass(cluster, "local-path", "rancher.io/local-path")
	catalog := seedCatalog(cluster, "house", "house")
	catalog.Spec.Storage.StorageClassName = "local-path"
	catalog.Spec.Storage.Replicas = 3

	testOperator(t, cluster).reconcileCatalogs(t.Context(), oneNamespace("house", catalog), nil, nil, testNow)

	if len(cluster.budgets) != 0 {
		t.Errorf("budgets = %v, want none", sortedNames(cluster.budgets))
	}
}

// A read of the budget that the server refuses ends the stand with that
// error, and a write the server refuses does too.
func TestTheBudgetReportsWhatTheServerRefuses(t *testing.T) {
	cases := []struct {
		name     string
		broken   string
		standing bool
		copies   int
	}{
		{name: "the read", broken: "GET " + budgetsPath("house") + "/house-catalog", copies: 3},
		{name: "the create", broken: "POST " + budgetsPath("house"), copies: 3},
		{name: "the update", broken: "PUT " + budgetsPath("house") + "/house-catalog", standing: true, copies: 3},
		{name: "the delete", broken: "DELETE " + budgetsPath("house") + "/house-catalog", standing: true, copies: 1},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			cluster := newFakeCluster()
			catalog := housekeepingCatalog()
			// A standing budget of another minimum, which the pass updates
			// for three copies and deletes for one.
			if c.standing {
				cluster.budgets["house/house-catalog"] = buildStoreBudget(catalog, catalogStoreOf(catalog), 5)
			}
			cluster.broken[c.broken] = http.StatusInternalServerError

			err := testOperator(t, cluster).standStoreBudget(t.Context(), catalog, catalogStoreOf(catalog),
				copiesWithOneRefused(c.copies, 0), testNow)

			if err == nil {
				t.Error("the stand reports no error, want the server's refusal")
			}
		})
	}
}

// A conflict on a write is another writer's write of the same budget, so
// the stand reports no error and the next pass reads what that writer
// left.
func TestABudgetWriteThatMeetsAnotherWriterIsNoError(t *testing.T) {
	cases := []struct {
		name     string
		broken   string
		standing bool
	}{
		{name: "the create", broken: "POST " + budgetsPath("house")},
		{name: "the update", broken: "PUT " + budgetsPath("house") + "/house-catalog", standing: true},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			cluster := newFakeCluster()
			catalog := housekeepingCatalog()
			if c.standing {
				cluster.budgets["house/house-catalog"] = buildStoreBudget(catalog, catalogStoreOf(catalog), 5)
			}
			cluster.broken[c.broken] = http.StatusConflict

			err := testOperator(t, cluster).standStoreBudget(t.Context(), catalog, catalogStoreOf(catalog),
				copiesWithOneRefused(3, 0), testNow)

			if err != nil {
				t.Errorf("stand = %v, want no error on a conflict", err)
			}
		})
	}
}

// A copy above the count the Catalog now asks for still stands until the
// sweep takes it down, so the budget counts it. A minimum from the count
// asked for alone would let a drain take two copies while three stand.
func TestTheBudgetCountsACopyThatScalingDownHasNotTakenYet(t *testing.T) {
	cluster := newFakeCluster()
	catalog := housekeepingCatalog()
	standingCatalogCopies(cluster, catalog, 3)

	if err := testOperator(t, cluster).standStoreBudget(t.Context(), catalog, catalogStoreOf(catalog),
		copiesWithOneRefused(2, 0), testNow); err != nil {
		t.Fatal(err)
	}

	if got := cluster.budgets["house/house-catalog"].Spec.MinAvailable; got != 2 {
		t.Errorf("minAvailable = %d, want 2 while three copies stand", got)
	}
}
