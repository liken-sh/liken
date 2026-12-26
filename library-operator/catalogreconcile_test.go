package main

// What these tests read: what a pass does with a namespace's Catalog. It makes
// the two Databases, the reporter, the recorder, and the Catalog's own status,
// and it marks every Catalog Blocked when a namespace holds more than one.

import (
	"encoding/json"
	"net/http"
	"reflect"
	"slices"
	"strings"
	"testing"
)

// oneNamespace is the byNamespace map a pass builds for one namespace,
// so a test hands reconcileCatalogs the same shape.
func oneNamespace(namespace string, catalogs ...*NamespaceCatalog) map[string][]*NamespaceCatalog {
	return map[string][]*NamespaceCatalog{namespace: catalogs}
}

// The two pods run where the Databases keep their copies, because the rows are
// there already, and each mounts its Database alone.
func TestACatalogGetsAReporterAndARecorder(t *testing.T) {
	cluster := newFakeCluster()
	catalog := seedCatalog(cluster, "house", "house")
	catalog.Spec.Storage = DurableCopies{Copies: 2, NodeSelector: &LabelSelector{MatchLabels: map[string]string{"disk": "large"}},
		Tolerations: []Toleration{{Key: "storage", Operator: "Exists"}}}

	reconciledCatalogs(t, testOperator(t, cluster), oneNamespace("house", catalog), nil, testNow)

	for name, database := range map[string]string{"house-reporter": "house-catalog", "house-recorder": "house-progress"} {
		pod := cluster.heldPod(name)
		if pod == nil {
			t.Fatalf("the pass made no pod %s", name)
		}
		if !slices.Contains(pod.Metadata.OwnerReferences, catalogObjectOwner(catalog)) {
			t.Errorf("%s has the owners %+v, want the Catalog", name, pod.Metadata.OwnerReferences)
		}
		if len(pod.Spec.Volumes) != 1 || pod.Spec.Volumes[0].CSI.VolumeAttributes["database"] != database {
			t.Errorf("%s has the volumes %+v, want the Database %s", name, pod.Spec.Volumes, database)
		}
		if readOnly := pod.Spec.Containers[0].VolumeMounts[0].ReadOnly; readOnly != (name == "house-reporter") {
			t.Errorf("%s mounts its Database with readOnly %v", name, readOnly)
		}
		term := pod.Spec.Affinity.NodeAffinity.RequiredDuringSchedulingIgnoredDuringExecution.NodeSelectorTerms[0]
		if want := (LabelSelectorRequirement{Key: "disk", Operator: "In", Values: []string{"large"}}); !reflect.DeepEqual(term.MatchExpressions, []LabelSelectorRequirement{want}) {
			t.Errorf("%s runs on the nodes %+v, want those of the Database", name, term)
		}
		if !reflect.DeepEqual(pod.Spec.Tolerations, catalog.Spec.Storage.Tolerations) {
			t.Errorf("%s has the tolerations %+v, want those of the Database", name, pod.Spec.Tolerations)
		}
	}
	// The pods were created on this pass, so the kubelet has said nothing
	// about them.
	ready := catalogConditionOf(t, cluster.heldCatalog("house"), catalogConditionReady)
	if ready.Status != ConditionFalse || ready.Reason != catalogReasonPodPending {
		t.Errorf("Ready = %+v, want False with PodPending", ready)
	}
}

// saidOnTheBus is what the reporter and the recorder of the house say when they
// have their Databases.
func saidOnTheBus(t *testing.T, o *operator, waitsForImport bool) {
	t.Helper()
	o.handleBusMessage(catalogAvailabilityTopic(o.topicBase, "house"), []byte(availabilityOnline))
	report, err := json.Marshal(progressStoreReport{Database: "house-progress", WaitsForImport: waitsForImport})
	if err != nil {
		t.Fatal(err)
	}
	o.handleBusMessage(progressStoreTopic(o.topicBase, "house"), report)
}

