package main

// The art claim of a screen, the pass that creates it before the pod, and the
// recovery of a screen the scheduler cannot place where its volume is.

import (
	"net/http"
	"slices"
	"strings"
	"testing"
	"time"
)

// The art claim takes the size and the class of the screens block, the screen
// and Player labels, and the Player as owner. An absent class is omitted, so
// the cluster's default StorageClass binds the claim.
func TestTheArtClaimIsNamedSizedLabeledAndOwned(t *testing.T) {
	cases := []struct{ name, size, class, want string }{
		{name: "a Catalog that names both", size: "4Gi", class: "local-path", want: "4Gi"},
		{name: "a Catalog that names neither", want: "3Gi"},
	}
	for _, one := range cases {
		t.Run(one.name, func(t *testing.T) {
			catalog := testNamespaceCatalog()
			catalog.Spec.Screens.ArtCache.Size, catalog.Spec.Screens.StorageClassName = one.size, one.class

			claim := buildScreenClaim(denScreen(), catalog)

			if claim.Metadata.Name != "den-media-browser-art" || claim.Metadata.Namespace != testLibraryNamespace {
				t.Errorf("the claim is %s/%s, want house/den-media-browser-art", claim.Metadata.Namespace, claim.Metadata.Name)
			}
			if !slices.Equal(claim.Spec.AccessModes, []string{accessModeReadWriteOnce}) ||
				claim.Spec.Resources.Requests["storage"] != one.want || claim.Spec.StorageClassName != one.class {
				t.Errorf("spec = %+v, want ReadWriteOnce with %s of the class %q", claim.Spec, one.want, one.class)
			}
			if claim.Metadata.Labels[scannerLabelKey] != screenLabelValue || claim.Metadata.Labels[playerLabelKey] != "den" {
				t.Errorf("labels = %v, want the screen name label and the player label", claim.Metadata.Labels)
			}
			if !slices.Equal(claim.Metadata.OwnerReferences, []OwnerReference{playerOwner(denScreen())}) {
				t.Errorf("ownerReferences = %+v, want the Player", claim.Metadata.OwnerReferences)
			}
		})
	}
}

// screenOperator is an operator of a namespace whose Databases are ready.
func screenOperator(t *testing.T, cluster *fakeCluster, catalog *NamespaceCatalog) *operator {
	t.Helper()
	o := testOperator(t, cluster)
	o.databases = map[string]catalogDatabases{catalog.Metadata.Namespace: testDatabases(catalog)}
	return o
}

// boundArtClaim is the art claim of a screen that has its volume.
func boundArtClaim(player *Player, catalog *NamespaceCatalog) *PersistentVolumeClaim {
	claim := buildScreenClaim(player, catalog)
	claim.Status.Phase = claimBound
	return claim
}

// Nothing resizes a claim, so the budget of the browser comes from the volume
// that the screen has, and from the Catalog only for a claim that the pass
// makes.
func TestTheArtBudgetIsThatOfTheVolume(t *testing.T) {
	cases := []struct {
		name  string
		claim func(*PersistentVolumeClaim)
		want  string
	}{
		{name: "no claim yet", want: "--cache-budget 2147483648"},
		{name: "a claim that is bound", want: "--cache-budget 1073741824",
			claim: func(claim *PersistentVolumeClaim) { claim.Status.Capacity = map[string]string{"storage": "2Gi"} }},
		{name: "a claim that is not bound yet", want: "--cache-budget 536870912",
			claim: func(claim *PersistentVolumeClaim) { claim.Spec.Resources.Requests["storage"] = "1Gi" }},
	}
	for _, one := range cases {
		t.Run(one.name, func(t *testing.T) {
			cluster := newFakeCluster()
			player := seedPlayer(cluster, "den", testLibraryNamespace, screenController)
			catalog := seedCatalog(cluster, "house", testLibraryNamespace)
			if one.claim != nil {
				claim := boundArtClaim(player, catalog)
				one.claim(claim)
				cluster.claims[claim.Metadata.Name] = claim
			}

			screenOperator(t, cluster, catalog).reconcileScreens(t.Context(), testLibraryNamespace, catalog,
				[]Player{*player}, nil, nil, nil, testNow)

			pod := cluster.heldPod("den-media-browser")
			if pod == nil {
				t.Fatal("the pass stood no screen pod")
			}
			if args := strings.Join(pod.Spec.Containers[0].Args, " "); !strings.Contains(args, one.want) {
				t.Errorf("args = %q, want %q", args, one.want)
			}
		})
	}
}

