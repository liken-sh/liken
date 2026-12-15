package main

import (
	"encoding/json"
	"net/http"
	"slices"
	"strings"
	"testing"
	"testing/synctest"
	"time"

	"github.com/liken-sh/liken/liken/api"
	"github.com/liken-sh/liken/liken/cluster"
)

const (
	teardownDeployment = "/apis/apps/v1/namespaces/flux-system/deployments/source-controller"
	teardownPods       = "/api/v1/namespaces/flux-system/pods"
	teardownSync       = "/apis/kustomize.toolkit.fluxcd.io/v1/namespaces/flux-system/kustomizations/flux-system"
	teardownRole       = "/apis/rbac.authorization.k8s.io/v1/clusterroles/liken-engine-planter"
)

type fluxRemovalAPI struct {
	live                       *cluster.Cluster
	restoreFinalizer           bool
	deletedVersion, deletedUID string
	accepted                   bool
	denyMethod, denyPath       string
	status                     int
	controller                 bool
	namespaceGone              bool
	finalizers                 []string
	syncGone                   bool
	writes                     []string
	patchVersion               string
}

func (f *fluxRemovalAPI) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	path := r.URL.Path
	if r.Method == f.denyMethod && path == f.denyPath {
		w.WriteHeader(f.status)
		w.Write([]byte("sensitive response body"))
		return
	}
	if r.Method != http.MethodGet {
		f.writes = append(f.writes, r.Method+" "+path)
	}
	version := "9"
	if f.patchVersion != "" {
		version = "10"
	}
	switch {
	case path == clusterPath("lab"):
		if f.live == nil {
			f.live = retractedCluster()
		}
		_ = json.NewEncoder(w).Encode(f.live)
	case path == fluxNamespacePath && !f.namespaceGone:
		if r.Method == http.MethodDelete {
			f.namespaceGone = true
		}
		w.Write([]byte(annotatedFluxNamespace))
	case path == teardownDeployment && f.controller:
		w.Write([]byte(`{"metadata":{"name":"source-controller","uid":"deployment-id","resourceVersion":"12"}}`))
	case path == teardownPods:
		w.Write([]byte(`{"items":[]}`))
	case path == teardownSync && !f.syncGone:
		switch r.Method {
		case http.MethodPatch:
			var patch struct {
				Metadata struct {
					Finalizers      []string `json:"finalizers"`
					ResourceVersion string   `json:"resourceVersion"`
				} `json:"metadata"`
			}
			if err := json.NewDecoder(r.Body).Decode(&patch); err != nil {
				http.Error(w, err.Error(), http.StatusBadRequest)
				return
			}
			f.patchVersion = patch.Metadata.ResourceVersion
			f.finalizers = patch.Metadata.Finalizers
			version = "10"
		case http.MethodDelete:
			var opts struct {
				Preconditions struct{ UID, ResourceVersion string }
			}
			if err := json.NewDecoder(r.Body).Decode(&opts); err != nil {
				http.Error(w, err.Error(), http.StatusBadRequest)
				return
			}
			f.deletedVersion, f.deletedUID = opts.Preconditions.ResourceVersion, opts.Preconditions.UID
			if f.restoreFinalizer {
				version = "11"
				f.finalizers = []string{"finalizers.fluxcd.io"}
			}
			if f.deletedVersion != "" && f.deletedVersion != version {
				http.Error(w, "conflict", http.StatusConflict)
				return
			}
			f.accepted = true
			f.syncGone = len(f.finalizers) == 0
		}
		_ = json.NewEncoder(w).Encode(map[string]any{"metadata": map[string]any{
			"uid": "sync-id", "resourceVersion": version, "finalizers": f.finalizers,
		}})
	default:
		http.NotFound(w, r)
	}
}

func TestTheFluxTeardownStopsAndReportsTheRefusedRequest(t *testing.T) {
	cases := []struct {
		name, method, path, reason string
	}{
		{"read namespace", http.MethodGet, fluxNamespacePath, "FluxNamespaceReadFailed"},
		{"read cluster", http.MethodGet, clusterPath("lab"), "FluxClusterReadFailed"},
		{"read deployment", http.MethodGet, teardownDeployment, "FluxDeploymentReadFailed"},
		{"delete deployment", http.MethodDelete, teardownDeployment, "FluxDeploymentDeleteFailed"},
		{"list pods", http.MethodGet, teardownPods, "FluxPodListFailed"},
		{"read sync", http.MethodGet, teardownSync, "FluxObjectReadFailed"},
		{"patch finalizers", http.MethodPatch, teardownSync, "FluxFinalizerPatchFailed"},
		{"delete sync", http.MethodDelete, teardownSync, "FluxObjectDeleteFailed"},
		{"delete cluster role", http.MethodDelete, teardownRole, "FluxObjectDeleteFailed"},
		{"delete namespace", http.MethodDelete, fluxNamespacePath, "FluxObjectDeleteFailed"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			f := &fluxRemovalAPI{denyMethod: tc.method, denyPath: tc.path, status: 403,
				controller: tc.path == teardownDeployment, finalizers: []string{"finalizers.fluxcd.io"},
				syncGone: tc.path == teardownRole || tc.path == fluxNamespacePath}
			c := testClient(t, f)
			got := tearDownFlux(c, retractedCluster())
			if got == nil || got.Type != fluxTeardownCondition || got.Status != api.ConditionFalse || got.Reason != tc.reason {
				t.Fatalf("got %+v, want FluxTeardown False with reason %s", got, tc.reason)
			}
			if !strings.Contains(got.Message, "403") || !strings.Contains(got.Message, tc.path) || strings.Contains(got.Message, "sensitive") {
				t.Errorf("got %q, want path and HTTP 403 without the response body", got.Message)
			}
			if f.namespaceGone || slices.Contains(f.writes, "DELETE "+teardownDeployment) {
				t.Errorf("unsafe writes after a failed check: %v", f.writes)
			}
		})
	}
}

