package main

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"testing/synctest"
	"time"

	apps "k8s.io/api/apps/v1"
	core "k8s.io/api/core/v1"
	meta "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/apis/meta/v1/unstructured"
	"k8s.io/apimachinery/pkg/types"

	"github.com/liken-sh/liken/kubernetes/apiclient"
	"github.com/liken-sh/liken/kubernetes/apiservertest"
	"github.com/liken-sh/liken/kubernetes/election/electiontest"
	"github.com/liken-sh/liken/kubernetes/events/eventstest"
	"github.com/liken-sh/liken/kubernetes/informer"
	"github.com/liken-sh/liken/sqlite-operator/sqlite"
)

type change struct {
	resource, action string
	object           *unstructured.Unstructured
}

type controlAPI struct {
	mu       sync.Mutex
	objects  map[string]map[string]*unstructured.Unstructured
	history  []change
	wake     chan struct{}
	recorded eventstest.Events
	lease    *electiontest.Server
	metrics  *operatorMetrics
	// With staleDelete, each object has changed when a DELETE names its version.
	staleDelete atomic.Bool
	// late is the resource whose watch brings nothing for now.
	late atomic.Value
	// refused is the resource whose creates get a 403.
	refused atomic.Value
}

func startControl(t *testing.T, d sqlite.Database, nodes ...core.Node) *controlAPI {
	a, server := newControl(t, d, nodes...)
	ctx, cancel := context.WithTimeout(t.Context(), 10*time.Minute)
	t.Cleanup(cancel)
	a.start(t, ctx, server)
	return a
}

// newControl returns the API server of an operator that start runs.
func newControl(t *testing.T, d sqlite.Database, nodes ...core.Node) (*controlAPI, *apiservertest.Server) {
	a := &controlAPI{objects: make(map[string]map[string]*unstructured.Unstructured), wake: make(chan struct{}), lease: electiontest.New("sqlite-operator", "system"), metrics: newOperatorMetrics()}
	a.change("databases", d)
	for _, n := range nodes {
		a.change("nodes", n)
	}
	a.change("pods", core.Pod{
		TypeMeta:   meta.TypeMeta{Kind: "Pod", APIVersion: "v1"},
		ObjectMeta: meta.ObjectMeta{Name: "operator", Namespace: "system"},
		Spec:       core.PodSpec{Containers: []core.Container{{Name: "operator", Image: "example:v1"}}},
	})
	a.change("daemonsets", availableAgents())
	return a, apiservertest.Start(t, a.recorded.Around(a))
}

// start runs the operator until ctx ends, or the test.
func (a *controlAPI) start(t *testing.T, ctx context.Context, s *apiservertest.Server) {
	watch, err := informer.ForConfig(s.Config())
	check(t, err)
	signing, err := signerSettings(func(string) string { return "" })
	check(t, err)
	ctx, cancel := context.WithCancel(ctx)
	p := process{client: apiclient.New(apiservertest.Host, s.Client(), ""), watcher: watch, lease: a.lease.Config(t), pod: "operator", namespace: "system", check: checkTestSchema, signing: signing, metrics: a.metrics}
	done := make(chan error, 1)
	go func() { done <- p.operate(ctx) }()
	t.Cleanup(func() {
		cancel()
		select {
		case err := <-done:
			check(t, err)
			// Bound shutdown even if a watch never joins.
		case <-time.After(time.Minute):
			t.Fatal("operator did not stop")
		}
		equal(t, a.lease.Holder(), "")
	})
	synctest.Wait()
	equal(t, a.lease.Holder() != "", true)
}

func availableAgents() apps.DaemonSet {
	return apps.DaemonSet{
		TypeMeta:   meta.TypeMeta{Kind: "DaemonSet", APIVersion: "apps/v1"},
		ObjectMeta: meta.ObjectMeta{Name: "sqlite-operator-node", Namespace: "system", Generation: 1},
		Status:     apps.DaemonSetStatus{ObservedGeneration: 1, DesiredNumberScheduled: 2, NumberAvailable: 2, UpdatedNumberScheduled: 2},
	}
}

