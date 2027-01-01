package main

// A fake API server that stores the kinds that the operator watches. It
// uses the in-memory connections of apiservertest, so each test runs in
// a synctest bubble on the fake clock.

import (
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"slices"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"

	jsonpatch "gopkg.in/evanphx/json-patch.v4"

	"github.com/liken-sh/liken/kubernetes/apiclient"
	"github.com/liken-sh/liken/kubernetes/apiservertest"
	"github.com/liken-sh/liken/kubernetes/events/eventstest"
	"github.com/liken-sh/liken/kubernetes/resourceslice"
)

// kinds has the apiVersion and kind of the objects of each collection.
var kinds = map[string][2]string{
	portsPath:        {apiVersion, portKind},
	connectionsPath:  {apiVersion, connectionKind},
	synthesizersPath: {apiVersion, synthesizerKind},
	clocksPath:       {apiVersion, clockKind},
	sequencersIn:     {apiVersion, sequencerKind},
	podsIn:           {"v1", "Pod"},
	nodesPath:        {"v1", "Node"},
	claimsPath:       {"resource.k8s.io/v1", "ResourceClaim"},

	resourceslice.Path: {"resource.k8s.io/v1", "ResourceSlice"},
}

// Every object of a namespace is in the namespace studio.
const (
	claimsPath   = "/apis/resource.k8s.io/v1/namespaces/studio/resourceclaims"
	sequencersIn = "/apis/" + apiVersion + "/namespaces/studio/sequencers"
	podsIn       = "/api/v1/namespaces/studio/pods"
)

// everywhere has the path that lists a kind in all namespaces.
var everywhere = map[string]string{
	"/apis/resource.k8s.io/v1/resourceclaims": claimsPath,
	sequencersPath: sequencersIn,
	"/api/v1/pods": podsIn,
}

// fakeEvent is one change of an object. before is nil for a new one.
type fakeEvent struct {
	collection    string
	before, after map[string]any
	version       int
}

type fakeAPI struct {
	server   *apiservertest.Server
	recorded *eventstest.Events

	mu      sync.Mutex
	version int
	objects map[string]map[string]map[string]any // collection, name, object
	events  []fakeEvent
	changed chan struct{}

	// writes has the method and path of each write that succeeded.
	writes []string

	// tries counts the status writes to each path, also the refused ones.
	tries map[string]int

	// refuseStatus is the number of next status writes to reject with a
	// 503, as an API server does while it restarts.
	refuseStatus int

	// noCreate has the collections whose new objects a quota refuses.
	noCreate map[string]bool

	// noPatch refuses to patch any object, as a ClusterRole of an earlier release
	// does.
	noPatch bool

	// noStatusIn is the collection whose status writes return 503, or "".
	noStatusIn string

	// forbidden has the collections that RBAC doesn't let anyone read.
	forbidden map[string]bool

	// unwatched has the collections that RBAC lets the operator list and not
	// watch.
	unwatched map[string]bool

	// listTakes is the time between the headers of a streaming list and its
	// objects, and statusTakes is the time of a status write.
	listTakes, statusTakes time.Duration
}

func startFakeAPI(t *testing.T) *fakeAPI {
	api := &fakeAPI{objects: map[string]map[string]map[string]any{}, changed: make(chan struct{}), forbidden: map[string]bool{}, unwatched: map[string]bool{}, noCreate: map[string]bool{}, tries: map[string]int{}, recorded: &eventstest.Events{}}
	for collection := range kinds {
		api.objects[collection] = map[string]map[string]any{}
	}
	api.server = apiservertest.Start(t, api.recorded.Around(api))
	// The reflector can sleep through a backoff without watching its
	// context. The bubble can't end before that sleep does.
	t.Cleanup(func() { time.Sleep(time.Minute) })
	return api
}

func synthClient(w *world) *apiclient.Client {
	return apiclient.New(apiservertest.Host, w.api.server.Client(), "")
}

func clone(object any) map[string]any {
	var out map[string]any
	body, _ := json.Marshal(object)
	_ = json.Unmarshal(body, &out)
	return out
}

func meta(object map[string]any) map[string]any { return object["metadata"].(map[string]any) }

