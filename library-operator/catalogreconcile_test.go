package main

// what these tests read: what a pass does with a namespace's Catalog.
// It stands the catalog pod, the catalog Service, the EndpointSlice,
// and the Catalog's own status from the one Catalog, and it marks every
// Catalog Blocked when a namespace holds more than one.

import (
	"net/http"
	"strings"
	"testing"
)

// oneNamespace is the byNamespace map a pass builds for one namespace,
// so a test hands reconcileCatalogs the same shape.
func oneNamespace(namespace string, catalogs ...*NamespaceCatalog) map[string][]*NamespaceCatalog {
	return map[string][]*NamespaceCatalog{namespace: catalogs}
}

// a namespace with one Catalog stands the catalog pod, its claim, the
// catalog Service, and the slice, all owned by the Catalog, and the
// Catalog's status lists the member pods and the storage size.
func TestReconcileCatalogsStandsTheClusterFromOneCatalog(t *testing.T) {
	cluster := newFakeCluster()
	catalog := seedCatalog(cluster, "house", "house")
	pod := scannerPodAt("movies-scanner", "house", "10.42.1.7", "node-1")

	testOperator(t, cluster).reconcileCatalogs(t.Context(), oneNamespace("house", catalog), []Pod{pod}, nil, testNow)

	if cluster.heldPod("house-catalog-0") == nil {
		t.Fatal("the pass stood no catalog pod")
	}
	if cluster.heldClaim("house-catalog") == nil {
		t.Fatal("the pass provisioned no claim for the catalog pod")
	}
	service := cluster.heldService("house", catalogServiceName)
	if service == nil || len(service.Metadata.OwnerReferences) != 1 ||
		service.Metadata.OwnerReferences[0].Name != "house" {
		t.Fatalf("service = %+v, want one owned by the Catalog", service)
	}
	slice := cluster.heldEndpointSlice("house", catalogServiceName)
	if slice == nil || len(slice.Endpoints) != 1 || slice.Endpoints[0].Addresses[0] != "10.42.1.7" {
		t.Fatalf("slice = %+v, want the one scanner pod's address", slice)
	}
	status := cluster.heldCatalog("house").Status
	if len(status.Members) != 1 || status.Members[0] != "movies-scanner" {
		t.Errorf("members = %v, want the member pod the pass read", status.Members)
	}
	if status.StorageSize != defaultCatalogSize {
		t.Errorf("storageSize = %q, want the default", status.StorageSize)
	}
	// The pod was created on this pass, so the kubelet has said nothing
	// about it and Ready reads PodPending.
	ready := conditionOf(t, LibraryStatus{Conditions: status.Conditions}, catalogConditionReady)
	if ready.Status != ConditionFalse || ready.Reason != catalogReasonPodPending {
		t.Errorf("Ready = %+v, want False with PodPending", ready)
	}
}

// A Catalog on a per-node class that asks for more than one copy of a
// store stands one numbered pod per copy, all on the store's one claim,
// and the status says how many it asks for.
func TestReconcileCatalogsStandsEveryCopyOfBothStores(t *testing.T) {
	cluster := newFakeCluster()
	seedStorageClass(cluster, "per-node", perNodeProvisioner)
	catalog := seedCatalog(cluster, "house", "house")
	catalog.Spec.Storage.StorageClassName = "per-node"
	catalog.Spec.Storage.Replicas = 3
	catalog.Spec.Progress.Replicas = 2

	testOperator(t, cluster).reconcileCatalogs(t.Context(), oneNamespace("house", catalog), nil, nil, testNow)

	for _, name := range []string{
		"house-catalog-0", "house-catalog-1", "house-catalog-2",
		"house-progress-0", "house-progress-1",
	} {
		if cluster.heldPod(name) == nil {
			t.Errorf("the pass stood no pod %s", name)
		}
	}
	for _, name := range []string{"house-catalog", "house-progress"} {
		if cluster.heldClaim(name) == nil {
			t.Errorf("the pass provisioned no claim %s", name)
		}
	}
	if cluster.heldPod("house-progress-2") != nil {
		t.Error("the pass stood a copy the Catalog did not ask for")
	}
	replicas := cluster.heldCatalog("house").Status.Replicas
	if replicas.Catalog.Wanted != 3 || replicas.Progress.Wanted != 2 {
		t.Errorf("replicas = %+v, want three catalog copies and two progress copies", replicas)
	}
}

