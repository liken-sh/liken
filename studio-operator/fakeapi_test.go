package main

// A fake API server that stores the kinds that the operator watches and
// serves the requests that it sends. It uses the in-memory connections
// of apiservertest, so each test runs in a synctest bubble on the fake
// clock.

import (
	"encoding/json"
	"fmt"
	"net/http"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/liken-sh/liken/kubernetes/apiservertest"
	"github.com/liken-sh/liken/kubernetes/events/eventstest"
	"github.com/liken-sh/liken/studio-operator/studio"
)

const (
	sourcesPath = "/apis/audio.liken.sh/v1alpha1/sources"
	classesPath = "/apis/resource.k8s.io/v1/deviceclasses"
	slicesPath  = "/apis/resource.k8s.io/v1/resourceslices"

	portsPath        = "/apis/midi.liken.sh/v1alpha1/midiports"
	connectionsPath  = "/apis/midi.liken.sh/v1alpha1/midiconnections"
	synthesizersPath = "/apis/midi.liken.sh/v1alpha1/synthesizers"

	studioNamespace = "music"
)

// kinds has the apiVersion and kind of the objects of each collection.
var kinds = map[string][2]string{
	studio.StudiosPath: {studio.APIVersion, studio.StudioKind},
	studio.MixersPath:  {studio.APIVersion, studio.MixerKind},
	sourcesPath:        {"audio.liken.sh/v1alpha1", "Source"},
	classesPath:        {"resource.k8s.io/v1", "DeviceClass"},
	slicesPath:         {"resource.k8s.io/v1", "ResourceSlice"},
	portsPath:          {"midi.liken.sh/v1alpha1", "MidiPort"},
	connectionsPath:    {"midi.liken.sh/v1alpha1", "MidiConnection"},
	synthesizersPath:   {"midi.liken.sh/v1alpha1", "Synthesizer"},
}

type fakeEvent struct {
	collection string
	kind       string
	object     map[string]any
	version    int
}

type fakeAPI struct {
	server *apiservertest.Server

	// recorded collects the Events that the operator posts.
	recorded *eventstest.Events

	mu      sync.Mutex
	version int
	objects map[string]map[string]map[string]any // collection, key, object
	events  []fakeEvent
	changed chan struct{}

	// missing has the collections that no CRD defines.
	missing map[string]bool

	// forbidden has the collections that RBAC doesn't let the operator
	// read. Set it with forbid.
	forbidden map[string]bool

	// slow has the collections whose list and watch wait this long.
	slow map[string]time.Duration

	// writes has the object path of each status write that succeeded.
	writes []string

	// refusals is the number of next status writes to reject with a
	// 503, as an API server does while it restarts.
	refusals int

	// statusDelay delays each status write, and afterStatusWrite runs
	// when the write is stored.
	statusDelay      time.Duration
	afterStatusWrite func()
}

func startFakeAPI(t *testing.T) *fakeAPI {
	api := &fakeAPI{
		objects:  map[string]map[string]map[string]any{},
		changed:  make(chan struct{}),
		missing:  map[string]bool{},
		slow:     map[string]time.Duration{},
		recorded: &eventstest.Events{},

		forbidden: map[string]bool{},
	}
	for collection := range kinds {
		api.objects[collection] = map[string]map[string]any{}
	}
	api.server = apiservertest.Start(t, api.recorded.Around(api))
	// After a rejected list, the reflector sleeps through its backoff
	// without watching its context. The bubble cannot end until that
	// sleep ends, so the cleanup moves the fake clock past it.
	t.Cleanup(func() { time.Sleep(time.Minute) })
	return api
}

// change updates the fake under its lock.
func (a *fakeAPI) change(act func(a *fakeAPI)) {
	a.mu.Lock()
	defer a.mu.Unlock()
	act(a)
}

// forbid refuses every list and watch of the collections, or allows them
// again. It closes their open watches, as the API server does when one
// reaches its time limit.
func (a *fakeAPI) forbid(refuse bool, collections ...string) {
	a.mu.Lock()
	defer a.mu.Unlock()
	for _, collection := range collections {
		a.forbidden[collection] = refuse
	}
	close(a.changed)
	a.changed = make(chan struct{})
}