// store saves an object at the next version and wakes every watch. A nil
// object deletes the one that is there. The caller holds mu.
func (a *fakeAPI) store(collection, name string, object map[string]any) map[string]any {
	a.version++
	event := fakeEvent{collection: collection, before: a.objects[collection][name], version: a.version}
	if object == nil {
		delete(a.objects[collection], name)
	} else {
		event.after = clone(object)
		meta(event.after)["resourceVersion"] = strconv.Itoa(a.version)
		a.objects[collection][name] = event.after
	}
	a.events = append(a.events, event)
	close(a.changed)
	a.changed = make(chan struct{})
	return event.after
}

// put creates an object, or replaces its spec as kubectl apply does. A
// Node keeps no generation, and put replaces its status too.
func (a *fakeAPI) put(collection, name string, value any) {
	a.mu.Lock()
	defer a.mu.Unlock()
	object := clone(value)
	object["apiVersion"], object["kind"] = kinds[collection][0], kinds[collection][1]
	stored, exists := a.objects[collection][name]
	if !exists {
		meta(object)["uid"], meta(object)["generation"] = fmt.Sprintf("uid-%s-%d", name, a.version), 1
		a.store(collection, name, object)
		return
	}
	meta(object)["uid"], meta(object)["generation"] = meta(stored)["uid"], meta(stored)["generation"].(float64)+1
	if collection != nodesPath {
		object["status"] = stored["status"]
	}
	a.store(collection, name, object)
}

func (a *fakeAPI) forbid(collection string, forbidden bool) {
	a.mu.Lock()
	defer a.mu.Unlock()
	a.forbidden[collection] = forbidden
}

func (a *fakeAPI) statusTries(path string) int {
	a.mu.Lock()
	defer a.mu.Unlock()
	return a.tries[path]
}

func (a *fakeAPI) refuseCreate(collection string, refused bool) {
	a.mu.Lock()
	defer a.mu.Unlock()
	a.noCreate[collection] = refused
}

func (a *fakeAPI) remove(collection, name string) {
	a.mu.Lock()
	defer a.mu.Unlock()
	a.store(collection, name, nil)
}

func (a *fakeAPI) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Content-Type", "application/json")
	selected := selection(r)
	if within, all := everywhere[r.URL.Path]; all {
		r.URL.Path = within
	}
	if _, collection := kinds[r.URL.Path]; collection {
		a.mu.Lock()
		forbidden, full := a.forbidden[r.URL.Path] || a.unwatched[r.URL.Path] && r.URL.Query().Get("watch") == "true", a.noCreate[r.URL.Path]
		a.mu.Unlock()
		switch {
		case forbidden:
			w.WriteHeader(http.StatusForbidden)
		case r.Method == http.MethodPost && full:
			http.Error(w, "exceeded quota: pods", http.StatusUnprocessableEntity)
		case r.Method == http.MethodPost:
			a.create(w, r, r.URL.Path)
		case r.URL.Query().Get("watch") == "true":
			a.watch(w, r, r.URL.Path, selected)
		default:
			a.list(w, r.URL.Path, selected)
		}
		return
	}
	path, status := strings.CutSuffix(r.URL.Path, "/status")
	if status {
		time.Sleep(a.statusTakes)
	}
	at := strings.LastIndex(path, "/")
	collection, name := path[:at], path[at+1:]
	a.mu.Lock()
	defer a.mu.Unlock()
	object, exists := a.objects[collection][name]
	switch {
	case !exists:
		w.WriteHeader(http.StatusNotFound)
	case status && (r.Method == http.MethodPut || r.Method == http.MethodPatch):
		a.tries[path]++
		a.writeStatus(w, r, collection, object)
	case r.Method == http.MethodPut:
		a.replace(w, r, collection, object)
	case r.Method == http.MethodPatch:
		a.patch(w, r, collection, object)
	case r.Method == http.MethodGet:
		_ = json.NewEncoder(w).Encode(object)
	case r.Method == http.MethodDelete && !allowsDelete(r, object):
		w.WriteHeader(http.StatusConflict)
	case r.Method == http.MethodDelete:
		a.store(collection, name, nil)
		a.writes = append(a.writes, "DELETE "+name)
		_, _ = w.Write([]byte("{}"))
	default:
		w.WriteHeader(http.StatusMethodNotAllowed)
	}
}