// A Catalog that asks for copies on a class that is not per-node stands
// one copy of each store and reports ClassNotPerNode, because one claim
// on such a class binds to one node.
func TestReconcileCatalogsStandsOneCopyOnAClassThatIsNotPerNode(t *testing.T) {
	cluster := newFakeCluster()
	seedStorageClass(cluster, "local-path", "rancher.io/local-path")
	catalog := seedCatalog(cluster, "house", "house")
	catalog.Spec.Storage.StorageClassName = "local-path"
	catalog.Spec.Storage.Replicas = 3

	testOperator(t, cluster).reconcileCatalogs(t.Context(), oneNamespace("house", catalog), nil, nil, testNow)

	if cluster.heldPod("house-catalog-0") == nil {
		t.Error("the pass stood no catalog pod")
	}
	if cluster.heldPod("house-catalog-1") != nil {
		t.Error("the pass stood a second copy on a class that binds a claim to one node")
	}
	status := cluster.heldCatalog("house").Status
	ready := conditionOf(t, LibraryStatus{Conditions: status.Conditions}, catalogConditionReady)
	if ready.Status != ConditionFalse || ready.Reason != catalogReasonClassNotPerNode {
		t.Fatalf("Ready = %+v, want False with ClassNotPerNode", ready)
	}
	if !strings.Contains(ready.Message, "local-path") {
		t.Errorf("message = %q, want the class named", ready.Message)
	}
	if status.Replicas.Catalog.Wanted != 3 {
		t.Errorf("wanted = %d, want the count the Catalog asks for", status.Replicas.Catalog.Wanted)
	}
}

// A Catalog that asks for fewer copies than it stands loses the pods
// above the count it asks for, keeps the first, and keeps the claim
// every copy mounts.
func TestReconcileCatalogsTakesDownTheCopiesItNoLongerAsksFor(t *testing.T) {
	cluster := newFakeCluster()
	catalog := seedCatalog(cluster, "house", "house")
	standingCatalogCopies(cluster, catalog, 3)

	testOperator(t, cluster).reconcileCatalogs(t.Context(), oneNamespace("house", catalog), nil, nil, testNow)

	if cluster.heldPod("house-catalog-0") == nil || cluster.heldClaim("house-catalog") == nil {
		t.Error("the pass took down the copy the Catalog still asks for")
	}
	for _, name := range []string{"house-catalog-1", "house-catalog-2"} {
		if cluster.heldPod(name) != nil {
			t.Errorf("%s stands, want it taken down", name)
		}
	}
}

// The status counts the copies of each store that are up beside the
// count the Catalog asks for, and Ready reports the first copy that is
// not up in that copy's own words.
func TestStandingCatalogStatusCountsTheCopiesOfBothStores(t *testing.T) {
	catalog := testNamespaceCatalog()
	catalog.Spec.Storage.Replicas = 3
	catalog.Spec.Progress.Replicas = 2
	starting := readyCatalogCopy("house", "house", 2)
	starting.Status.ContainerStatuses[0].Ready = false

	status := standingCatalogStatus(catalog,
		[]*Pod{
			readyCatalogPod("house", "house"),
			readyCatalogCopy("house", "house", 1),
			starting,
		},
		[]*Pod{progressPodAt("house-progress-0", "house", "10.42.0.5"), nil},
		nil, blocker{}, testNow)

	if status.Replicas.Catalog != (StoreReplicas{Ready: 2, Wanted: 3}) {
		t.Errorf("catalog copies = %+v, want two of three up", status.Replicas.Catalog)
	}
	if status.Replicas.Progress != (StoreReplicas{Ready: 1, Wanted: 2}) {
		t.Errorf("progress copies = %+v, want one of two up", status.Replicas.Progress)
	}
	ready := conditionOf(t, LibraryStatus{Conditions: status.Conditions}, catalogConditionReady)
	if ready.Status != ConditionFalse || ready.Reason != catalogReasonPodPending {
		t.Errorf("Ready = %+v, want False with PodPending while a copy starts", ready)
	}
	if ready.Message == "" {
		t.Error("the condition carries no message for the copy that is not up")
	}
}

