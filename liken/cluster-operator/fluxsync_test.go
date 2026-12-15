package main

import (
	"context"
	"encoding/json"
	"io"
	"net/http"
	"strings"
	"sync/atomic"
	"testing"
	"testing/synctest"
	"time"

	"github.com/liken-sh/liken/kubernetes/events"
	"github.com/liken-sh/liken/kubernetes/events/eventstest"
	"github.com/liken-sh/liken/liken/api"
	"github.com/liken-sh/liken/liken/cluster"
	"github.com/liken-sh/liken/liken/kubernetes"
	"github.com/liken-sh/liken/liken/kubernetes/fakeapi"
	"github.com/liken-sh/liken/liken/kubernetes/watch"
)

const (
	sourceObjects = "/apis/source.toolkit.fluxcd.io/v1/namespaces/flux-system/gitrepositories"
	syncObjects   = "/apis/kustomize.toolkit.fluxcd.io/v1/namespaces/flux-system/kustomizations"
)

type fluxLab struct {
	reads          *fleetReader
	fleet, objects *fakeapi.Server
	recorded       *eventstest.Events
	wakes          chan struct{}
	metrics        *clusterMetrics
	serve          http.Handler
	watches        atomic.Int32
	probe          fluxProbe
}

func syncSource(branch string) map[string]any {
	return fakeapi.Object("source.toolkit.fluxcd.io/v1", "GitRepository", "flux-system", "flux-system", map[string]any{
		"spec": map[string]any{
			"url": "ssh://git@forge.example/fleet.git", "interval": "1m0s", "ref": map[string]any{"branch": branch},
			"secretRef": map[string]any{"name": "flux-system"}, "timeout": "1m0s",
		},
	})
}

func syncTarget(prune bool) map[string]any {
	return fakeapi.Object("kustomize.toolkit.fluxcd.io/v1", "Kustomization", "flux-system", "flux-system", map[string]any{
		"spec": map[string]any{
			"interval": "10m0s", "path": ".", "prune": prune,
			"sourceRef": map[string]any{"kind": "GitRepository", "name": "flux-system"},
		},
	})
}

func newFluxLab(t *testing.T) *fluxLab {
	t.Helper()
	l := &fluxLab{
		fleet: newFleetAPI(time.Now()),
		objects: fakeapi.New(map[string]*fakeapi.Collection{
			sourceObjects: {APIVersion: "source.toolkit.fluxcd.io/v1", Kind: "GitRepository", Items: []map[string]any{syncSource("main")}},
			syncObjects:   {APIVersion: "kustomize.toolkit.fluxcd.io/v1", Kind: "Kustomization", Items: []map[string]any{syncTarget(true)}},
		}),
		recorded: &eventstest.Events{},
		wakes:    make(chan struct{}, 1),
	}
	l.serve = l.objects
	handler := http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case sourceObjects, syncObjects:
			if r.Method != http.MethodGet || r.URL.Query().Get("fieldSelector") != "metadata.name=flux-system" {
				t.Errorf("unexpected sync request %s %s", r.Method, r.URL)
			}
			if r.URL.Query().Get("watch") == "true" {
				l.watches.Add(1)
				defer l.watches.Add(-1)
			}
			l.serve.ServeHTTP(w, r)
		case sourceObjects + "/flux-system", syncObjects + "/flux-system":
			t.Errorf("unexpected sync request %s %s", r.Method, r.URL)
			http.Error(w, "unexpected", 500)
		case fluxSecretPath:
			io.WriteString(w, `{"data":{"known_hosts":"Zm9yZ2UuZXhhbXBsZSBzc2gtZWQyNTUxOSBIT1NUS0VZ"}}`)
		case kustomizeControllerPath:
			io.WriteString(w, "{}")
		default:
			l.fleet.ServeHTTP(w, r)
		}
	})
	client, watcher := fleetClients(t, l.recorded.Around(handler))
	l.reads = watchFleet(t.Context(), watcher, client, watch.Signal(l.wakes), func(string) {})
	l.reads.recorder = events.New(t.Context(), client, component, events.Options{Instance: "test", Log: io.Discard})
	l.metrics, _ = fleetMetrics(t)
	awaitFleetCaches(t, l.reads)
	return l
}

func (l *fluxLab) cluster(t *testing.T) *cluster.Cluster {
	t.Helper()
	c, err := kubernetes.GetCluster(l.reads.client, "lab")
	if err != nil {
		t.Fatal(err)
	}
	return c
}