// store saves an object at the next resource version and wakes every
// watch. A kind of DELETED removes it.
func (a *fakeAPI) store(collection, key string, object map[string]any, kind string) map[string]any {
	a.version++
	object = clone(object)
	object["metadata"].(map[string]any)["resourceVersion"] = strconv.Itoa(a.version)
	if kind == "DELETED" {
		delete(a.objects[collection], key)
	} else {
		a.objects[collection][key] = object
	}
	a.events = append(a.events, fakeEvent{collection: collection, kind: kind, object: clone(object), version: a.version})
	close(a.changed)
	a.changed = make(chan struct{})
	return object
}

func clone(object any) map[string]any {
	var out map[string]any
	body, _ := json.Marshal(object)
	_ = json.Unmarshal(body, &out)
	return out
}

// put creates an object, or replaces one as kubectl apply does. The
// status subresource of a Studio or a Mixer keeps its stored status, and
// a new spec increments metadata.generation.
func (a *fakeAPI) put(collection string, value any) {
	a.mu.Lock()
	defer a.mu.Unlock()
	object := clone(value)
	object["apiVersion"], object["kind"] = kinds[collection][0], kinds[collection][1]
	metadata := object["metadata"].(map[string]any)
	key := objectKey(metadata)
	stored, exists := a.objects[collection][key]
	if !exists {
		metadata["uid"] = fmt.Sprintf("uid-%s-%d", metadata["name"], a.version)
		metadata["generation"] = 1
		metadata["creationTimestamp"] = time.Now().UTC().Format(time.RFC3339)
		a.store(collection, key, object, "ADDED")
		return
	}
	held := stored["metadata"].(map[string]any)
	metadata["uid"], metadata["generation"] = held["uid"], held["generation"]
	if fmt.Sprint(stored["spec"]) != fmt.Sprint(object["spec"]) {
		metadata["generation"] = held["generation"].(float64) + 1
	}
	if kinds[collection][0] == studio.APIVersion {
		object["status"] = stored["status"]
	}
	a.store(collection, key, object, "MODIFIED")
}

func objectKey(metadata map[string]any) string {
	if namespace, _ := metadata["namespace"].(string); namespace != "" {
		return namespace + "/" + metadata["name"].(string)
	}
	return metadata["name"].(string)
}

func (a *fakeAPI) remove(collection, key string) {
	a.mu.Lock()
	defer a.mu.Unlock()
	a.store(collection, key, a.objects[collection][key], "DELETED")
}

func (a *fakeAPI) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Content-Type", "application/json")
	if _, collection := kinds[r.URL.Path]; collection {
		a.mu.Lock()
		missing, forbidden, delay := a.missing[r.URL.Path], a.forbidden[r.URL.Path], a.slow[r.URL.Path]
		a.mu.Unlock()
		time.Sleep(delay)
		switch {
		case forbidden:
			http.Error(w, "forbidden", http.StatusForbidden)
		case missing:
			http.NotFound(w, r)
		case r.URL.Query().Get("watch") == "true":
			a.watch(w, r, r.URL.Path)
		default:
			a.list(w, r.URL.Path)
		}
		return
	}
	collection, key, status := splitPath(r.URL.Path)
	switch {
	case kinds[collection][0] != studio.APIVersion:
		http.NotFound(w, r)
	case status && r.Method == http.MethodPut:
		a.writeStatus(w, r, collection, key)
	case !status && r.Method == http.MethodGet:
		a.get(w, collection, key)
	default:
		http.Error(w, "the fake API server doesn't serve this request", http.StatusMethodNotAllowed)
	}
}

// splitPath returns the collection and the key of an object's path, and
// whether it is the path of the status subresource.
func splitPath(path string) (collection, key string, status bool) {
	path, status = strings.CutSuffix(path, "/status")
	base := "/apis/" + studio.APIVersion + "/namespaces/"
	if rest, namespaced := strings.CutPrefix(path, base); namespaced {
		namespace, name, _ := strings.Cut(rest, "/studios/")
		return studio.StudiosPath, namespace + "/" + name, status
	}
	at := strings.LastIndex(path, "/")
	return path[:at], path[at+1:], status
}

func (a *fakeAPI) list(w http.ResponseWriter, collection string) {
	a.mu.Lock()
	defer a.mu.Unlock()
	items := []any{}
	for _, object := range a.objects[collection] {
		items = append(items, object)
	}
	_ = json.NewEncoder(w).Encode(map[string]any{
		"apiVersion": kinds[collection][0], "kind": kinds[collection][1] + "List",
		"metadata": map[string]any{"resourceVersion": strconv.Itoa(a.version)},
		"items":    items,
	})
}

