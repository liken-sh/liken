package main

import (
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"

	core "k8s.io/api/core/v1"
	"k8s.io/apimachinery/pkg/api/equality"
	meta "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/apis/meta/v1/unstructured"
	"k8s.io/apimachinery/pkg/types"

	"github.com/liken-sh/liken/kubernetes/apiservertest"
	"github.com/liken-sh/liken/kubernetes/events/eventstest"
	"github.com/liken-sh/liken/kubernetes/informer"
	"github.com/liken-sh/liken/sqlite-operator/sqlite"
)

// controlPlane is the API server of a test: the objects, their watches with
// one field selector, and the status subresource.
type controlPlane struct {
	late time.Duration // how long a change takes to a watch
	*apiservertest.Server
	events eventstest.Events

	mu      sync.Mutex
	objects map[string]map[string]*unstructured.Unstructured
	history []clusterChange
	wake    chan struct{}
	away    bool
	refuse  func(*http.Request) bool
	hold    func(resource string, u *unstructured.Unstructured) bool // a status write that gets no answer
	left    chan struct{}                                            // closed when the server goes away
}

type clusterChange struct {
	resource, action string
	object           *unstructured.Unstructured
}

func newControlPlane(t testing.TB) *controlPlane {
	c := &controlPlane{objects: map[string]map[string]*unstructured.Unstructured{}, wake: make(chan struct{}), left: make(chan struct{})}
	c.Server = apiservertest.Start(t, c.events.Around(c))
	return c
}

// setAway makes the server refuse everything and ends its watches.
func (c *controlPlane) setAway(away bool) {
	c.mu.Lock()
	defer c.mu.Unlock()
	if away && !c.away {
		close(c.left)
	} else if !away && c.away {
		c.left = make(chan struct{})
	}
	c.away = away
}