func (a *controlAPI) reasons() []string {
	var out []string
	for _, e := range a.recorded.About("Database", "example") {
		out = append(out, e.Reason)
	}
	return out
}

// ready gives a Deployment its pods, one on each of the nodes.
func (a *controlAPI) ready(d apps.Deployment, nodes ...string) {
	for _, u := range a.all("pods") {
		if u.GetLabels()[placementLabel] == d.Spec.Template.Labels[placementLabel] {
			a.remove("pods", u.GetName())
		}
	}
	for _, node := range nodes {
		a.change("pods", keeperOn(d, node))
	}
	n := int32(len(nodes))
	d.Status = apps.DeploymentStatus{ObservedGeneration: d.Generation, Replicas: *d.Spec.Replicas, UpdatedReplicas: *d.Spec.Replicas, ReadyReplicas: n, AvailableReplicas: n}
	a.change("deployments", d)
}

func keeperOn(d apps.Deployment, node string) core.Pod {
	p := core.Pod{
		TypeMeta:   meta.TypeMeta{Kind: "Pod", APIVersion: "v1"},
		ObjectMeta: meta.ObjectMeta{Name: d.Name + "-" + node, Namespace: d.Namespace, UID: types.UID("pod-" + node), Labels: d.Spec.Template.Labels},
		Spec:       d.Spec.Template.Spec,
		Status:     core.PodStatus{Phase: core.PodRunning, Conditions: []core.PodCondition{{Type: core.PodReady, Status: core.ConditionTrue}}},
	}
	p.Spec.NodeName = node
	return p
}

func (a *controlAPI) change(resource string, obj any) {
	b, _ := json.Marshal(obj)
	u := new(unstructured.Unstructured)
	if err := json.Unmarshal(b, u); err != nil {
		panic(err)
	}
	a.mu.Lock()
	a.save(resource, u, false)
	a.mu.Unlock()
	synctest.Wait()
}

func (a *controlAPI) remove(resource, name string) {
	a.mu.Lock()
	a.save(resource, a.objects[resource][name].DeepCopy(), true)
	a.mu.Unlock()
	synctest.Wait()
}

func (a *controlAPI) save(resource string, obj *unstructured.Unstructured, remove bool) {
	if a.objects[resource] == nil {
		a.objects[resource] = make(map[string]*unstructured.Unstructured)
	}
	action := "ADDED"
	key := obj.GetName()
	if a.objects[resource][key] != nil {
		action = "MODIFIED"
	}
	obj.SetResourceVersion(strconv.Itoa(len(a.history) + 1))
	if obj.GetUID() == "" {
		obj.SetUID("child")
	}
	if at := obj.GetCreationTimestamp(); at.IsZero() {
		obj.SetCreationTimestamp(meta.Now())
	}
	if obj.GetGeneration() == 0 {
		obj.SetGeneration(1)
	}
	a.objects[resource][key] = obj
	if remove {
		action = "DELETED"
		delete(a.objects[resource], key)
	}
	a.history = append(a.history, change{resource, action, obj})
	close(a.wake)
	a.wake = make(chan struct{})
}

func (a *controlAPI) all(resource string) []*unstructured.Unstructured {
	a.mu.Lock()
	defer a.mu.Unlock()
	var out []*unstructured.Unstructured
	for _, u := range a.objects[resource] {
		out = append(out, u)
	}
	return out
}

func only[T any](t *testing.T, a *controlAPI, resource string) T {
	t.Helper()
	items := a.all(resource)
	equal(t, len(items), 1)
	item, err := informer.Convert[T](items[0])
	check(t, err)
	return item
}