// Ready names the first thing that a person can act on.
func TestTheReadyConditionOfACatalog(t *testing.T) {
	cases := []struct {
		name    string
		arrange func(t *testing.T, cluster *fakeCluster, o *operator)
		reason  string
		says    string
	}{
		{name: "everything runs", reason: catalogReasonStanding, says: "house-catalog and house-progress"},
		{name: "no sqlite-operator", reason: catalogReasonDatabasesNotServed, says: "Install sqlite-operator",
			arrange: func(_ *testing.T, cluster *fakeCluster, _ *operator) { cluster.noDatabases = true }},
		{name: "a Database that is not ready", reason: catalogReasonDatabaseNotReady, says: "No node has a copy yet",
			arrange: func(_ *testing.T, cluster *fakeCluster, _ *operator) {
				cluster.databaseMessage = "No node has a copy yet"
			}},
		{name: "a reporter that starts", reason: catalogReasonPodPending, says: "the reporter pod runs and not every container is ready",
			arrange: func(_ *testing.T, cluster *fakeCluster, _ *operator) {
				cluster.pods["house-reporter"].Status.ContainerStatuses[0].Ready = false
			}},
		{name: "a recorder that failed", reason: catalogReasonPodFailed, says: "the kubelet ended the recorder pod",
			arrange: func(_ *testing.T, cluster *fakeCluster, _ *operator) {
				pod := cluster.pods["house-recorder"]
				pod.Status = PodStatus{Phase: podFailed, Reason: "Evicted"}
				pod.Metadata.CreationTimestamp = testNow
			}},
		{name: "a reporter with no rows yet", reason: catalogReasonCatchingUp, says: "its copy still catches up",
			arrange: func(_ *testing.T, _ *fakeCluster, o *operator) {
				o.handleBusMessage(catalogAvailabilityTopic(o.topicBase, "house"), []byte(availabilityOffline))
			}},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			cluster := newFakeCluster()
			catalog := seedCatalog(cluster, "house", "house")
			o := testOperator(t, cluster)
			cluster.pods["house-reporter"], cluster.pods["house-recorder"] = readyReporter(catalog), readyRecorder(catalog)
			saidOnTheBus(t, o, false)
			if c.arrange != nil {
				c.arrange(t, cluster, o)
			}

			reconciledCatalogs(t, o, oneNamespace("house", catalog), nil, testNow)

			ready := catalogConditionOf(t, cluster.heldCatalog("house"), catalogConditionReady)
			if ready.Reason != c.reason || !strings.Contains(ready.Message, c.says) ||
				(ready.Status == ConditionTrue) != (c.reason == catalogReasonStanding) {
				t.Errorf("Ready = %+v, want %s that says %q", ready, c.reason, c.says)
			}
		})
	}
}

// A namespace with more than one Catalog stands no cluster, and every
// Catalog in it is marked Blocked with a condition that names the
// conflict.
func TestReconcileCatalogsMarksEveryCatalogBlockedWhenThereAreTwo(t *testing.T) {
	cluster := newFakeCluster()
	first := seedCatalog(cluster, "first", "house")
	second := seedCatalog(cluster, "second", "house")

	reconciledCatalogs(t, testOperator(t, cluster), oneNamespace("house", first, second), nil, testNow)

	if len(cluster.pods)+len(cluster.databases) != 0 {
		t.Errorf("the pass made the pods %v and the Databases %v for a namespace with two Catalogs", cluster.pods, cluster.databases)
	}
	for _, name := range []string{"first", "second"} {
		status := cluster.heldCatalog(name).Status
		ready := conditionOf(t, LibraryStatus{Conditions: status.Conditions}, catalogConditionReady)
		if ready.Status != ConditionFalse || ready.Reason != catalogReasonManyCatalogs {
			t.Errorf("%s Ready = %+v, want False with ManyCatalogs", name, ready)
		}
	}
}

// a failure on one object is reported and the rest of the namespace
// still stands, because one broken write must not cost the others.
func TestReconcileCatalogsCarriesOnFromAFailedWrite(t *testing.T) {
	cluster := newFakeCluster()
	catalog := seedCatalog(cluster, "house", "house")
	cluster.broken["/api/v1/namespaces/house/pods/house-reporter"] = http.StatusInternalServerError

	reconciledCatalogs(t, testOperator(t, cluster), oneNamespace("house", catalog), nil, testNow)

	if cluster.heldPod("house-recorder") == nil {
		t.Error("the pass made no recorder after the reporter failed")
	}
}

// The catalog objects' owner is the Catalog, the controller of the one
// cluster its namespace stands.
func TestCatalogObjectOwnerIsTheControllingCatalog(t *testing.T) {
	owner := catalogObjectOwner(&NamespaceCatalog{Metadata: ObjectMeta{Name: "house", UID: "house-uid"}})

	if owner.APIVersion != catalogAPIVersion || owner.Kind != "Catalog" {
		t.Errorf("owner = %+v, want the Catalog kind", owner)
	}
	if owner.Name != "house" || owner.UID != "house-uid" || !owner.Controller {
		t.Errorf("owner = %+v, want the controlling Catalog", owner)
	}
}

// The status lists one entry per screen pod of the namespace: the
// Player, the art claim it runs on, the node, and the pod's phase. A
// screen on an emptyDir names no claim.
func TestStandingCatalogStatusReportsTheScreens(t *testing.T) {
	catalog := testNamespaceCatalog()
	onAClaim := buildScreenPod(denScreen(), nil, catalog, "3Gi",
		testBrowserImage, busEndpoint{address: testBusAddress, base: defaultTopicBase}, nil)
	onAClaim.Spec.NodeName = "node-2"
	onAClaim.Status.Phase = podRunning
	kitchen := &Player{Metadata: ObjectMeta{Name: "kitchen", Namespace: "house", UID: "kitchen-uid"}}
	onAnEmptyDir := buildScreenPod(kitchen, nil, nil, "",
		testBrowserImage, busEndpoint{address: testBusAddress, base: defaultTopicBase}, nil)
	onAnEmptyDir.Status.Phase = podPending

	status := standingCatalogStatus(catalog, testDatabases(catalog), []Pod{
		*onAnEmptyDir,
		*onAClaim,
		{Metadata: ObjectMeta{Name: "studio-media-browser", Namespace: "studio"}},
	}, blocker{}, testNow)

	want := []CatalogScreen{
		{
			Player:   "den",
			ArtClaim: "den-media-browser-art",
			Node:     "node-2",
			Phase:    podRunning,
		},
		{Player: "kitchen", Phase: podPending},
	}
	if len(status.Screens) != len(want) {
		t.Fatalf("screens = %+v, want the two screens of the namespace", status.Screens)
	}
	for index, screen := range want {
		if status.Screens[index] != screen {
			t.Errorf("screens[%d] = %+v, want %+v", index, status.Screens[index], screen)
		}
	}
}