// allowsDelete checks the UID of a delete's preconditions.
func allowsDelete(r *http.Request, object map[string]any) bool {
	var options struct {
		Preconditions struct{ UID string } `json:"preconditions"`
	}
	_ = json.NewDecoder(r.Body).Decode(&options)
	return options.Preconditions.UID == "" || options.Preconditions.UID == meta(object)["uid"]
}

// selection returns whether an object matches the field selector and the
// label selector of a request. The CRDs make status.node selectable.
func selection(r *http.Request) func(map[string]any) bool {
	field, value, selects := strings.Cut(r.URL.Query().Get("fieldSelector"), "=")
	part, key, _ := strings.Cut(field, ".")
	label, wanted, labeled := strings.Cut(r.URL.Query().Get("labelSelector"), "=")
	return func(object map[string]any) bool {
		if object == nil {
			return false
		}
		within, _ := object[part].(map[string]any)
		labels, _ := meta(object)["labels"].(map[string]any)
		return (!selects || within[key] == value) && (!labeled || labels[label] == wanted)
	}
}

func (a *fakeAPI) list(w http.ResponseWriter, collection string, selected func(map[string]any) bool) {
	a.mu.Lock()
	defer a.mu.Unlock()
	items := []any{}
	for _, object := range a.objects[collection] {
		if selected(object) {
			items = append(items, object)
		}
	}
	_ = json.NewEncoder(w).Encode(map[string]any{
		"apiVersion": kinds[collection][0], "kind": kinds[collection][1] + "List",
		"metadata": map[string]any{"resourceVersion": strconv.Itoa(a.version)}, "items": items,
	})
}

// watch serves a watch as the API server does. An object that starts to
// match the selector is ADDED, and one that stops is DELETED.
func (a *fakeAPI) watch(w http.ResponseWriter, r *http.Request, collection string, selected func(map[string]any) bool) {
	send := func(kind string, object map[string]any) {
		body, _ := json.Marshal(map[string]any{"type": kind, "object": object})
		_, _ = fmt.Fprintf(w, "%s\n", body)
	}
	if a.listTakes > 0 {
		w.(http.Flusher).Flush()
		time.Sleep(a.listTakes)
	}
	a.mu.Lock()
	from, _ := strconv.Atoi(r.URL.Query().Get("resourceVersion"))
	if r.URL.Query().Get("sendInitialEvents") == "true" {
		for _, object := range a.objects[collection] {
			if selected(object) {
				send("ADDED", object)
			}
		}
		from = a.version
		send("BOOKMARK", map[string]any{"apiVersion": kinds[collection][0], "kind": kinds[collection][1], "metadata": map[string]any{
			"resourceVersion": strconv.Itoa(from), "annotations": map[string]any{"k8s.io/initial-events-end": "true"},
		}})
	}
	a.mu.Unlock()
	for {
		a.mu.Lock()
		changed := a.changed
		for _, event := range a.events {
			if event.collection != collection || event.version <= from {
				continue
			}
			from = event.version
			switch before, after := selected(event.before), selected(event.after); {
			case before && after:
				send("MODIFIED", event.after)
			case after:
				send("ADDED", event.after)
			case before:
				gone := clone(event.before)
				meta(gone)["resourceVersion"] = strconv.Itoa(event.version)
				send("DELETED", gone)
			}
		}
		a.mu.Unlock()
		w.(http.Flusher).Flush()
		select {
		case <-changed:
		case <-r.Context().Done():
			return
		}
	}
}

// create stores a new object. The API server drops its status.
func (a *fakeAPI) create(w http.ResponseWriter, r *http.Request, collection string) {
	var object map[string]any
	_ = json.NewDecoder(r.Body).Decode(&object)
	delete(object, "status")
	name := meta(object)["name"].(string)
	a.mu.Lock()
	defer a.mu.Unlock()
	if _, exists := a.objects[collection][name]; exists {
		w.WriteHeader(http.StatusConflict)
		return
	}
	meta(object)["uid"], meta(object)["generation"] = fmt.Sprintf("uid-%s-%d", name, a.version), 1
	meta(object)["creationTimestamp"] = time.Now().UTC().Format(time.RFC3339)
	a.writes = append(a.writes, "POST "+name)
	w.WriteHeader(http.StatusCreated)
	_ = json.NewEncoder(w).Encode(a.store(collection, name, object))
}