// A copy the scheduler cannot place carries the kubelet's own words,
// because the ordinary hold on a third copy is a cluster with two
// nodes and a rule that keeps two copies apart.
func TestStandingCatalogStatusReportsAPendingCopy(t *testing.T) {
	catalog := testNamespaceCatalog()
	catalog.Spec.Storage.Replicas = 2
	pending := readyCatalogCopy("house", "house", 1)
	pending.Status = PodStatus{Phase: podPending, Message: "no node fits the pod's anti-affinity"}

	status := standingCatalogStatus(catalog,
		[]*Pod{readyCatalogPod("house", "house"), pending}, nil, nil, blocker{}, testNow)

	ready := conditionOf(t, LibraryStatus{Conditions: status.Conditions}, catalogConditionReady)
	if ready.Status != ConditionFalse || ready.Reason != catalogReasonPodPending {
		t.Errorf("Ready = %+v, want False with PodPending", ready)
	}
	if ready.Message != "no node fits the pod's anti-affinity" {
		t.Errorf("message = %q, want the kubelet's own words", ready.Message)
	}
	if status.Replicas.Catalog != (StoreReplicas{Ready: 1, Wanted: 2}) {
		t.Errorf("catalog copies = %+v, want one of two up", status.Replicas.Catalog)
	}
}

// a Catalog that names a claim of its own mounts that claim, and the
// operator provisions none.
func TestReconcileCatalogsMountsTheClaimTheCatalogNames(t *testing.T) {
	cluster := newFakeCluster()
	catalog := seedCatalog(cluster, "house", "house")
	catalog.Spec.Storage.ClaimName = "catalog-of-my-own"

	testOperator(t, cluster).reconcileCatalogs(t.Context(), oneNamespace("house", catalog), nil, nil, testNow)

	if cluster.heldClaim("house-catalog-0") != nil {
		t.Error("the pass provisioned a claim over the one the Catalog names")
	}
	pod := cluster.heldPod("house-catalog-0")
	if pod == nil {
		t.Fatal("the pass stood no catalog pod")
	}
	source := podVolume(t, pod, catalogVolumeName).PersistentVolumeClaim
	if source == nil || source.ClaimName != "catalog-of-my-own" {
		t.Errorf("claim = %+v, want the one the Catalog names", source)
	}
}

// a catalog pod the kubelet reports ready makes the Catalog Ready.
func TestReconcileCatalogsIsReadyWhenTheCatalogPodIsUp(t *testing.T) {
	cluster := newFakeCluster()
	catalog := seedCatalog(cluster, "house", "house")
	pod := readyCatalogPod("house", "house")
	cluster.pods["house-catalog-0"] = pod

	testOperator(t, cluster).reconcileCatalogs(t.Context(), oneNamespace("house", catalog), []Pod{*pod}, nil, testNow)

	status := cluster.heldCatalog("house").Status
	ready := conditionOf(t, LibraryStatus{Conditions: status.Conditions}, catalogConditionReady)
	if ready.Status != ConditionTrue || ready.Reason != catalogReasonStanding {
		t.Errorf("Ready = %+v, want True with Standing", ready)
	}
}

