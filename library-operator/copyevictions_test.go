package main

// What these tests read: how a pass replaces the stale copies of a store
// of two or more, through the Eviction API, one at a time, and only
// while the other copies have caught up.

import (
	"net/http"
	"slices"
	"strings"
	"testing"
	"time"
)

// A Catalog that asks for three copies of its catalog on a per-node
// class, seeded into the cluster.
func threeCopyCatalog(cluster *fakeCluster) *NamespaceCatalog {
	seedStorageClass(cluster, "per-node", perNodeProvisioner)
	catalog := seedCatalog(cluster, "house", "house")
	catalog.Spec.Storage.StorageClassName = "per-node"
	catalog.Spec.Storage.Replicas = 3
	return catalog
}

// One running copy in the cluster. A stale copy runs an older image, so
// its template differs from the one the pass builds. A copy that is not
// ready has a catchup container that is not ready.
func seedCopy(cluster *fakeCluster, catalog *NamespaceCatalog, index int, stale, ready bool) {
	image := testScannerImage
	if stale {
		image = "ghcr.io/example/library-operator:older"
	}
	pod := buildCatalogPod(catalog, index, 3, image, testCorrosionImage, testBusAddress, defaultTopicBase)
	applyGossip(pod.Metadata.Namespace, &pod.Metadata, &pod.Spec, defaultGossipSettings())
	if err := stampTemplateHash(&pod.Metadata, pod.Spec); err != nil {
		panic(err)
	}
	pod.Status.Phase = podRunning
	for _, container := range pod.Spec.InitContainers {
		pod.Status.InitContainerStatuses = append(pod.Status.InitContainerStatuses, ContainerStatus{Name: container.Name, Ready: true})
	}
	for _, container := range pod.Spec.Containers {
		pod.Status.ContainerStatuses = append(pod.Status.ContainerStatuses,
			ContainerStatus{Name: container.Name, Ready: ready || container.Name != catchupContainer})
	}
	pod.Status.Conditions = []PodCondition{{Type: podReady, Status: readyConditionStatus(ready)}}
	cluster.pods[pod.Metadata.Name] = pod
}

func readyConditionStatus(ready bool) string {
	if ready {
		return conditionIsTrue
	}
	return conditionIsFalse
}

// The budget of the catalog store as the disruption controller would
// write its status over the seeded copies.
func observedBudget(cluster *fakeCluster, catalog *NamespaceCatalog, healthy, allowed int32) {
	budget := buildStoreBudget(catalog, catalogStoreOf(catalog), 2)
	budget.Metadata.Generation = 1
	budget.Status = PodDisruptionBudgetStatus{ObservedGeneration: 1, CurrentHealthy: healthy, DesiredHealthy: 2,
		DisruptionsAllowed: allowed, ExpectedPods: 3}
	cluster.budgets["house/house-catalog"] = budget
}

// The copies a pass evicted, by name.
func evictedCopies(cluster *fakeCluster) []string {
	var names []string
	for _, request := range cluster.requests {
		if strings.HasPrefix(request, http.MethodPost) && strings.HasSuffix(request, "/eviction") {
			names = append(names, strings.Split(request, "/")[6])
		}
	}
	return names
}