// A blocked status has a condition that names the
// conflict.
func TestBlockedCatalogStatusNamesTheConflict(t *testing.T) {
	catalog := &NamespaceCatalog{Metadata: ObjectMeta{Name: "first", Namespace: "house"}}
	others := []*NamespaceCatalog{catalog, {Metadata: ObjectMeta{Name: "second"}}}

	status := blockedCatalogStatus(catalog, others, testNow)

	ready := conditionOf(t, LibraryStatus{Conditions: status.Conditions}, catalogConditionReady)
	if ready.Status != ConditionFalse || ready.Reason != catalogReasonManyCatalogs {
		t.Errorf("Ready = %+v, want False with ManyCatalogs", ready)
	}
	if ready.Message == "" {
		t.Error("the blocked condition carries no message")
	}
}

// The catalog status is written only when it differs, so a settled
// Catalog is quiet and the catalogs watch is not woken by the pass.
func TestWriteCatalogStatusWritesOnlyAChange(t *testing.T) {
	cluster := newFakeCluster()
	seedCatalog(cluster, "house", "house")
	operator := testOperator(t, cluster)
	catalog := cluster.heldCatalog("house")
	settled := standingCatalogStatus(catalog, testDatabases(catalog), nil, blocker{}, testNow)

	if err := operator.writeCatalogStatus(t.Context(), catalog, func(*NamespaceCatalog) CatalogStatus { return settled }); err != nil {
		t.Fatal(err)
	}
	if err := operator.writeCatalogStatus(t.Context(), catalog, func(*NamespaceCatalog) CatalogStatus { return settled }); err != nil {
		t.Fatal(err)
	}
	if got := cluster.countRequests(http.MethodPut, "catalogs"); got != 1 {
		t.Fatalf("status writes = %d, want one", got)
	}

	settled.Catalog.ReadyKeepers = 9
	if err := operator.writeCatalogStatus(t.Context(), catalog, func(*NamespaceCatalog) CatalogStatus { return settled }); err != nil {
		t.Fatal(err)
	}
	if got := cluster.countRequests(http.MethodPut, "catalogs"); got != 2 {
		t.Errorf("status writes = %d, want two", got)
	}
	if got := cluster.heldCatalog("house").Status.Catalog.ReadyKeepers; got != 9 {
		t.Errorf("the held count of keepers is %d, want the 9 that the second write sent", got)
	}
}

// A write from a copy that another writer changed since is refused with a
// 409. The write reads the Catalog again, composes the status from the
// fresh copy, and writes once more. A write the server refuses for any
// other reason is a failure.
func TestWriteCatalogStatusSettlesAConflictAndReportsAFailure(t *testing.T) {
	cases := []struct {
		name      string
		broken    int
		wantErr   bool
		wantPuts  int
		wantReads int
	}{
		{name: "a conflict writes again from the fresh copy", wantPuts: 2, wantReads: 1},
		{name: "any other refusal is a failure", broken: http.StatusInternalServerError, wantErr: true, wantPuts: 1},
	}
	for _, testCase := range cases {
		t.Run(testCase.name, func(t *testing.T) {
			cluster := newFakeCluster()
			seedCatalog(cluster, "house", "house").Metadata.ResourceVersion = "7"
			if testCase.broken != 0 {
				cluster.broken["/apis/"+libraryAPIVersion+"/namespaces/house/catalogs/house/status"] = testCase.broken
			}
			operator := testOperator(t, cluster)
			older := *cluster.heldCatalog("house")
			older.Metadata.ResourceVersion = "6"

			err := operator.writeCatalogStatus(t.Context(), &older, func(held *NamespaceCatalog) CatalogStatus {
				return standingCatalogStatus(held, testDatabases(held), nil, blocker{}, testNow)
			})

			if (err != nil) != testCase.wantErr {
				t.Fatalf("err = %v, want an error: %v", err, testCase.wantErr)
			}
			if got := cluster.countRequests(http.MethodPut, "catalogs"); got != testCase.wantPuts {
				t.Errorf("status writes = %d, want %d", got, testCase.wantPuts)
			}
			if got := countObjectReads(cluster.requestLines(), "catalogs"); got != testCase.wantReads {
				t.Errorf("reads of the Catalog = %d, want %d", got, testCase.wantReads)
			}
		})
	}
}