// The pass creates the claim before the pod, and the pod's volume names it.
func TestReconcileScreensMakesTheArtClaimBeforeThePod(t *testing.T) {
	cluster := newFakeCluster()
	player := seedPlayer(cluster, "den", testLibraryNamespace, screenController)
	catalog := seedCatalog(cluster, "house", testLibraryNamespace)

	screenOperator(t, cluster, catalog).reconcileScreens(t.Context(), testLibraryNamespace, catalog,
		[]Player{*player}, nil, nil, nil, testNow)

	pod := cluster.heldPod("den-media-browser")
	if pod == nil || cluster.heldClaim("den-media-browser-art") == nil {
		t.Fatal("the pass did not make both the screen pod and its art claim")
	}
	source := podVolume(t, pod, artCacheVolumeName).PersistentVolumeClaim
	if source == nil || source.ClaimName != "den-media-browser-art" {
		t.Errorf("the art volume = %+v, want the art claim", source)
	}
	claimed := cluster.firstRequest(http.MethodPost, "persistentvolumeclaims")
	stood := cluster.firstRequest(http.MethodPost, "pods")
	if claimed < 0 || stood < 0 || claimed > stood {
		t.Errorf("the claim was created at request %d and the pod at %d, want the claim first", claimed, stood)
	}
}

// A claim that already stands is left alone, so a screen comes back on
// the art it has.
func TestReconcileScreensLeavesAnExistingScreenClaim(t *testing.T) {
	cluster := newFakeCluster()
	player := seedPlayer(cluster, "den", testLibraryNamespace, screenController)
	catalog := seedCatalog(cluster, "house", testLibraryNamespace)
	cluster.claims["den-media-browser-art"] = boundArtClaim(player, catalog)

	screenOperator(t, cluster, catalog).reconcileScreens(t.Context(), testLibraryNamespace, catalog,
		[]Player{*player}, nil, nil, nil, testNow)

	if got := cluster.countRequests(http.MethodPost, "persistentvolumeclaims"); got != 0 {
		t.Errorf("creates = %d, want none over a claim that already stands", got)
	}
}

// A namespace with no single Catalog has no size to read, so the pod
// keeps its emptyDir and the pass provisions nothing.
func TestReconcileScreensWithNoCatalogKeepsTheEmptyDir(t *testing.T) {
	cluster := newFakeCluster()
	player := seedPlayer(cluster, "den", testLibraryNamespace, screenController)

	testOperator(t, cluster).reconcileScreens(t.Context(), testLibraryNamespace, nil,
		[]Player{*player}, nil, nil, nil, testNow)

	if got := cluster.countRequests(http.MethodPost, "persistentvolumeclaims"); got != 0 {
		t.Errorf("creates = %d, want none in a namespace with no Catalog", got)
	}
	pod := cluster.heldPod("den-media-browser")
	if pod == nil {
		t.Fatal("the pass stood no screen pod")
	}
	if volume := podVolume(t, pod, artCacheVolumeName); volume.EmptyDir == nil {
		t.Errorf("the art volume = %+v, want an emptyDir", volume)
	}
}

// A create another writer got to first is success, and the next pass
// reads the claim it made.
func TestStandScreenClaimAcceptsAConflict(t *testing.T) {
	cluster := newFakeCluster()
	cluster.refuseCreate = true

	_, err := testOperator(t, cluster).standScreenClaim(t.Context(), denScreen(), testNamespaceCatalog())

	if err != nil {
		t.Fatalf("err = %v, want a conflict to read as success", err)
	}
}

// A read that fails for any other reason is reported, because the pass
// cannot tell whether the claim exists.
func TestStandScreenClaimReportsAFailedRead(t *testing.T) {
	cluster := newFakeCluster()
	cluster.broken[claimPath(testLibraryNamespace, "den-media-browser-art")] = http.StatusInternalServerError

	_, err := testOperator(t, cluster).standScreenClaim(t.Context(), denScreen(), testNamespaceCatalog())

	if err == nil || !strings.Contains(err.Error(), "the API server is unwell") {
		t.Fatalf("err = %v, want the server's own message", err)
	}
}