func (l *fluxLab) declare(t *testing.T, features map[string]*cluster.FeatureConfig) {
	t.Helper()
	c := l.cluster(t)
	c.Spec.Features = features
	c.Metadata.Generation++
	body, err := json.Marshal(c)
	if err != nil {
		t.Fatal(err)
	}
	if err := l.reads.client.RequestJSON(http.MethodPut, clusterPath("lab"), body, nil); err != nil {
		t.Fatal(err)
	}
	awaitClusterWrite(t, l.fleet, l.reads)
}

func (l *fluxLab) pass(t *testing.T) *api.Condition {
	t.Helper()
	if err := reconcile(l.reads, "lab", newChannelPoller(), &l.probe, &overduePodReports{}, l.metrics); err != nil {
		t.Fatal(err)
	}
	awaitClusterWrite(t, l.fleet, l.reads)
	return api.FindCondition(l.cluster(t).Status.Conditions, "FluxSyncReady")
}

func (l *fluxLab) expect(t *testing.T, status api.ConditionStatus, reason, detail string) *api.Condition {
	t.Helper()
	c := l.pass(t)
	if c == nil || c.Status != status || c.Reason != reason || !strings.Contains(c.Message, detail) || c.ObservedGeneration != l.cluster(t).Metadata.Generation {
		t.Fatalf("got %+v, want current FluxSyncReady=%s with reason %s and %q", c, status, reason, detail)
	}
	return c
}

func (l *fluxLab) edit(t *testing.T, path string, obj map[string]any, generation int) {
	t.Helper()
	method := http.MethodPut
	if obj == nil {
		method = http.MethodDelete
	} else {
		obj["metadata"].(map[string]any)["generation"] = generation
	}
	client := testClient(t, l.objects)
	body, err := json.Marshal(obj)
	if err != nil {
		t.Fatal(err)
	}
	if err := client.RequestJSON(method, path+"/flux-system", body, nil); err != nil {
		t.Fatal(err)
	}
	synctest.Wait()
}

func (l *fluxLab) expectEvent(t *testing.T, event string) {
	t.Helper()
	n := 0
	for _, line := range postedAbout(l.recorded, clusterKind, "lab") {
		if strings.HasPrefix(line, event+": ") {
			n++
		}
	}
	if n != 1 {
		t.Fatalf("got %d %s events, want one", n, event)
	}
}

func TestTheFluxObserverTracksDriftWithoutWritingThePair(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		l := newFluxLab(t)
		l.declare(t, fluxCluster().Spec.Features)
		l.pass(t)
		l.expect(t, api.ConditionTrue, "FluxSyncMatches", "")
		l.expectEvent(t, "Normal FluxSyncMatches")
		l.objects.Forget()
		l.fleet.Forget()
		l.expect(t, api.ConditionTrue, "FluxSyncMatches", "")
		if got := l.objects.Requests(); len(got) > 0 {
			t.Errorf("settled pass sent %v", got)
		}
		for _, req := range l.fleet.Requests() {
			if strings.HasPrefix(req, "PUT ") {
				t.Errorf("settled pass wrote %s", req)
			}
		}
		clearWake(l.wakes)
		l.edit(t, sourceObjects, syncSource("other"), 2)
		if len(l.wakes) == 0 {
			t.Fatal("source edit did not wake the operator")
		}
		l.expect(t, api.ConditionFalse, "FluxSyncDiffers", "ref.branch")
		clearWake(l.wakes)
		l.edit(t, syncObjects, syncTarget(false), 2)
		if len(l.wakes) == 0 {
			t.Fatal("sync edit did not wake the operator")
		}
		l.expect(t, api.ConditionFalse, "FluxSyncDiffers", "prune")
		l.expectEvent(t, "Warning FluxSyncDiffers")
		clearWake(l.wakes)
		target := syncTarget(false)
		target["status"] = map[string]any{"observedGeneration": 2}
		l.edit(t, syncObjects, target, 2)
		if len(l.wakes) != 0 {
			t.Fatal("a status-only update woke the operator")
		}
		l.edit(t, sourceObjects, syncSource("main"), 3)
		l.edit(t, syncObjects, syncTarget(true), 3)
		l.expect(t, api.ConditionTrue, "FluxSyncMatches", "")
		l.edit(t, syncObjects, nil, 0)
		l.expect(t, api.ConditionFalse, "FluxSyncMissing", "Kustomization")
	})
}