// replace stores a new spec, and returns 409 as writeStatus does. The
// caller holds mu.
func (a *fakeAPI) replace(w http.ResponseWriter, r *http.Request, collection string, current map[string]any) {
	var written map[string]any
	_ = json.NewDecoder(r.Body).Decode(&written)
	if meta(written)["resourceVersion"] != meta(current)["resourceVersion"] {
		w.WriteHeader(http.StatusConflict)
		return
	}
	next := clone(current)
	next["spec"] = written["spec"]
	name := meta(current)["name"].(string)
	a.writes = append(a.writes, "PUT "+name)
	_ = json.NewEncoder(w).Encode(a.store(collection, name, next))
}

// patch merges a patch into an object and not into its status. It returns 409
// for the UID of another object, as the API server does. The caller holds mu.
func (a *fakeAPI) patch(w http.ResponseWriter, r *http.Request, collection string, current map[string]any) {
	if a.noPatch {
		w.WriteHeader(http.StatusForbidden)
		return
	}
	before, _ := json.Marshal(current)
	body, _ := io.ReadAll(r.Body)
	merged, err := jsonpatch.MergePatch(before, body)
	if err != nil || r.Header.Get("Content-Type") != "application/merge-patch+json" {
		w.WriteHeader(http.StatusBadRequest)
		return
	}
	var next map[string]any
	_ = json.Unmarshal(merged, &next)
	if meta(next)["uid"] != meta(current)["uid"] {
		w.WriteHeader(http.StatusConflict)
		return
	}
	next["status"] = current["status"]
	name := meta(current)["name"].(string)
	a.writes = append(a.writes, "PATCH "+name)
	_ = json.NewEncoder(w).Encode(a.store(collection, name, next))
}

// writeStatus replaces an object's status, and returns 409 when the
// request has an old resourceVersion. The caller holds mu.
func (a *fakeAPI) writeStatus(w http.ResponseWriter, r *http.Request, collection string, current map[string]any) {
	if a.noStatusIn == collection {
		w.WriteHeader(http.StatusServiceUnavailable)
		return
	}
	if a.refuseStatus > 0 {
		a.refuseStatus--
		w.WriteHeader(http.StatusServiceUnavailable)
		return
	}
	body, _ := io.ReadAll(r.Body)
	if r.Method == http.MethodPatch {
		if r.Header.Get("Content-Type") != "application/merge-patch+json" {
			w.WriteHeader(http.StatusUnsupportedMediaType)
			return
		}
		before, _ := json.Marshal(current)
		merged, err := jsonpatch.MergePatch(before, body)
		if err != nil {
			w.WriteHeader(http.StatusBadRequest)
			return
		}
		body = merged
	}
	var written map[string]any
	_ = json.Unmarshal(body, &written)
	if meta(written)["resourceVersion"] != meta(current)["resourceVersion"] {
		w.WriteHeader(http.StatusConflict)
		return
	}
	next := clone(current)
	next["status"] = written["status"]
	name := meta(current)["name"].(string)
	a.writes = append(a.writes, r.Method+" "+name)
	_ = json.NewEncoder(w).Encode(a.store(collection, name, next))
}

// writeCount returns how many writes succeeded so far.
func (a *fakeAPI) writeCount() int {
	a.mu.Lock()
	defer a.mu.Unlock()
	return len(a.writes)
}

// names returns the names of the stored objects of a collection, sorted.
func (a *fakeAPI) names(collection string) []string {
	a.mu.Lock()
	defer a.mu.Unlock()
	names := []string{}
	for name := range a.objects[collection] {
		names = append(names, name)
	}
	slices.Sort(names)
	return names
}

// stored returns an object of the fake as its type.
func stored[T any](t *testing.T, a *fakeAPI, collection, name string) T {
	t.Helper()
	a.mu.Lock()
	defer a.mu.Unlock()
	object, found := a.objects[collection][name]
	if !found {
		t.Fatalf("the API server has no %s %s", kinds[collection][1], name)
	}
	var out T
	body, _ := json.Marshal(object)
	if err := json.Unmarshal(body, &out); err != nil {
		t.Fatalf("decoding the stored object: %v", err)
	}
	return out
}