// An age of the PodScheduled False condition past the grace.
const pastTheGrace = unschedulableGrace + time.Minute

// A screen's claim on a per-node class binds to a volume of its own, so the pod
// is pinned to no node, and the recovery leaves the pod and the claim in place.
func TestReconcileScreensKeepsAnUnschedulableScreenOnAPerNodeClass(t *testing.T) {
	cluster := newFakeCluster()
	seedStorageClass(cluster, "per-node", perNodeProvisioner)
	player := seedPlayer(cluster, "den", testLibraryNamespace, screenController)
	catalog := seedCatalog(cluster, "house", testLibraryNamespace)
	catalog.Spec.Screens.StorageClassName = "per-node"
	pod := unschedulableScreenPod(player, catalog, testNow.Add(-pastTheGrace))
	cluster.pods[pod.Metadata.Name] = pod
	cluster.claims["den-media-browser-art"] = boundArtClaim(player, catalog)

	screenOperator(t, cluster, catalog).reconcileScreens(t.Context(), testLibraryNamespace, catalog,
		[]Player{*player}, nil, nil, []Pod{*pod}, testNow)

	if cluster.heldPod("den-media-browser") == nil {
		t.Error("the pass took a screen pod whose claim pins it to no node")
	}
	if cluster.heldClaim("den-media-browser-art") == nil {
		t.Error("the pass took the art claim, which pins the pod to no node")
	}
}

// A screen pod as the scheduler left it, with the PodScheduled
// condition the API server wrote and the time it wrote it.
func unschedulableScreenPod(player *Player, catalog *NamespaceCatalog, since time.Time) *Pod {
	pod := buildScreenPod(player, nil, catalog, artCacheSize(catalog), testBrowserImage, busEndpoint{address: testBusAddress, base: defaultTopicBase}, nil)
	if err := stampTemplateHash(&pod.Metadata, pod.Spec); err != nil {
		panic(err)
	}
	pod.Status = PodStatus{
		Phase: podPending,
		Conditions: []PodCondition{{
			Type:               podScheduled,
			Status:             conditionIsFalse,
			Reason:             "Unschedulable",
			LastTransitionTime: since,
		}},
	}
	return pod
}

// Past the grace, on a Bound art claim of this Player's own, the pass deletes
// the pod and the claim. In every other state it deletes neither.
func TestReconcileScreensRecoversAnUnschedulableScreen(t *testing.T) {
	cases := []struct {
		name    string
		age     time.Duration
		pod     func(*Pod)
		claim   func(*PersistentVolumeClaim)
		wantOut bool
	}{
		{name: "past the grace on a bound claim", age: pastTheGrace, wantOut: true},
		{name: "inside the grace", age: unschedulableGrace - time.Minute},
		{
			name: "the pod was scheduled", age: pastTheGrace,
			pod: func(pod *Pod) { pod.Status.Conditions[0].Status = "True" },
		},
		{
			name: "the condition carries no time", age: pastTheGrace,
			pod: func(pod *Pod) { pod.Status.Conditions[0].LastTransitionTime = time.Time{} },
		},
		{
			name: "the claim never bound", age: pastTheGrace,
			claim: func(claim *PersistentVolumeClaim) { claim.Status.Phase = "Pending" },
		},
		{
			name: "the claim carries another name", age: pastTheGrace,
			claim: func(claim *PersistentVolumeClaim) { claim.Metadata.Name = "movies-catalog" },
		},
		{
			name: "the claim carries no screen label", age: pastTheGrace,
			claim: func(claim *PersistentVolumeClaim) { delete(claim.Metadata.Labels, scannerLabelKey) },
		},
		{
			name: "the claim names another Player", age: pastTheGrace,
			claim: func(claim *PersistentVolumeClaim) { claim.Metadata.Labels[playerLabelKey] = "kitchen" },
		},
		{
			name: "the owner holds another UID", age: pastTheGrace,
			claim: func(claim *PersistentVolumeClaim) { claim.Metadata.OwnerReferences[0].UID = "an-older-den" },
		},
	}
	for _, one := range cases {
		t.Run(one.name, func(t *testing.T) {
			cluster := newFakeCluster()
			player := seedPlayer(cluster, "den", testLibraryNamespace, screenController)
			catalog := seedCatalog(cluster, "house", testLibraryNamespace)
			pod := unschedulableScreenPod(player, catalog, testNow.Add(-one.age))
			if one.pod != nil {
				one.pod(pod)
			}
			cluster.pods[pod.Metadata.Name] = pod
			claim := boundArtClaim(player, catalog)
			cluster.claims[claim.Metadata.Name] = claim
			if one.claim != nil {
				one.claim(claim)
			}

			screenOperator(t, cluster, catalog).reconcileScreens(t.Context(), testLibraryNamespace, catalog,
				[]Player{*player}, nil, nil, []Pod{*pod}, testNow)

			if gone := cluster.heldPod("den-media-browser") == nil; gone != one.wantOut {
				t.Errorf("the pod is gone = %v, want %v", gone, one.wantOut)
			}
			if gone := cluster.heldClaim("den-media-browser-art") == nil; gone != one.wantOut {
				t.Errorf("the art claim is gone = %v, want %v", gone, one.wantOut)
			}
		})
	}
}