func TestAPassEvictsOneStaleCopyAtATime(t *testing.T) {
	cases := []struct {
		name string
		// stale and ready name the state of copies 0, 1, and 2.
		stale, ready [3]bool
		healthy      int32
		allowed      int32
		evicted      []string
	}{
		{
			name: "three stale ready copies lose copy 2 alone", stale: [3]bool{true, true, true},
			ready: [3]bool{true, true, true}, healthy: 3, allowed: 1, evicted: []string{"house-catalog-2"},
		},
		{
			name: "copy 0 goes last", stale: [3]bool{true, true, false},
			ready: [3]bool{true, true, true}, healthy: 3, allowed: 1, evicted: []string{"house-catalog-1"},
		},
		{
			name: "nothing goes while a copy is behind", stale: [3]bool{true, false, true},
			ready: [3]bool{true, false, true}, healthy: 2, allowed: 0, evicted: nil,
		},
		{
			name: "a stale copy that is the only one behind goes", stale: [3]bool{false, true, false},
			ready: [3]bool{true, false, true}, healthy: 2, allowed: 0, evicted: []string{"house-catalog-1"},
		},
		{
			name: "two copies behind hold even the stale one", stale: [3]bool{false, true, false},
			ready: [3]bool{false, false, true}, healthy: 1, allowed: 0, evicted: nil,
		},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			cluster := newFakeCluster()
			catalog := threeCopyCatalog(cluster)
			for index := range 3 {
				seedCopy(cluster, catalog, index, c.stale[index], c.ready[index])
			}
			observedBudget(cluster, catalog, c.healthy, c.allowed)

			if _, err := testOperator(t, cluster).standCatalogPods(t.Context(), catalog, testNow); err != nil {
				t.Fatal(err)
			}

			if got := evictedCopies(cluster); !slices.Equal(got, c.evicted) {
				t.Errorf("evicted = %v, want %v", got, c.evicted)
			}
			for _, name := range c.evicted {
				if cluster.heldPod(name) != nil {
					t.Errorf("%s stands after its eviction", name)
				}
			}
			if got := cluster.countRequests(http.MethodDelete, "pods"); got != 0 {
				t.Errorf("pod deletes = %d, want none: a stale copy is evicted", got)
			}
		})
	}
}

// The pass writes the budget before it asks for any eviction, and the
// API server refuses an eviction under a budget its controller has not
// observed, so the stale copy stays until a later pass.
func TestTheBudgetStandsBeforeTheFirstEviction(t *testing.T) {
	cluster := newFakeCluster()
	catalog := threeCopyCatalog(cluster)
	for index := range 3 {
		seedCopy(cluster, catalog, index, true, true)
	}

	if _, err := testOperator(t, cluster).standCatalogPods(t.Context(), catalog, testNow); err != nil {
		t.Fatal(err)
	}

	budget := slices.IndexFunc(cluster.requests, func(request string) bool {
		return strings.HasPrefix(request, "POST "+budgetsPath("house"))
	})
	eviction := slices.IndexFunc(cluster.requests, func(request string) bool { return strings.HasSuffix(request, "/eviction") })
	if budget < 0 || eviction < budget {
		t.Fatalf("requests = %v, want the budget's create before the eviction", cluster.requests)
	}
	if cluster.heldPod("house-catalog-2") == nil {
		t.Error("copy 2 is gone, want it kept while the budget is not observed")
	}
}

// A 429 leaves the copy where it stands, and the pass reports no error,
// because the next pass asks again.
func TestARefusedEvictionLeavesTheCopy(t *testing.T) {
	cluster := newFakeCluster()
	catalog := threeCopyCatalog(cluster)
	for index := range 3 {
		seedCopy(cluster, catalog, index, true, true)
	}
	observedBudget(cluster, catalog, 3, 0)

	pods, err := testOperator(t, cluster).standCatalogPods(t.Context(), catalog, testNow)

	if err != nil {
		t.Fatal(err)
	}
	if cluster.heldPod("house-catalog-2") == nil || pods[2] == nil {
		t.Error("copy 2 is gone after a refused eviction, want it kept")
	}
}

// A request the server refuses ends the stand with that error: the read
// of a copy, and an eviction refused with something other than a 429.
func TestTheReplacementReportsWhatTheServerRefuses(t *testing.T) {
	cases := []struct {
		name   string
		broken string
	}{
		{name: "the read of a copy", broken: "GET " + podsPath("house") + "/house-catalog-1"},
		{name: "the eviction", broken: "POST " + podsPath("house") + "/house-catalog-2/eviction"},
		{name: "the read of the budget", broken: "GET " + budgetsPath("house") + "/house-catalog"},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			cluster := newFakeCluster()
			catalog := threeCopyCatalog(cluster)
			for index := range 3 {
				seedCopy(cluster, catalog, index, true, true)
			}
			observedBudget(cluster, catalog, 3, 1)
			cluster.broken[c.broken] = http.StatusInternalServerError

			if _, err := testOperator(t, cluster).standCatalogPods(t.Context(), catalog, testNow); err == nil {
				t.Error("the stand reports no error, want the server's refusal")
			}
		})
	}
}

// A copy that is gone by the time the pass evicts it is taken.
func TestAnEvictionOfAPodAlreadyGoneIsTaken(t *testing.T) {
	cluster := newFakeCluster()

	evicted, err := EvictPod(t.Context(), testOperator(t, cluster).client, "house", "house-catalog-2")

	if err != nil || !evicted {
		t.Errorf("evicted = %v, err = %v, want the eviction taken", evicted, err)
	}
}