func TestTheFluxTeardownWaitsForAnotherControllersFinalizer(t *testing.T) {
	f := &fluxRemovalAPI{finalizers: []string{"finalizers.fluxcd.io", "example.com/retain"}}
	c := testClient(t, f)
	got := tearDownFlux(c, retractedCluster())
	if got == nil || got.Reason != "FluxFinalizersPending" {
		t.Fatalf("got %+v, want FluxFinalizersPending", got)
	}
	if f.patchVersion != "9" || !slices.Equal(f.finalizers, []string{"example.com/retain"}) || f.namespaceGone {
		t.Fatalf("version %q, finalizers %v, namespace deleted %t, want a guarded patch that leaves the other finalizer in place", f.patchVersion, f.finalizers, f.namespaceGone)
	}
	if !slices.Contains(f.writes, "DELETE "+teardownSync) {
		t.Fatal("the other controller needs a deletion timestamp before it can release its finalizer")
	}
	f.syncGone = true
	if got := tearDownFlux(c, retractedCluster()); got != nil || !f.namespaceGone {
		t.Errorf("after finalization got %+v and namespace deleted %t, want teardown complete", got, f.namespaceGone)
	}
}

func TestTheFluxTeardownRetriesAConflictBeforeDeletingAnything(t *testing.T) {
	f := &fluxRemovalAPI{denyMethod: http.MethodPatch, denyPath: teardownSync, status: 409, finalizers: []string{"finalizers.fluxcd.io"}}
	c := testClient(t, f)
	got := tearDownFlux(c, retractedCluster())
	if got == nil || got.Reason != "FluxFinalizerPatchFailed" || len(f.writes) > 0 {
		t.Fatalf("got %+v and writes %v, want the conflict to stop deletion", got, f.writes)
	}
}

func TestTheFluxTeardownPublishesOneWarningAndClearsAfterRetry(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		doc := retractedCluster()
		doc.Metadata.Generation = 3
		apiServer := &fleetAPI{clusterDoc: doc}
		fleet := apiServer.handler()
		f := &fluxRemovalAPI{denyMethod: http.MethodGet, denyPath: teardownPods, status: 403, syncGone: true}
		reads, recorded := recordingReader(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			if strings.Contains(r.URL.Path, "flux-system") || r.Method == http.MethodDelete {
				f.ServeHTTP(w, r)
				return
			}
			fleet.ServeHTTP(w, r)
		}))
		cm, _ := fleetMetrics(t)
		step := func() {
			t.Helper()
			if err := reconcileFleet(reads, doc, "", &fluxProbe{}, &overduePodReports{}, cm, time.Now()); err != nil {
				t.Fatalf("reconciling the fleet: %v", err)
			}
			if apiServer.clusterStatus == nil {
				t.Fatal("no Cluster status published")
			}
			doc = apiServer.clusterStatus
		}
		step()
		current := api.FindCondition(doc.Status.Conditions, fluxTeardownCondition)
		if current == nil || current.Reason != "FluxPodListFailed" || current.ObservedGeneration != 3 {
			t.Fatalf("got %+v, want a refused list in generation 3", current)
		}
		step()
		if got := postedAbout(recorded, clusterKind, "lab"); !slices.Contains(got, "Warning FluxPodListFailed: "+current.Message) {
			t.Errorf("got %q, want a warning with the blocked step", got)
		}
		f.denyPath = ""
		step()
		if got := api.FindCondition(doc.Status.Conditions, fluxTeardownCondition); got != nil || !f.namespaceGone {
			t.Errorf("after retry got %+v, namespace deleted %t, want no condition and no namespace", got, f.namespaceGone)
		}
	})
}

func TestTheFluxTeardownRetriesAfterPermissionsReturn(t *testing.T) {
	for _, tc := range []struct{ method, path string }{
		{http.MethodGet, teardownPods},
		{http.MethodPatch, teardownSync},
		{http.MethodDelete, teardownRole},
	} {
		t.Run(tc.path, func(t *testing.T) {
			f := &fluxRemovalAPI{denyMethod: tc.method, denyPath: tc.path, status: 403, finalizers: []string{"finalizers.fluxcd.io"}}
			c := testClient(t, f)
			first := tearDownFlux(c, retractedCluster())
			again := tearDownFlux(c, retractedCluster())
			if first == nil || again == nil || first.Reason != again.Reason || f.namespaceGone {
				t.Fatalf("first refusal %+v, retry %+v, namespace deleted %t, want a persistent condition until access returns", first, again, f.namespaceGone)
			}
			f.denyPath = ""
			if got := tearDownFlux(c, retractedCluster()); got != nil || !f.namespaceGone || !f.syncGone {
				t.Errorf("after access returned got %+v, namespace deleted %t, sync deleted %t, want teardown complete", got, f.namespaceGone, f.syncGone)
			}
		})
	}
}