// watch serves a watch as the API server does. With sendInitialEvents
// it sends an ADDED event for each object, then the bookmark that ends
// the initial events, and then every later change. Without it, the
// watch sends each change after resourceVersion.
func (a *fakeAPI) watch(w http.ResponseWriter, r *http.Request, collection string) {
	a.mu.Lock()
	from, _ := strconv.Atoi(r.URL.Query().Get("resourceVersion"))
	if r.URL.Query().Get("sendInitialEvents") == "true" {
		for _, object := range a.objects[collection] {
			writeEvent(w, "ADDED", object)
		}
		from = a.version
		writeEvent(w, "BOOKMARK", map[string]any{"apiVersion": kinds[collection][0], "kind": kinds[collection][1], "metadata": map[string]any{
			"resourceVersion": strconv.Itoa(from),
			"annotations":     map[string]any{"k8s.io/initial-events-end": "true"},
		}})
	}
	a.mu.Unlock()
	w.(http.Flusher).Flush()
	for {
		a.mu.Lock()
		changed, forbidden := a.changed, a.forbidden[collection]
		for _, event := range a.events {
			if event.collection == collection && event.version > from {
				writeEvent(w, event.kind, event.object)
				from = event.version
			}
		}
		a.mu.Unlock()
		w.(http.Flusher).Flush()
		if forbidden {
			return
		}
		select {
		case <-changed:
		case <-r.Context().Done():
			return
		}
	}
}

func writeEvent(w http.ResponseWriter, kind string, object map[string]any) {
	body, _ := json.Marshal(map[string]any{"type": kind, "object": object})
	_, _ = fmt.Fprintf(w, "%s\n", body)
}

func (a *fakeAPI) get(w http.ResponseWriter, collection, key string) {
	a.mu.Lock()
	defer a.mu.Unlock()
	object, found := a.objects[collection][key]
	if !found {
		w.WriteHeader(http.StatusNotFound)
		return
	}
	_ = json.NewEncoder(w).Encode(object)
}

// writeStatus replaces an object's status. As the API server does, it
// returns 409 when the request's resourceVersion is not the stored one.
func (a *fakeAPI) writeStatus(w http.ResponseWriter, r *http.Request, collection, key string) {
	var written map[string]any
	_ = json.NewDecoder(r.Body).Decode(&written)
	a.mu.Lock()
	delay := a.statusDelay
	a.mu.Unlock()
	time.Sleep(delay)
	a.mu.Lock()
	defer a.mu.Unlock()
	current, exists := a.objects[collection][key]
	if !exists {
		w.WriteHeader(http.StatusNotFound)
		return
	}
	if a.refusals > 0 {
		a.refusals--
		w.WriteHeader(http.StatusServiceUnavailable)
		return
	}
	if written["metadata"].(map[string]any)["resourceVersion"] != current["metadata"].(map[string]any)["resourceVersion"] {
		w.WriteHeader(http.StatusConflict)
		return
	}
	next := clone(current)
	next["status"] = written["status"]
	stored := a.store(collection, key, next, "MODIFIED")
	a.writes = append(a.writes, collection+"/"+key)
	if a.afterStatusWrite != nil {
		a.afterStatusWrite()
	}
	_ = json.NewEncoder(w).Encode(stored)
}

// writeCount returns how many status writes succeeded so far.
func (a *fakeAPI) writeCount() int {
	a.mu.Lock()
	defer a.mu.Unlock()
	return len(a.writes)
}

// stored returns an object of the fake as its type.
func stored[T any](t *testing.T, a *fakeAPI, collection, key string) T {
	t.Helper()
	a.mu.Lock()
	defer a.mu.Unlock()
	object, found := a.objects[collection][key]
	if !found {
		t.Fatalf("the API server has no %s %s", kinds[collection][1], key)
	}
	var out T
	body, _ := json.Marshal(object)
	if err := json.Unmarshal(body, &out); err != nil {
		t.Fatalf("decoding the stored object: %v", err)
	}
	return out
}

func (a *fakeAPI) studio(t *testing.T, name string) studio.Studio {
	t.Helper()
	return stored[studio.Studio](t, a, studio.StudiosPath, studioNamespace+"/"+name)
}

func (a *fakeAPI) mixer(t *testing.T, name string) studio.Mixer {
	t.Helper()
	return stored[studio.Mixer](t, a, studio.MixersPath, name)
}