func clearWake(wakes <-chan struct{}) {
	select {
	case <-wakes:
	default:
	}
}

func TestTheFluxObserverStopsWithTheFeature(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		l := newFluxLab(t)
		l.declare(t, fluxCluster().Spec.Features)
		l.pass(t)
		l.expect(t, api.ConditionTrue, "FluxSyncMatches", "")
		l.declare(t, nil)
		if c := l.pass(t); c != nil || l.watches.Load() != 0 {
			t.Fatalf("after removal got %+v and %d watches", c, l.watches.Load())
		}
		l.edit(t, sourceObjects, syncSource("other"), 2)
		l.declare(t, fluxCluster().Spec.Features)
		l.pass(t)
		l.expect(t, api.ConditionFalse, "FluxSyncDiffers", "ref.branch")
		l.declare(t, map[string]*cluster.FeatureConfig{"flux": {}})
		l.expect(t, api.ConditionFalse, "FluxConfigInvalid", "repository")
	})
}

func TestAFailedFluxReadDoesNotBlockRebootTurns(t *testing.T) {
	for _, tc := range []struct {
		code      int
		onlyWatch bool
		detail    string
	}{{403, false, "permission"}, {404, false, "API"}, {403, true, "watch"}} {
		t.Run(tc.detail, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				l := newFluxLab(t)
				var allow atomic.Bool
				l.serve = http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
					if !allow.Load() && (!tc.onlyWatch || r.URL.Query().Get("watch") == "true") {
						http.Error(w, "unavailable", tc.code)
						return
					}
					l.objects.ServeHTTP(w, r)
				})
				l.declare(t, fluxCluster().Spec.Features)
				awaitTurnOf(t, l.reads.client, "node-2")
				l.pass(t)
				renewFor(t, l.reads.client, kubernetes.HeartbeatStaleAfter+time.Second, []string{"node-1", "node-2"})
				l.expect(t, api.ConditionUnknown, "FluxSyncUnavailable", tc.detail)
				if turns := l.cluster(t).Status.RebootTurns; len(turns) != 1 || turns[0].Machine != "node-2" {
					t.Fatalf("got turns %+v, want node-2", turns)
				}
				l.expectEvent(t, "Warning FluxSyncUnavailable")
				allow.Store(true)
				renewFor(t, l.reads.client, 2*time.Minute, []string{"node-1", "node-2"})
				l.expect(t, api.ConditionTrue, "FluxSyncMatches", "")
			})
		})
	}
}

func TestTheFluxObserverDoesNotWaitForItsFirstRead(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		l := newFluxLab(t)
		l.serve = http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { <-r.Context().Done() })
		l.declare(t, fluxCluster().Spec.Features)
		l.expect(t, api.ConditionUnknown, "FluxSyncStarting", "waiting")
		l.expectEvent(t, "Normal FluxSyncStarting")
		l.declare(t, nil)
		l.pass(t)
	})
}

func TestTheFluxObserverDropsAnOldMatchOnWatchFailure(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		l := newFluxLab(t)
		var deny atomic.Bool
		var cancel context.CancelFunc
		l.serve = http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			if r.URL.Path == sourceObjects && r.URL.Query().Get("watch") == "true" {
				if deny.Load() {
					http.Error(w, "unavailable", http.StatusForbidden)
					return
				}
				ctx, stop := context.WithCancel(r.Context())
				defer stop()
				cancel = stop
				r = r.WithContext(ctx)
			}
			l.objects.ServeHTTP(w, r)
		})
		l.declare(t, fluxCluster().Spec.Features)
		l.pass(t)
		l.expect(t, api.ConditionTrue, "FluxSyncMatches", "")
		deny.Store(true)
		cancel()
		renewFor(t, l.reads.client, 5*time.Second, []string{"node-1", "node-2"})
		l.expect(t, api.ConditionUnknown, "FluxSyncUnavailable", "watch")
		l.edit(t, sourceObjects, syncSource("other"), 2)
		deny.Store(false)
		renewFor(t, l.reads.client, 2*time.Minute, []string{"node-1", "node-2"})
		l.expect(t, api.ConditionFalse, "FluxSyncDiffers", "ref.branch")
	})
}
