package main

// what these tests read: the standing pod one Catalog becomes, the
// claim under it, and the reporter that publishes what it holds.

import (
	"net/http"
	"strings"
	"testing"
)

// the Catalog every test here starts from.
func housekeepingCatalog() *NamespaceCatalog {
	return &NamespaceCatalog{
		Metadata: ObjectMeta{Name: "house", Namespace: "house", UID: "house-uid"},
	}
}

func testCatalogPod(catalog *NamespaceCatalog, index int) *Pod {
	return buildCatalogPod(catalog, index, 1, testScannerImage, testCorrosionImage, testBusAddress, defaultTopicBase)
}

// the pod is named for the Catalog, owned by it, and carries the member
// label, so it is a peer of the namespace's gossip cluster like every
// other agent.
func TestCatalogPodBelongsToItsCatalog(t *testing.T) {
	pod := testCatalogPod(housekeepingCatalog(), 0)

	if pod.Metadata.Name != "house-catalog-0" || pod.Metadata.Namespace != "house" {
		t.Errorf("metadata = %+v, want the Catalog's own pod", pod.Metadata)
	}
	if len(pod.Metadata.OwnerReferences) != 1 {
		t.Fatalf("ownerReferences = %+v, want the Catalog", pod.Metadata.OwnerReferences)
	}
	owner := pod.Metadata.OwnerReferences[0]
	if owner.Kind != "Catalog" || owner.Name != "house" || !owner.Controller {
		t.Errorf("owner = %+v, want the controlling Catalog", owner)
	}
	if pod.Metadata.Labels[memberLabelKey] != memberLabelValue {
		t.Errorf("labels = %v, want the member label", pod.Metadata.Labels)
	}
	if pod.Metadata.Labels[scannerLabelKey] != catalogLabelValue {
		t.Errorf("labels = %v, want the catalog name label", pod.Metadata.Labels)
	}
}

// the catalog pod is a standing service: it restarts in place, it holds
// no Kubernetes credential, and only the catalog agent answers on a
// port, its Prometheus metrics.
func TestCatalogPodStandsAndAnswersOnItsMetricsPortAlone(t *testing.T) {
	pod := testCatalogPod(housekeepingCatalog(), 0)

	if pod.Spec.RestartPolicy != "Always" {
		t.Errorf("restartPolicy = %q, want Always", pod.Spec.RestartPolicy)
	}
	if pod.Spec.TerminationGracePeriodSeconds == nil ||
		*pod.Spec.TerminationGracePeriodSeconds != scannerGracePeriod {
		t.Errorf("terminationGracePeriodSeconds = %+v, want %d",
			pod.Spec.TerminationGracePeriodSeconds, scannerGracePeriod)
	}
	if pod.Spec.AutomountServiceAccountToken == nil || *pod.Spec.AutomountServiceAccountToken {
		t.Error("automountServiceAccountToken is not false; the pod holds no credential")
	}
	for _, container := range append(append([]Container{}, pod.Spec.InitContainers...), pod.Spec.Containers...) {
		wantPorts := 0
		if container.Name == catalogContainer {
			wantPorts = 1
		}
		if len(container.Ports) != wantPorts {
			t.Errorf("%s declares %+v, want %d port(s)", container.Name, container.Ports, wantPorts)
		}
		if container.SecurityContext == nil || container.SecurityContext.Capabilities == nil {
			t.Errorf("%s has no security context", container.Name)
		}
	}
}

// the catalog pod tolerates nothing. A cluster owner taints the machine
// that drives one screen to keep pods like this one off it, and only the
// screen pod belongs there.
func TestCatalogPodToleratesNoTaint(t *testing.T) {
	pod := testCatalogPod(housekeepingCatalog(), 0)

	if len(pod.Spec.Tolerations) != 0 {
		t.Errorf("tolerations = %+v, want none", pod.Spec.Tolerations)
	}
}

// The reporter runs this operator's own image in its report role,
// and it learns the namespace, the broker, and the catalog API from its
// environment alone. The confirmer stands beside it.
func TestCatalogPodRunsTheReporterBesideTheAgent(t *testing.T) {
	pod := testCatalogPod(housekeepingCatalog(), 0)

	if len(pod.Spec.InitContainers) != 1 || pod.Spec.InitContainers[0].Name != catalogContainer {
		t.Fatalf("initContainers = %+v, want the catalog agent alone", pod.Spec.InitContainers)
	}
	if len(pod.Spec.Containers) != 2 {
		t.Fatalf("containers = %+v, want the reporter and the confirmer", pod.Spec.Containers)
	}
	reporter := pod.Spec.Containers[0]
	if reporter.Name != reporterContainer || reporter.Image != testScannerImage {
		t.Errorf("container = %+v, want the operator image as the reporter", reporter)
	}
	if strings.Join(reporter.Command, " ") != "/library-operator-pod report" {
		t.Errorf("command = %v, want the report role", reporter.Command)
	}
	want := map[string]string{
		libraryNamespaceVariable: "house",
		catalogNameVariable:      "house",
		busAddressVariable:       testBusAddress,
		topicBaseVariable:        defaultTopicBase,
		catalogAPIVariable:       defaultCatalogAPI,
	}
	got := containerEnvironment(reporter)
	for name, value := range want {
		if got[name] != value {
			t.Errorf("%s = %q, want %q", name, got[name], value)
		}
	}
	if len(got) != len(want) {
		t.Errorf("environment = %v, want exactly %d variables", got, len(want))
	}
}

