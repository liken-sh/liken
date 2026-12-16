package main

import (
	"encoding/json"
	"net/http"
	"slices"
	"sync/atomic"
	"testing"
	"testing/synctest"
	"time"

	"github.com/liken-sh/liken/kubernetes/apiservertest"
	"github.com/liken-sh/liken/liken/api"
	"github.com/liken-sh/liken/liken/kubernetes/fakeapi"
	"k8s.io/client-go/dynamic"
)

const namespacesPath = "/api/v1/namespaces"

func (l *fluxLab) writeNamespace(t *testing.T, method string, marked bool) {
	t.Helper()
	path := fluxNamespacePath
	if method == http.MethodPost {
		path = namespacesPath
	}
	ns := fakeapi.Object("v1", "Namespace", "", fluxNamespace, nil)
	if marked {
		ns["metadata"].(map[string]any)["annotations"] = map[string]string{featureAnnotation: "flux"}
	}
	body, _ := json.Marshal(ns)
	clearWake(l.wakes)
	if err := l.reads.client.RequestJSON(method, path, body, nil); err != nil {
		t.Fatal(err)
	}
	synctest.Wait()
}

func TestFluxNamespaceChangesWakeTheFleet(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		lab := newFluxLab(t)
		lab.writeNamespace(t, http.MethodPost, false)
		if len(lab.wakes) == 0 {
			t.Fatal("creating the Flux Namespace did not wake the fleet")
		}
		lab.writeNamespace(t, http.MethodPut, true)
		if len(lab.wakes) == 0 {
			t.Fatal("changing the Flux Namespace annotation did not wake the fleet")
		}
		lab.writeNamespace(t, http.MethodDelete, true)
		if len(lab.wakes) == 0 {
			t.Fatal("deleting the Flux Namespace did not wake the fleet")
		}
	})
}

func TestOnlyTheAPIConfirmsFluxOwnership(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		lab := newFluxLab(t)
		lab.writeNamespace(t, http.MethodPost, true)

		// The cache still shows the ownership mark after someone removed it.
		lab.fleet.Hold()
		lab.writeNamespace(t, http.MethodPut, false)
		if err := reconcile(lab.reads, "lab", newChannelPoller(), &lab.probe, &overduePodReports{}, lab.metrics); err != nil {
			t.Fatal(err)
		}
		if c := api.FindCondition(lab.cluster(t).Status.Conditions, fluxTeardownCondition); c == nil || c.Reason != "NotPlantedByLiken" {
			t.Fatalf("got %+v after ownership changed, want NotPlantedByLiken", c)
		}
		lab.fleet.Release()
		synctest.Wait()

		lab.writeNamespace(t, http.MethodDelete, false)
		lab.fleet.Forget()
		lab.pass(t)
		if slices.Contains(lab.fleet.Requests(), "GET "+fluxNamespacePath) {
			t.Fatal("the pass read the Namespace after the watch saw its deletion")
		}
		if c := api.FindCondition(lab.cluster(t).Status.Conditions, fluxTeardownCondition); c != nil {
			t.Fatalf("the Cluster retained %+v after Namespace deletion", c)
		}
	})
}

type namespaceAccess struct {
	*fakeapi.Server
	forbidden atomic.Bool
	denied    atomic.Int32
	t         *testing.T
}

func (a *namespaceAccess) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	if r.URL.Path == namespacesPath && r.Method == http.MethodGet {
		if got := r.URL.Query().Get("fieldSelector"); got != "metadata.name=flux-system" {
			a.t.Errorf("Namespace request selected %q, want only flux-system", got)
		}
		if a.forbidden.Load() {
			a.denied.Add(1)
			w.Header().Set("Content-Type", "application/json")
			w.WriteHeader(http.StatusForbidden)
			w.Write([]byte(`{"kind":"Status","apiVersion":"v1","status":"Failure","reason":"Forbidden","code":403}`))
			return
		}
	}
	a.Server.ServeHTTP(w, r)
}

func TestAnOlderRoleKeepsTheDirectFluxNamespaceRead(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		fake := &namespaceAccess{Server: newFleetAPI(time.Now()), t: t}
		fake.forbidden.Store(true)
		c, watcher := fleetClients(t, fake)
		reads := watchFleet(t.Context(), watcher, c, func() {}, func(string) {})
		awaitFleetCaches(t, reads)
		attempts := fake.denied.Load()
		if attempts == 0 {
			t.Fatal("the operator did not try the named Namespace watch")
		}
		renewFor(t, c, time.Minute, []string{"node-1", "node-2"})
		requests, _ := runPasses(t, fake.Server, reads)
		if !slices.Equal(requests, []string{"GET " + fluxNamespacePath}) {
			t.Fatalf("got %v with the older role, want one direct GET", requests)
		}
		if fake.denied.Load() != attempts {
			t.Fatalf("the operator kept requesting a forbidden Namespace watch after %d refusals", attempts)
		}
	})
}

func TestTheNamespaceWatchRecoversAfterLosingItsGrant(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		fake := &namespaceAccess{Server: newFleetAPI(time.Now()), t: t}
		server := apiservertest.Start(t, fake)
		watcher, err := dynamic.NewForConfig(server.Config())
		if err != nil {
			t.Fatal(err)
		}
		client := testClient(t, fake)
		reads := watchFleet(t.Context(), watcher, client, func() {}, func(string) {})
		awaitFleetCaches(t, reads)
		fake.forbidden.Store(true)
		server.SetDown(true)
		server.SetDown(false)
		renewFor(t, client, 10*time.Second, []string{"node-1", "node-2"})
		requests, _ := runPasses(t, fake.Server, reads)
		if fake.denied.Load() == 0 || !slices.Contains(requests, "GET "+fluxNamespacePath) {
			t.Fatalf("the watch received %d refusals and the pass sent %v, want a refusal and a direct Namespace read", fake.denied.Load(), requests)
		}

		fake.forbidden.Store(false)
		renewFor(t, client, time.Minute, []string{"node-1", "node-2"})
		requests, _ = runPasses(t, fake.Server, reads)
		if len(requests) != 0 {
			t.Fatalf("the pass sent %v after the Namespace watch recovered, want no requests", requests)
		}
	})
}