func (a *controlAPI) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Content-Type", "application/json")
	path := strings.Split(strings.Trim(r.URL.Path, "/"), "/")
	rest := path[2:]
	if path[0] == "apis" {
		rest = path[3:]
	}
	if rest[0] == "namespaces" {
		rest = rest[2:]
	}
	resource := rest[0]
	if r.URL.Query().Get("watch") == "true" {
		a.watch(w, r, resource)
		return
	}
	a.mu.Lock()
	defer a.mu.Unlock()
	enc := json.NewEncoder(w)
	if r.Method == "GET" && len(rest) == 1 {
		items := []any{}
		for _, o := range a.objects[resource] {
			items = append(items, o)
		}
		enc.Encode(map[string]any{"apiVersion": "v1", "kind": "List", "metadata": map[string]string{"resourceVersion": strconv.Itoa(len(a.history))}, "items": items})
		return
	}
	if r.Method == "POST" && a.refused.Load() == resource {
		w.WriteHeader(403)
		return
	}
	if len(rest) != 3 && r.Method == "POST" || r.Method == "PUT" {
		obj := new(unstructured.Unstructured)
		if err := json.NewDecoder(io.LimitReader(r.Body, 3<<20)).Decode(obj); err != nil {
			http.Error(w, err.Error(), 400)
			return
		}
		prev := a.objects[resource][obj.GetName()]
		if r.Method == "POST" && prev != nil || r.Method == "PUT" && (prev == nil || prev.GetResourceVersion() != obj.GetResourceVersion()) {
			w.WriteHeader(409)
			return
		}
		if len(rest) == 3 && rest[2] == "status" {
			updated := prev.DeepCopy()
			updated.Object["status"] = obj.Object["status"]
			obj = updated
		}
		a.save(resource, obj, false)
		enc.Encode(obj)
		return
	}
	obj := a.objects[resource][rest[1]]
	if obj == nil {
		w.WriteHeader(404)
		return
	}
	switch {
	case r.Method == "DELETE" && !a.isAsked(r, obj):
		w.WriteHeader(409)
		return
	case r.Method == "DELETE" || len(rest) == 3 && rest[2] == "eviction":
		obj = obj.DeepCopy()
		if len(obj.GetFinalizers()) == 0 {
			a.save(resource, obj, true)
		} else {
			obj.SetDeletionTimestamp(new(meta.Now()))
			a.save(resource, obj, false)
		}
	case r.Method == "PATCH":
		// The operator patches only the finalizers.
		var patch metaOnly
		if err := json.NewDecoder(r.Body).Decode(&patch); err != nil {
			http.Error(w, err.Error(), 400)
			return
		}
		if patch.ResourceVersion != obj.GetResourceVersion() {
			w.WriteHeader(409)
			return
		}
		obj = obj.DeepCopy()
		obj.SetFinalizers(patch.Finalizers)
		a.save(resource, obj, obj.GetDeletionTimestamp() != nil && len(patch.Finalizers) == 0)
	}
	enc.Encode(obj)
}

// isAsked is whether the object is the one that the request names.
func (a *controlAPI) isAsked(r *http.Request, obj *unstructured.Unstructured) bool {
	var o meta.DeleteOptions
	json.NewDecoder(r.Body).Decode(&o) // Most requests have no body.
	p := o.Preconditions
	return p == nil || p.ResourceVersion == nil || *p.ResourceVersion == obj.GetResourceVersion() && !a.staleDelete.Load()
}

func (a *controlAPI) watch(w http.ResponseWriter, r *http.Request, resource string) {
	send := func(action string, obj any) { json.NewEncoder(w).Encode(map[string]any{"type": action, "object": obj}) }
	from, _ := strconv.Atoi(r.URL.Query().Get("resourceVersion"))
	if r.URL.Query().Get("sendInitialEvents") == "true" {
		a.mu.Lock()
		from = len(a.history)
		for _, o := range a.objects[resource] {
			send("ADDED", o)
		}
		a.mu.Unlock()
		send("BOOKMARK", map[string]any{
			"apiVersion": "v1", "kind": "List", "metadata": map[string]any{
				"resourceVersion": fmt.Sprint(from),
				"annotations":     map[string]string{"k8s.io/initial-events-end": "true"},
			},
		})
	}
	for {
		a.mu.Lock()
		wake, changes := a.wake, a.history[from:]
		if a.late.Load() == resource {
			changes = nil
		} else {
			from = len(a.history)
		}
		a.mu.Unlock()
		for _, c := range changes {
			if c.resource == resource {
				send(c.action, c.object)
			}
		}
		w.(http.Flusher).Flush()
		select {
		case <-r.Context().Done():
			return
		case <-wake:
			// End a quiet watch as the API server does.
		case <-time.After(time.Hour):
			return
		}
	}
}
