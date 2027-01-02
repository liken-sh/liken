package main

// What these tests prove: what is left of the stores of an earlier release goes
// once the pods of this one run, and the claims with their rows stay.

import (
	"testing"
)

var oldClaims = []string{"house-catalog", "house-progress", "movies-catalog", "den-media-browser-catalog"}

func seedOldStores(cluster *fakeCluster) {
	for name, labels := range map[string]map[string]string{
		"house-catalog-0":     {scannerLabelKey: catalogLabelValue, oldStoreLabelKey: "catalog"},
		"house-progress-0":    {scannerLabelKey: progressLabelValue, oldStoreLabelKey: "progress"},
		"house-catalog-trial": {scannerLabelKey: catalogLabelValue},
	} {
		cluster.pods[name] = &Pod{Metadata: ObjectMeta{Name: name, Namespace: "house", Labels: labels}}
	}
	for _, name := range oldClaims {
		cluster.claims[name] = &PersistentVolumeClaim{Metadata: ObjectMeta{Name: name, Namespace: "house"}}
	}
}

func TestTheOldPodsGoOnceTheNewOnesRun(t *testing.T) {
	cases := []struct {
		name     string
		reporter func(*Pod)
		left     bool
	}{
		{name: "both run", reporter: func(*Pod) {}},
		{name: "the reporter is not ready", left: true,
			reporter: func(pod *Pod) { pod.Status.ContainerStatuses[0].Ready = false }},
		{name: "the reporter has not started", left: true, reporter: func(pod *Pod) { pod.Status = PodStatus{Phase: podPending} }},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			cluster := newFakeCluster()
			boundHouse(cluster)
			seedOldStores(cluster)
			catalog := cluster.catalogs["house"]
			cluster.pods["house-reporter"], cluster.pods["house-recorder"] = readyReporter(catalog), readyRecorderBesideAnOldClaim(catalog)
			c.reporter(cluster.pods["house-reporter"])

			testOperator(t, cluster).pass()

			for _, name := range []string{"house-catalog-0", "house-progress-0", "house-catalog-trial"} {
				if left := cluster.heldPod(name) != nil; left != c.left {
					t.Errorf("the pod %s is left: %v, want %v", name, left, c.left)
				}
			}
			if cluster.heldPod("house-reporter") == nil || cluster.heldPod("house-recorder") == nil {
				t.Error("the pass deleted a pod of this release")
			}
			for _, name := range oldClaims {
				if cluster.heldClaim(name) == nil {
					t.Errorf("the pass deleted the claim %s", name)
				}
			}
		})
	}
}

func readyRecorderBesideAnOldClaim(catalog *NamespaceCatalog) *Pod {
	return readyPod(buildRecorderPod(catalog, testDatabases(catalog).progress, true, testProgramsImage, testBusAddress,
		defaultTopicBase, defaultMediaTopicBase))
}

// The operator tells the recorder of the old claim, and the recorder tells the
// operator whether it waits.
func TestACatalogWhoseHistoryIsInAnOldStore(t *testing.T) {
	cases := []struct {
		name     string
		oldClaim bool
		waits    bool
		reason   string
	}{
		{name: "an old claim and no play", oldClaim: true, waits: true, reason: catalogReasonProgressNotImported},
		{name: "an old claim and plays", oldClaim: true, reason: catalogReasonStanding},
		{name: "no old claim", reason: catalogReasonStanding},
		// The recorder said this before the person deleted the claim, and the
		// one that replaces it starts at once.
		{name: "an old claim that a person deleted", waits: true, reason: catalogReasonStanding},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			cluster := newFakeCluster()
			catalog := seedCatalog(cluster, "house", "house")
			cluster.pods["house-reporter"], cluster.pods["house-recorder"] = readyReporter(catalog), readyRecorder(catalog)
			if c.oldClaim {
				cluster.claims["house-progress"] = &PersistentVolumeClaim{Metadata: ObjectMeta{Name: "house-progress", Namespace: "house"}}
				cluster.pods["house-recorder"] = readyRecorderBesideAnOldClaim(catalog)
			}
			o := testOperator(t, cluster)
			saidOnTheBus(t, o, c.waits)

			reconciledCatalogs(t, o, oneNamespace("house", catalog), nil, testNow)

			if ready := catalogConditionOf(t, cluster.heldCatalog("house"), catalogConditionReady); ready.Reason != c.reason {
				t.Errorf("Ready = %+v, want %s", ready, c.reason)
			}
			pod := cluster.heldPod("house-recorder")
			if pod == nil {
				t.Fatal("the pass replaced a recorder that has what it needs")
			}
			if waits := containerEnvironment(pod.Spec.Containers[0])[progressWaitsVariable] == "true"; waits != c.oldClaim {
				t.Errorf("%s = %v, want %v", progressWaitsVariable, waits, c.oldClaim)
			}
		})
	}
}

// Nobody writes these conditions any more, so they would stay as they were.
func TestTheOldConditionsLeaveTheStatus(t *testing.T) {
	for name, others := range map[string]int{"one Catalog": 0, "two Catalogs": 1} {
		t.Run(name, func(t *testing.T) {
			cluster := newFakeCluster()
			catalog := seedCatalog(cluster, "house", "house")
			for _, old := range []string{"CopiesCaughtUp", "GossipSecured", "ProgressInDatabase"} {
				catalog.Status.Conditions = append(catalog.Status.Conditions, Condition{Type: old, Status: ConditionTrue})
			}
			held := []*NamespaceCatalog{catalog}
			for range others {
				held = append(held, seedCatalog(cluster, "second", "house"))
			}

			reconciledCatalogs(t, testOperator(t, cluster), oneNamespace("house", held...), nil, testNow)

			if got := cluster.heldCatalog("house").Status.Conditions; len(got) != 1 || got[0].Type != catalogConditionReady {
				t.Errorf("conditions = %+v, want Ready alone", got)
			}
		})
	}
}