// the agent holds the namespace's durable catalog: the claim the
// operator provisions, or the one the Catalog names.
func TestCatalogPodMountsTheNamespacesClaim(t *testing.T) {
	named := housekeepingCatalog()
	named.Spec.Storage.ClaimName = "catalog-of-my-own"

	cases := []struct {
		name    string
		catalog *NamespaceCatalog
		want    string
	}{
		{name: "the operator's own claim", catalog: housekeepingCatalog(), want: "house-catalog"},
		{name: "a claim the Catalog names", catalog: named, want: "catalog-of-my-own"},
	}
	for _, one := range cases {
		t.Run(one.name, func(t *testing.T) {
			pod := testCatalogPod(one.catalog, 0)

			source := podVolume(t, pod, catalogVolumeName).PersistentVolumeClaim
			if source == nil || source.ClaimName != one.want {
				t.Errorf("claim = %+v, want %q", source, one.want)
			}
		})
	}
}

// the claim is ReadWriteOnce, sized from the Catalog, and owned by it,
// so the standing catalog survives every roll of the pod.
func TestCatalogPodClaimIsOwnedByItsCatalog(t *testing.T) {
	catalog := housekeepingCatalog()
	catalog.Spec.Storage = CatalogStorage{Size: "8Gi", StorageClassName: "fast"}

	claim := buildCatalogPodClaim(catalog)

	if claim.Metadata.Name != "house-catalog" || claim.Metadata.Namespace != "house" {
		t.Errorf("metadata = %+v, want the Catalog's own claim", claim.Metadata)
	}
	if len(claim.Spec.AccessModes) != 1 || claim.Spec.AccessModes[0] != accessModeReadWriteOnce {
		t.Errorf("accessModes = %v, want ReadWriteOnce", claim.Spec.AccessModes)
	}
	if claim.Spec.Resources.Requests["storage"] != "8Gi" {
		t.Errorf("storage = %q, want the Catalog's size", claim.Spec.Resources.Requests["storage"])
	}
	if claim.Spec.StorageClassName != "fast" {
		t.Errorf("storageClassName = %q, want the Catalog's class", claim.Spec.StorageClassName)
	}
	if len(claim.Metadata.OwnerReferences) != 1 ||
		claim.Metadata.OwnerReferences[0].Kind != "Catalog" {
		t.Errorf("ownerReferences = %+v, want the Catalog", claim.Metadata.OwnerReferences)
	}
}

// a claim that already stands is left alone, and a Catalog that names
// one of its own has none provisioned for it.
func TestStandCatalogPodClaimProvisionsOnlyWhatItOwns(t *testing.T) {
	named := housekeepingCatalog()
	named.Spec.Storage.ClaimName = "catalog-of-my-own"

	cases := []struct {
		name     string
		catalog  *NamespaceCatalog
		standing bool
		creates  int
	}{
		{name: "no claim yet", catalog: housekeepingCatalog(), creates: 1},
		{name: "a claim already bound", catalog: housekeepingCatalog(), standing: true},
		{name: "a claim the Catalog names", catalog: named},
	}
	for _, one := range cases {
		t.Run(one.name, func(t *testing.T) {
			cluster := newFakeCluster()
			if one.standing {
				cluster.claims["house-catalog"] = &PersistentVolumeClaim{
					Metadata: ObjectMeta{Name: "house-catalog", Namespace: "house"},
					Status:   PersistentVolumeClaimStatus{Phase: claimBound},
				}
			}

			if err := testOperator(t, cluster).standCatalogPodClaim(t.Context(), one.catalog); err != nil {
				t.Fatal(err)
			}

			if got := cluster.countRequests(http.MethodPost, "persistentvolumeclaims"); got != one.creates {
				t.Errorf("creates = %d, want %d", got, one.creates)
			}
		})
	}
}