// A namespace with more than one Catalog stands no cluster, and every
// Catalog in it is marked Blocked with a condition that names the
// conflict.
func TestReconcileCatalogsMarksEveryCatalogBlockedWhenThereAreTwo(t *testing.T) {
	cluster := newFakeCluster()
	first := seedCatalog(cluster, "first", "house")
	second := seedCatalog(cluster, "second", "house")

	testOperator(t, cluster).reconcileCatalogs(t.Context(), oneNamespace("house", first, second), nil, nil, testNow)

	if cluster.heldService("house", catalogServiceName) != nil {
		t.Error("the pass stood a catalog Service for a namespace with two Catalogs")
	}
	for _, name := range []string{"first", "second"} {
		status := cluster.heldCatalog(name).Status
		ready := conditionOf(t, LibraryStatus{Conditions: status.Conditions}, catalogConditionReady)
		if ready.Status != ConditionFalse || ready.Reason != catalogReasonManyCatalogs {
			t.Errorf("%s Ready = %+v, want False with ManyCatalogs", name, ready)
		}
		if len(status.Members) != 0 {
			t.Errorf("%s members = %v, want none while blocked", name, status.Members)
		}
	}
}

// a failure on one object is reported and the rest of the namespace
// still stands, because one broken write must not cost the others.
func TestReconcileCatalogsCarriesOnFromAFailedWrite(t *testing.T) {
	cluster := newFakeCluster()
	catalog := seedCatalog(cluster, "house", "house")
	cluster.broken["/api/v1/namespaces/house/pods/house-catalog-0"] = http.StatusInternalServerError

	testOperator(t, cluster).reconcileCatalogs(t.Context(), oneNamespace("house", catalog), nil, nil, testNow)

	if cluster.heldService("house", catalogServiceName) == nil {
		t.Error("the pass stood no catalog Service after the pod failed")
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

// the standing status lists only the member pods of the Catalog's own
// namespace, in name order, with the storage the agents were given.
func TestStandingCatalogStatusReportsTheNamespacesMembers(t *testing.T) {
	catalog := &NamespaceCatalog{
		Metadata: ObjectMeta{Name: "house", Namespace: "house"},
		Spec:     CatalogSpec{Storage: CatalogStorage{Size: "4Gi"}},
	}
	pods := []Pod{
		scannerPodAt("shows-scanner", "house", "10.42.1.8", "node-1"),
		scannerPodAt("series-scanner", "studio", "10.42.3.2", "node-2"),
		scannerPodAt("movies-scanner", "house", "10.42.1.7", "node-1"),
	}

	status := standingCatalogStatus(catalog, []*Pod{readyCatalogPod("house", "house")}, nil, pods, blocker{}, testNow)

	want := []string{"movies-scanner", "shows-scanner"}
	if len(status.Members) != 2 || status.Members[0] != want[0] || status.Members[1] != want[1] {
		t.Errorf("members = %v, want %v", status.Members, want)
	}
	if status.StorageSize != "4Gi" {
		t.Errorf("storageSize = %q, want the Catalog's size", status.StorageSize)
	}
	ready := conditionOf(t, LibraryStatus{Conditions: status.Conditions}, catalogConditionReady)
	if ready.Status != ConditionTrue || ready.Reason != catalogReasonStanding {
		t.Errorf("Ready = %+v, want True with Standing", ready)
	}
}

// The status lists one entry per screen pod of the namespace: the
// Player, the two claims it runs on, the node, and the pod's phase. A
// screen on emptyDirs names neither claim.
func TestStandingCatalogStatusReportsTheScreens(t *testing.T) {
	catalog := testNamespaceCatalog()
	onAClaim := buildScreenPod(denScreen(), nil, catalog,
		testBrowserImage, testCorrosionImage, busEndpoint{address: testBusAddress, base: defaultTopicBase}, nil)
	onAClaim.Spec.NodeName = "node-2"
	onAClaim.Status.Phase = podRunning
	kitchen := &Player{Metadata: ObjectMeta{Name: "kitchen", Namespace: "house", UID: "kitchen-uid"}}
	onAnEmptyDir := buildScreenPod(kitchen, nil, nil,
		testBrowserImage, testCorrosionImage, busEndpoint{address: testBusAddress, base: defaultTopicBase}, nil)
	onAnEmptyDir.Status.Phase = podPending

	status := standingCatalogStatus(catalog, []*Pod{readyCatalogPod("house", "house")}, nil, []Pod{
		scannerPodAt("movies-scanner", "house", "10.42.1.7", "node-1"),
		*onAnEmptyDir,
		*onAClaim,
		screenPodAt("studio-media-browser", "studio", "10.42.3.9", "node-3"),
	}, blocker{}, testNow)

	want := []CatalogScreen{
		{
			Player:   "den",
			Claim:    "den-media-browser-catalog",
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

// A blocked status reports no members and a condition that names the
// conflict.
func TestBlockedCatalogStatusNamesTheConflict(t *testing.T) {
	catalog := &NamespaceCatalog{Metadata: ObjectMeta{Name: "first", Namespace: "house"}}
	others := []*NamespaceCatalog{catalog, {Metadata: ObjectMeta{Name: "second"}}}

	status := blockedCatalogStatus(catalog, others, testNow)

	if len(status.Members) != 0 {
		t.Errorf("members = %v, want none while blocked", status.Members)
	}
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
	settled := standingCatalogStatus(catalog, []*Pod{readyCatalogPod("house", "house")}, nil, nil, blocker{}, testNow)

	if err := operator.writeCatalogStatus(t.Context(), catalog, func(*NamespaceCatalog) CatalogStatus { return settled }); err != nil {
		t.Fatal(err)
	}
	if err := operator.writeCatalogStatus(t.Context(), catalog, func(*NamespaceCatalog) CatalogStatus { return settled }); err != nil {
		t.Fatal(err)
	}
	if got := cluster.countRequests(http.MethodPut, "catalogs"); got != 1 {
		t.Fatalf("status writes = %d, want one", got)
	}

	settled.StorageSize = "9Gi"
	if err := operator.writeCatalogStatus(t.Context(), catalog, func(*NamespaceCatalog) CatalogStatus { return settled }); err != nil {
		t.Fatal(err)
	}
	if got := cluster.countRequests(http.MethodPut, "catalogs"); got != 2 {
		t.Errorf("status writes = %d, want two", got)
	}
	if got := cluster.heldCatalog("house").Status.StorageSize; got != "9Gi" {
		t.Errorf("the held storage size = %q, want the 9Gi the second write sent", got)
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
				return standingCatalogStatus(held, []*Pod{readyCatalogPod("house", "house")}, nil, nil, blocker{}, testNow)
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

// Ready follows the catalog pod alone, and its reason names what the
// pod is doing, so a person reads one object to find the namespace's
// catalog.
func TestStandingCatalogStatusFollowsTheCatalogPod(t *testing.T) {
	failed := readyCatalogPod("house", "house")
	failed.Status.Phase = podFailed
	failed.Status.Reason = "Evicted"
	starting := readyCatalogPod("house", "house")
	starting.Status.ContainerStatuses[0].Ready = false

	cases := []struct {
		name   string
		pod    *Pod
		status ConditionStatus
		reason string
	}{
		{name: "no pod yet", status: ConditionFalse, reason: catalogReasonPodPending},
		{name: "a failed pod", pod: failed, status: ConditionFalse, reason: catalogReasonPodFailed},
		{name: "a starting pod", pod: starting, status: ConditionFalse, reason: catalogReasonPodPending},
		{
			name: "a ready pod", pod: readyCatalogPod("house", "house"),
			status: ConditionTrue, reason: catalogReasonStanding,
		},
	}
	for _, one := range cases {
		t.Run(one.name, func(t *testing.T) {
			catalog := &NamespaceCatalog{Metadata: ObjectMeta{Name: "house", Namespace: "house"}}

			status := standingCatalogStatus(catalog, []*Pod{one.pod}, nil, nil, blocker{}, testNow)

			ready := conditionOf(t, LibraryStatus{Conditions: status.Conditions}, catalogConditionReady)
			if ready.Status != one.status || ready.Reason != one.reason {
				t.Errorf("Ready = %+v, want %s with %s", ready, one.status, one.reason)
			}
			if ready.Message == "" {
				t.Error("the condition carries no message")
			}
		})
	}
}