// A failure in the recovery is reported and the pass carries on to the
// next Player's screen.
func TestReconcileScreensCarriesOnPastAFailedRecovery(t *testing.T) {
	cases := []struct {
		name      string
		broken    string
		wantPodIn bool
	}{
		{
			name:      "the claim cannot be read",
			broken:    http.MethodGet + " " + claimPath(testLibraryNamespace, "den-media-browser-art"),
			wantPodIn: true,
		},
		{
			name:      "the pod cannot be deleted",
			broken:    http.MethodDelete + " " + podsPath(testLibraryNamespace) + "/den-media-browser",
			wantPodIn: true,
		},
		{
			name:   "the claim cannot be deleted",
			broken: http.MethodDelete + " " + claimPath(testLibraryNamespace, "den-media-browser-art"),
		},
	}
	for _, one := range cases {
		t.Run(one.name, func(t *testing.T) {
			cluster := newFakeCluster()
			player := seedPlayer(cluster, "den", testLibraryNamespace, screenController)
			standing := seedPlayer(cluster, "kitchen", testLibraryNamespace, screenController)
			catalog := seedCatalog(cluster, "house", testLibraryNamespace)
			pod := unschedulableScreenPod(player, catalog, testNow.Add(-pastTheGrace))
			cluster.pods[pod.Metadata.Name] = pod
			cluster.claims["den-media-browser-art"] = boundArtClaim(player, catalog)
			cluster.broken[one.broken] = http.StatusInternalServerError

			screenOperator(t, cluster, catalog).reconcileScreens(t.Context(), testLibraryNamespace, catalog,
				[]Player{*player, *standing}, nil, nil, []Pod{*pod}, testNow)

			if held := cluster.heldPod("den-media-browser") != nil; held != one.wantPodIn {
				t.Errorf("the pod stands = %v, want %v", held, one.wantPodIn)
			}
			if cluster.heldPod("kitchen-media-browser") == nil {
				t.Error("the pass stopped at the broken screen")
			}
		})
	}
}

// An absent claim is success, because the operator deletes a claim to
// replace it and a delete that races another pass must not fail.
func TestDeletePersistentVolumeClaimReadsAnAbsentClaimAsSuccess(t *testing.T) {
	client := testAPIClient(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusNotFound)
	}))

	if err := DeletePersistentVolumeClaim(t.Context(), client, "house", "den-media-browser-art"); err != nil {
		t.Fatalf("err = %v, want an absent claim to read as success", err)
	}
}

// The delete names the claim in its own namespace, in the core group.
func TestDeletePersistentVolumeClaimDeletesByName(t *testing.T) {
	client, recorded := recordingAPI(t, PersistentVolumeClaim{})

	if err := DeletePersistentVolumeClaim(t.Context(), client, "house", "den-media-browser-art"); err != nil {
		t.Fatal(err)
	}

	expectRequest(t, recorded, http.MethodDelete,
		"/api/v1/namespaces/house/persistentvolumeclaims/den-media-browser-art")
}
