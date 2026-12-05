package main

// coreAPI is an HTTP fake of the API server's core group, so a test
// sends the same requests that media-api sends to a cluster.

import (
	"encoding/json"
	"io"
	"net/http"
	"strconv"
	"strings"
	"sync"
	"testing"
)

// coreAPI is a fake of the core API that stores Secrets and ConfigMaps
// and records every write. It also serves watches of one named object,
// with a streaming list, so tests can run media-api's watches through
// client-go's reflector.
type coreAPI struct {
	mu      sync.Mutex
	objects map[string]json.RawMessage
	hidden  map[string]bool
	writes  []string
	version int
	streams []*coreStream
	watches int
	// collections records each list and watch request as its path and
	// field selector.
	collections []string

	// revision is the resourceVersion of the collection. It differs
	// from each object's own version, as on a cluster, where an object
	// that has not changed for a while is older than its collection.
	revision string

	// refusal, when not zero, is the HTTP status that every list and
	// watch request returns.
	refusal int
}

// coreStream is one open watch and the event lines it has not sent.
type coreStream struct {
	key    string
	events chan string
}

func newCoreAPI() *coreAPI {
	return &coreAPI{objects: map[string]json.RawMessage{}, hidden: map[string]bool{}, revision: "900"}
}

// handler serves get, create, and update of secrets and configmaps,
// and list and watch by metadata.name.
func (a *coreAPI) handler() http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		kind, name := coreTarget(r.URL.Path)
		query := r.URL.Query()
		if r.Method == http.MethodGet && name == "" {
			a.mu.Lock()
			a.collections = append(a.collections, r.URL.Path+"?fieldSelector="+query.Get("fieldSelector"))
			a.mu.Unlock()
		}
		if r.Method == http.MethodGet && name == "" && query.Get("watch") == "true" {
			a.watch(w, r, kind, query.Get("fieldSelector"))
			return
		}
		a.mu.Lock()
		defer a.mu.Unlock()
		switch {
		case r.Method == http.MethodGet && name == "":
			a.list(w, kind, query.Get("fieldSelector"))
		case r.Method == http.MethodGet:
			a.get(w, kind+"/"+name)
		case r.Method == http.MethodPost:
			a.write(w, r, kind, true)
		case r.Method == http.MethodPut:
			a.write(w, r, kind, false)
		case r.Method == http.MethodDelete:
			a.delete(w, kind+"/"+name)
		default:
			w.WriteHeader(http.StatusMethodNotAllowed)
		}
	})
}

func coreTarget(path string) (kind, name string) {
	parts := strings.Split(strings.TrimPrefix(path, "/api/v1/namespaces/"), "/")
	switch len(parts) {
	case 2:
		return parts[1], ""
	case 3:
		return parts[1], parts[2]
	}
	return "", ""
}

// client-go's decoder needs a kind on every object.
var coreKinds = map[string]string{"configmaps": "ConfigMap", "secrets": "Secret"}

func asCoreObject(kind string, body json.RawMessage) json.RawMessage {
	object := map[string]any{}
	_ = json.Unmarshal(body, &object)
	object["apiVersion"] = "v1"
	object["kind"] = coreKinds[kind]
	stamped, _ := json.Marshal(object)
	return stamped
}

func (a *coreAPI) get(w http.ResponseWriter, key string) {
	body, found := a.objects[key]
	if !found || a.hidden[key] {
		w.WriteHeader(http.StatusNotFound)
		return
	}
	_, _ = w.Write(body)
}

// list accepts only a metadata.name field selector, because the
// program sends no other list.
func (a *coreAPI) list(w http.ResponseWriter, kind, selector string) {
	if a.refusal != 0 {
		w.WriteHeader(a.refusal)
		return
	}
	name, named := strings.CutPrefix(selector, "metadata.name=")
	if !named {
		w.WriteHeader(http.StatusBadRequest)
		return
	}
	items := []json.RawMessage{}
	key := kind + "/" + name
	if body, found := a.objects[key]; found && !a.hidden[key] {
		items = append(items, asCoreObject(kind, body))
	}
	body, _ := json.Marshal(map[string]any{
		"apiVersion": "v1",
		"kind":       coreKinds[kind] + "List",
		"metadata":   map[string]string{"resourceVersion": a.revision},
		"items":      items,
	})
	_, _ = w.Write(body)
}