// A copy on its way out counts as not ready, so a stale copy beside it
// waits until the replacement stands.
func TestACopyBeingDeletedHoldsTheEvictions(t *testing.T) {
	cluster := newFakeCluster()
	catalog := threeCopyCatalog(cluster)
	for index := range 3 {
		seedCopy(cluster, catalog, index, index != 1, true)
	}
	cluster.pods["house-catalog-1"].Metadata.DeletionTimestamp = "2026-08-29T11:59:00Z"
	observedBudget(cluster, catalog, 2, 0)

	if _, err := testOperator(t, cluster).standCatalogPods(t.Context(), catalog, testNow); err != nil {
		t.Fatal(err)
	}

	if got := evictedCopies(cluster); len(got) != 0 {
		t.Errorf("evicted = %v, want none while copy 1 is deleted", got)
	}
}

// The kubelet's Ready condition decides, as it does for the API server and
// the budget. A copy whose containers each read ready while the condition
// is False, such as one the kubelet marks not ready as it stops, holds the
// replacement of the others.
func TestACopyWhoseReadyConditionIsFalseHoldsTheEvictions(t *testing.T) {
	cluster := newFakeCluster()
	catalog := threeCopyCatalog(cluster)
	for index := range 3 {
		seedCopy(cluster, catalog, index, index != 1, true)
	}
	cluster.pods["house-catalog-1"].Status.Conditions = []PodCondition{{Type: podReady, Status: conditionIsFalse}}
	observedBudget(cluster, catalog, 2, 0)

	if _, err := testOperator(t, cluster).standCatalogPods(t.Context(), catalog, testNow); err != nil {
		t.Fatal(err)
	}

	if got := evictedCopies(cluster); len(got) != 0 {
		t.Errorf("evicted = %v, want none while copy 1 is not Ready", got)
	}
}

// A copy the scheduler cannot place is left out of the copies that hold
// the replacement, as the budget leaves it out, so a release does not
// stop for good on a copy that never runs. A Catalog whose budgets are
// suspended has its stale copies replaced whatever the others' state.
func TestTheReplacementSkipsWhatTheBudgetSkips(t *testing.T) {
	cases := []struct {
		name    string
		suspend bool
		refused bool
		pending bool
		evicted []string
	}{
		{name: "a copy behind holds the replacement", evicted: nil},
		{name: "a copy the scheduler cannot place does not", refused: true, evicted: []string{"house-catalog-2"}},
		{name: "suspended budgets do not wait for a copy behind", suspend: true, evicted: []string{"house-catalog-2"}},
		// Suspension drops the readiness gate alone: the copy the last
		// pass evicted must run again before the next goes.
		{name: "suspended budgets still wait for a copy to run", suspend: true, pending: true, evicted: nil},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			cluster := newFakeCluster()
			catalog := threeCopyCatalog(cluster)
			for index := range 3 {
				seedCopy(cluster, catalog, index, index != 1, index != 1)
			}
			if c.refused {
				behind := cluster.pods["house-catalog-1"]
				behind.Status = PodStatus{Phase: podPending, Conditions: []PodCondition{{
					Type: podScheduled, Status: conditionIsFalse, Reason: podReasonUnschedulable,
					LastTransitionTime: testNow.Add(-time.Hour),
				}}}
			}
			if c.pending {
				cluster.pods["house-catalog-1"].Status = PodStatus{Phase: podPending}
			}
			if c.suspend {
				catalog.Metadata.Annotations = map[string]string{suspendBudgetsAnnotation: "replacing a node"}
			}
			observedBudget(cluster, catalog, 2, 1)
			// The budget leaves the copy that cannot be placed out of its
			// minimum, as the pass writes it.
			if c.refused {
				cluster.budgets["house/house-catalog"].Spec.MinAvailable = 1
			}

			if _, err := testOperator(t, cluster).standCatalogPods(t.Context(), catalog, testNow); err != nil {
				t.Fatal(err)
			}

			if got := evictedCopies(cluster); !slices.Equal(got, c.evicted) {
				t.Errorf("evicted = %v, want %v", got, c.evicted)
			}
		})
	}
}