// a create another writer got to first is success, and a read that
// fails for any other reason is a failure the pass reports.
func TestStandCatalogPodClaimAnswersTheServer(t *testing.T) {
	conflicted := newFakeCluster()
	conflicted.refuseCreate = true
	if err := testOperator(t, conflicted).standCatalogPodClaim(t.Context(), housekeepingCatalog()); err != nil {
		t.Fatalf("err = %v, want a conflict to read as success", err)
	}

	broken := newFakeCluster()
	broken.broken["/api/v1/namespaces/house/persistentvolumeclaims/house-catalog"] =
		http.StatusInternalServerError
	err := testOperator(t, broken).standCatalogPodClaim(t.Context(), housekeepingCatalog())
	if err == nil || !strings.Contains(err.Error(), "the API server is unwell") {
		t.Fatalf("err = %v, want the server's own message", err)
	}
}

// the pass finds the namespace's catalog pod among the member pods it
// read, and answers none for a namespace with no Catalog or no pod.
func TestCatalogPodOfFindsTheNamespacesOwn(t *testing.T) {
	house := readyCatalogPod("house", "house")
	elsewhere := readyCatalogPod("house", "studio")

	cases := []struct {
		name    string
		catalog *NamespaceCatalog
		pods    []Pod
		found   bool
	}{
		{name: "no Catalog at all", pods: []Pod{*house}},
		{name: "no pod yet", catalog: housekeepingCatalog()},
		{name: "a pod of another namespace", catalog: housekeepingCatalog(), pods: []Pod{*elsewhere}},
		{name: "its own pod", catalog: housekeepingCatalog(), pods: []Pod{*elsewhere, *house}, found: true},
	}
	for _, one := range cases {
		t.Run(one.name, func(t *testing.T) {
			got := catalogPodOf(one.catalog, one.pods)

			if (got != nil) != one.found {
				t.Fatalf("pod = %+v, want it found: %v", got, one.found)
			}
			if one.found && got.Metadata.Namespace != "house" {
				t.Errorf("pod = %+v, want the one in the Catalog's namespace", got.Metadata)
			}
		})
	}
}

// the catalog pod is replaced like every other pod this operator
// stands: a pod built from a different template is stale, so the pass
// deletes it and the pass after that creates the replacement. The pass
// that deletes it answers the pod with a deletionTimestamp, as the next
// pass reads it. A pod already on its way out is left alone, whatever
// its phase.
func TestStandCatalogPodReplacesAStalePod(t *testing.T) {
	stale := readyCatalogPod("house", "house")
	stale.Metadata.Annotations[templateHashAnnotation] = "an-older-template"
	leaving := readyCatalogPod("house", "house")
	leaving.Metadata.Annotations[templateHashAnnotation] = "an-older-template"
	leaving.Metadata.DeletionTimestamp = "2026-08-29T12:00:00Z"
	endedAndLeaving := readyCatalogPod("house", "house")
	endedAndLeaving.Status.Phase = podFailed
	endedAndLeaving.Metadata.DeletionTimestamp = "2026-08-29T12:00:00Z"

	cases := []struct {
		name    string
		live    *Pod
		deletes int
		leaving bool
	}{
		{name: "a stale pod", live: stale, deletes: 1, leaving: true},
		{name: "a pod already going", live: leaving, leaving: true},
		{name: "a Failed pod already going", live: endedAndLeaving, leaving: true},
		{name: "a pod that matches", live: readyCatalogPod("house", "house")},
	}
	for _, one := range cases {
		t.Run(one.name, func(t *testing.T) {
			cluster := newFakeCluster()
			cluster.pods["house-catalog-0"] = one.live

			pod, err := testOperator(t, cluster).standCatalogPod(t.Context(), housekeepingCatalog(), 0, 1, testNow)
			if err != nil {
				t.Fatal(err)
			}

			if pod == nil {
				t.Fatal("pod = nil, want the pod that stands")
			}
			if got := pod.Metadata.DeletionTimestamp != ""; got != one.leaving {
				t.Errorf("pod has a deletionTimestamp: %v, want %v", got, one.leaving)
			}
			if got := cluster.countRequests(http.MethodDelete, "pods"); got != one.deletes {
				t.Errorf("deletes = %d, want %d", got, one.deletes)
			}
		})
	}
}

// A failure to provision the claim ends the stand before any pod is
// created, because the pods would have nothing to mount.
func TestStandCatalogPodsReportsAFailedClaim(t *testing.T) {
	cluster := newFakeCluster()
	cluster.broken["/api/v1/namespaces/house/persistentvolumeclaims/house-catalog"] =
		http.StatusInternalServerError

	_, err := testOperator(t, cluster).standCatalogPods(t.Context(), housekeepingCatalog(), testNow)

	if err == nil {
		t.Fatal("err = nil, want the failure the stand could not read past")
	}
	if got := cluster.countRequests(http.MethodPost, "pods"); got != 0 {
		t.Errorf("pods = %d, want none stood over a claim the pass could not read", got)
	}
}