// watch serves a watch of one object. With sendInitialEvents it first
// sends the object, if it exists, and the bookmark that ends the
// initial events. Then it sends each change until the client
// disconnects.
func (a *coreAPI) watch(w http.ResponseWriter, r *http.Request, kind, selector string) {
	name, _ := strings.CutPrefix(selector, "metadata.name=")
	key := kind + "/" + name
	a.mu.Lock()
	a.watches++
	if a.refusal != 0 {
		a.mu.Unlock()
		w.WriteHeader(a.refusal)
		return
	}
	stream := &coreStream{key: key, events: make(chan string, 16)}
	a.streams = append(a.streams, stream)
	var initial []string
	if r.URL.Query().Get("sendInitialEvents") == "true" {
		if body, found := a.objects[key]; found && !a.hidden[key] {
			initial = append(initial, watchLine("ADDED", asCoreObject(kind, body)))
		}
		initial = append(initial, initialEventsEnd("v1", coreKinds[kind], a.revision))
	}
	a.mu.Unlock()
	defer a.close(stream)

	w.Header().Set("Content-Type", "application/json")
	for _, line := range initial {
		_, _ = io.WriteString(w, line+"\n")
	}
	w.(http.Flusher).Flush()
	for {
		select {
		case line := <-stream.events:
			_, _ = io.WriteString(w, line+"\n")
			w.(http.Flusher).Flush()
		case <-r.Context().Done():
			return
		}
	}
}

func (a *coreAPI) close(stream *coreStream) {
	a.mu.Lock()
	defer a.mu.Unlock()
	for index, open := range a.streams {
		if open == stream {
			a.streams = append(a.streams[:index], a.streams[index+1:]...)
			return
		}
	}
}

// publish sends one change to every watch of the object. The caller
// must hold a.mu.
func (a *coreAPI) publish(key, eventType string, body json.RawMessage) {
	kind, _, _ := strings.Cut(key, "/")
	line := watchLine(eventType, asCoreObject(kind, body))
	for _, stream := range a.streams {
		if stream.key == key {
			stream.events <- line
		}
	}
}

func (a *coreAPI) requested() []string {
	a.mu.Lock()
	defer a.mu.Unlock()
	return append([]string{}, a.collections...)
}

func (a *coreAPI) opened() int {
	a.mu.Lock()
	defer a.mu.Unlock()
	return a.watches
}

// write handles a create or an update. A create of a hidden object
// returns 409 and makes the object visible, as when another pod wins
// the create.
func (a *coreAPI) write(w http.ResponseWriter, r *http.Request, kind string, create bool) {
	body, err := io.ReadAll(r.Body)
	if err != nil {
		w.WriteHeader(http.StatusInternalServerError)
		return
	}
	object := map[string]any{}
	if err := json.Unmarshal(body, &object); err != nil {
		w.WriteHeader(http.StatusBadRequest)
		return
	}
	metadata, _ := object["metadata"].(map[string]any)
	name, _ := metadata["name"].(string)
	key := kind + "/" + name
	a.writes = append(a.writes, r.Method+" "+key)
	if create && a.hidden[key] {
		a.hidden[key] = false
		w.WriteHeader(http.StatusConflict)
		return
	}
	a.version++
	metadata["resourceVersion"] = strconv.Itoa(a.version)
	stored, err := json.Marshal(object)
	if err != nil {
		w.WriteHeader(http.StatusInternalServerError)
		return
	}
	_, existed := a.objects[key]
	a.objects[key] = stored
	a.publish(key, changeType(existed), stored)
	_, _ = w.Write(stored)
}

// delete removes an object, records the write, and sends the deletion
// to every watch of it. The caller holds the lock.
func (a *coreAPI) delete(w http.ResponseWriter, key string) {
	body, found := a.objects[key]
	if !found {
		w.WriteHeader(http.StatusNotFound)
		return
	}
	a.writes = append(a.writes, http.MethodDelete+" "+key)
	delete(a.objects, key)
	a.publish(key, "DELETED", body)
	_, _ = w.Write(body)
}

func changeType(existed bool) string {
	if existed {
		return "MODIFIED"
	}
	return "ADDED"
}

func (a *coreAPI) mustRead(t *testing.T, key string, out any) {
	t.Helper()
	a.mu.Lock()
	defer a.mu.Unlock()
	body, found := a.objects[key]
	if !found {
		t.Fatalf("the server has no %s", key)
	}
	mustSucceed(t, json.Unmarshal(body, out))
}

// seed stores an object and sends the change to every watch of it.
func (a *coreAPI) seed(t *testing.T, key string, object any) {
	t.Helper()
	body, err := json.Marshal(object)
	mustSucceed(t, err)
	a.mu.Lock()
	defer a.mu.Unlock()
	_, existed := a.objects[key]
	a.objects[key] = body
	a.publish(key, changeType(existed), body)
}

// remove deletes an object and sends the deletion to every watch of it.
func (a *coreAPI) remove(key string) {
	a.mu.Lock()
	defer a.mu.Unlock()
	body, found := a.objects[key]
	if !found {
		return
	}
	delete(a.objects, key)
	a.publish(key, "DELETED", body)
}

// hide makes an object invisible to reads until a create of it
// arrives, so a test can make the keeper lose a create race.
func (a *coreAPI) hide(key string) {
	a.mu.Lock()
	defer a.mu.Unlock()
	a.hidden[key] = true
}

func (a *coreAPI) wrote() []string {
	a.mu.Lock()
	defer a.mu.Unlock()
	return append([]string{}, a.writes...)
}