func (c *controlPlane) put(resource string, object any) {
	raw, err := json.Marshal(object)
	if err != nil {
		panic(err)
	}
	u := &unstructured.Unstructured{}
	if err := json.Unmarshal(raw, u); err != nil {
		panic(err)
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	c.save(resource, u, false)
}

func (c *controlPlane) remove(resource, name string) {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.save(resource, c.objects[resource][name].DeepCopy(), true)
}

// save needs the lock.
func (c *controlPlane) save(resource string, u *unstructured.Unstructured, gone bool) {
	if c.objects[resource] == nil {
		c.objects[resource] = map[string]*unstructured.Unstructured{}
	}
	action, name := "ADDED", u.GetName()
	if c.objects[resource][name] != nil {
		action = "MODIFIED"
	}
	u.SetResourceVersion(strconv.Itoa(len(c.history) + 1))
	if u.GetUID() == "" {
		u.SetUID(types.UID("uid-of-" + name))
	}
	c.objects[resource][name] = u
	if gone {
		action = "DELETED"
		delete(c.objects[resource], name)
	}
	c.history = append(c.history, clusterChange{resource, action, u})
	close(c.wake)
	c.wake = make(chan struct{})
}

func (c *controlPlane) copies(t testing.TB) map[string]sqlite.DatabaseCopy {
	t.Helper()
	c.mu.Lock()
	defer c.mu.Unlock()
	found := map[string]sqlite.DatabaseCopy{}
	for _, u := range c.objects["databasecopies"] {
		o, err := informer.Convert[sqlite.DatabaseCopy](u)
		check(t, err)
		found[o.Spec.Node] = o
	}
	return found
}

func (c *controlPlane) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	c.mu.Lock()
	away := c.away || c.refuse != nil && c.refuse(r)
	c.mu.Unlock()
	if away {
		http.Error(w, "the server is away", http.StatusServiceUnavailable)
		return
	}
	w.Header().Set("Content-Type", "application/json")
	rest := strings.Split(strings.Trim(r.URL.Path, "/"), "/")[2:]
	if strings.HasPrefix(r.URL.Path, "/apis/") {
		rest = rest[1:]
	}
	if rest[0] == "namespaces" {
		rest = rest[2:]
	}
	resource := rest[0]
	field, value, _ := strings.Cut(strings.TrimPrefix(r.URL.Query().Get("fieldSelector"), "spec."), "=")
	selected := func(u *unstructured.Unstructured) bool {
		has, _, _ := unstructured.NestedString(u.Object, "spec", field)
		return field == "" || has == value
	}
	if r.URL.Query().Get("watch") == "true" {
		c.watch(w, r, resource, selected)
		return
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	enc := json.NewEncoder(w)
	switch {
	case r.Method == http.MethodGet && len(rest) == 1:
		items := []any{}
		for _, u := range c.objects[resource] {
			if selected(u) {
				items = append(items, u)
			}
		}
		enc.Encode(map[string]any{"apiVersion": "v1", "kind": "List", "metadata": map[string]string{"resourceVersion": strconv.Itoa(len(c.history))}, "items": items})
	case r.Method == http.MethodGet:
		u := c.objects[resource][rest[1]]
		if u == nil {
			w.WriteHeader(http.StatusNotFound)
			return
		}
		enc.Encode(u)
	case r.Method == http.MethodPost, r.Method == http.MethodPut:
		u := &unstructured.Unstructured{}
		if err := json.NewDecoder(io.LimitReader(r.Body, 3<<20)).Decode(u); err != nil {
			http.Error(w, err.Error(), http.StatusBadRequest)
			return
		}
		old := c.objects[resource][u.GetName()]
		if r.Method == http.MethodPost && old != nil || r.Method == http.MethodPut && (old == nil || old.GetResourceVersion() != u.GetResourceVersion()) {
			w.WriteHeader(http.StatusConflict)
			return
		}
		if len(rest) == 3 && rest[2] == "status" {
			if c.hold != nil && c.hold(resource, u) {
				http.Error(w, "no answer in time", http.StatusGatewayTimeout)
				return
			}
			next := old.DeepCopy()
			next.Object["status"] = u.Object["status"]
			if equality.Semantic.DeepEqual(next.Object, old.Object) {
				enc.Encode(old) // A write that changes nothing makes no new version.
				return
			}
			u = next
		}
		c.save(resource, u, false)
		enc.Encode(u)
	default:
		w.WriteHeader(http.StatusMethodNotAllowed)
	}
}

func (c *controlPlane) watch(w http.ResponseWriter, r *http.Request, resource string, selected func(*unstructured.Unstructured) bool) {
	send := func(action string, object any) {
		json.NewEncoder(w).Encode(map[string]any{"type": action, "object": object})
	}
	from, _ := strconv.Atoi(r.URL.Query().Get("resourceVersion"))
	c.mu.Lock()
	left := c.left
	if r.URL.Query().Get("sendInitialEvents") == "true" {
		from = len(c.history)
		for _, u := range c.objects[resource] {
			if selected(u) {
				send("ADDED", u)
			}
		}
		send("BOOKMARK", map[string]any{"apiVersion": "v1", "kind": "List", "metadata": map[string]any{
			"resourceVersion": fmt.Sprint(from), "annotations": map[string]string{"k8s.io/initial-events-end": "true"},
		}})
	}
	c.mu.Unlock()
	for {
		c.mu.Lock()
		wake, changes, late := c.wake, c.history[from:], c.late
		from = len(c.history)
		c.mu.Unlock()
		select {
		case <-r.Context().Done():
			return
		case <-left:
			return
		case <-time.After(late):
		}
		for _, change := range changes {
			if change.resource == resource && selected(change.object) {
				send(change.action, change.object)
			}
		}
		w.(http.Flusher).Flush()
		select {
		case <-r.Context().Done():
			return
		case <-left:
			return
		case <-wake:
		}
	}
}

const (
	databaseUID = "11111111-2222-4333-8444-555555555555"
	firstSchema = "CREATE TABLE plays (id TEXT NOT NULL PRIMARY KEY, position INTEGER NOT NULL DEFAULT 0);"
	nextSchema  = "CREATE TABLE plays (id TEXT NOT NULL PRIMARY KEY, position INTEGER NOT NULL DEFAULT 0, note TEXT NOT NULL DEFAULT '');"
)

// aDatabase needs two durable copies, on the nodes with the label.
func aDatabase(schema string) sqlite.Database {
	return sqlite.Database{
		TypeMeta:   meta.TypeMeta{APIVersion: sqlite.APIVersion, Kind: "Database"},
		ObjectMeta: meta.ObjectMeta{Name: "progress", Namespace: "test", UID: databaseUID, Generation: 1},
		Spec: sqlite.DatabaseSpec{Schema: schema, PageSize: testPages, Durable: sqlite.Durable{Copies: 2,
			NodeSelector: &meta.LabelSelector{MatchLabels: map[string]string{"example.com/durable": "true"}}}},
		Status: sqlite.DatabaseStatus{Schema: schema},
	}
}

func aNode(name string, durable bool) core.Node {
	return core.Node{
		TypeMeta:   meta.TypeMeta{APIVersion: "v1", Kind: "Node"},
		ObjectMeta: meta.ObjectMeta{Name: name, Labels: map[string]string{"example.com/durable": strconv.FormatBool(durable)}},
	}
}

// TestASelectorThatNobodyCanRead leaves the copy durable, because the edits that
// it confirmed still count on it.
func TestASelectorThatNobodyCanRead(t *testing.T) {
	w := newWorld(t, "a-keeper", "b-keeper")
	a, b := w.nodes["a-keeper"], w.nodes["b-keeper"]
	a.start().use()
	b.start().use()
	d := aDatabase(nextSchema)
	d.Spec.Durable.NodeSelector = &meta.LabelSelector{MatchExpressions: []meta.LabelSelectorRequirement{{Key: "example.com/durable", Operator: "Near"}}}
	w.api.put("databases", d)
	eventually(t, "a has the new Database", func() bool { return a.saved().Schema == nextSchema })
	equal(t, a.saved().Durable, true)
	a.notify().durable(a.set("one", 1))
}

// TestTheRegularComparison needs no edit and no event.
func TestTheRegularComparison(t *testing.T) {
	w := newWorld(t, "a-keeper", "b-keeper")
	w.pace.Compare = 100 * time.Millisecond
	a, b := w.nodes["a-keeper"], w.nodes["b-keeper"]
	a.start().use()
	b.start().use()
	a.becomesWhole()
	last := func() time.Time {
		at := make(chan time.Time, 1)
		a.ask(func(l *live) error { at <- l.compared["b-keeper"].at; return nil })
		return <-at
	}
	for range 3 {
		before := last()
		eventually(t, "a compares again", func() bool { return last().After(before) })
	}
}
