package main

// A fake API server that stores objects of any kind and serves the
// requests the operator sends: lists and watches with a label or a field
// selector, reads, creates, replacements, status writes, server-side
// applies, JSON patches, deletes, and SubjectAccessReviews. It serves
// over the in-memory connections of apiservertest, so each test runs in
// a synctest bubble on the fake clock. It is not a model of the API
// server: it checks no schema, and a test acts as the kubelet and the
// controllers. It does track which manager owns each field of a
// built-in kind, as fakefields_test.go describes.

import (
	"encoding/json"
	"fmt"
	"net/http"
	"slices"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/liken-sh/liken/kubernetes/apiservertest"
	"github.com/liken-sh/liken/kubernetes/events/eventstest"
)

type fakeEvent struct {
	resource string
	kind     string
	object   map[string]any
	version  int
}

// route is a request's path, taken apart.
type route struct {
	resource  string // the group/version/resource, such as apps/v1/deployments
	namespace string
	name      string
	status    bool
}

func parseRoute(path string) (route, bool) {
	parts := strings.Split(strings.Trim(path, "/"), "/")
	var prefix string
	switch {
	case len(parts) >= 3 && parts[0] == "api":
		prefix, parts = parts[1], parts[2:]
	case len(parts) >= 4 && parts[0] == "apis":
		prefix, parts = parts[1]+"/"+parts[2], parts[3:]
	default:
		return route{}, false
	}
	var r route
	if len(parts) >= 3 && parts[0] == "namespaces" {
		r.namespace, parts = parts[1], parts[2:]
	}
	r.resource = prefix + "/" + parts[0]
	if len(parts) >= 2 {
		r.name = parts[1]
	}
	r.status = len(parts) == 3 && parts[2] == "status"
	return r, true
}

type fakeAPI struct {
	server   *apiservertest.Server
	recorded *eventstest.Events

	mu      sync.Mutex
	version int
	objects map[string]map[string]map[string]any // resource, namespace/name, object
	events  []fakeEvent
	changed chan struct{}

	// allowed answers a SubjectAccessReview for a ServiceAccount's user.
	allowed func(user, namespace string) bool
	// requests counts the requests by method and resource.
	requests map[string]int
	// refusals answers each request of a method and a resource, such as
	// "POST apps/v1/deployments", with the HTTP status, as an API server
	// that refuses a write or cannot reach its storage does.
	refusals map[string]int
	// watching counts the open watches by resource and field selector.
	watching map[string]int
	// deletions records each DELETE as its resource, its key, and its
	// propagation policy.
	deletions []string
}

func startFakeAPI(t *testing.T) *fakeAPI {
	api := &fakeAPI{
		objects:  map[string]map[string]map[string]any{},
		changed:  make(chan struct{}),
		recorded: &eventstest.Events{},
		allowed:  func(string, string) bool { return true },
		requests: map[string]int{},
		refusals: map[string]int{},
		watching: map[string]int{},
	}
	api.server = apiservertest.Start(t, api.recorded.Around(api))
	// After a rejected list, the reflector sleeps through its backoff
	// without watching its context. The bubble cannot end until that
	// sleep ends, so the cleanup moves the fake clock past it.
	t.Cleanup(func() { time.Sleep(time.Minute) })
	return api
}

func objectKey(namespace, name string) string {
	if namespace == "" {
		return name
	}
	return namespace + "/" + name
}

// store saves an object at the next resource version and wakes every
// watch. A kind of DELETED removes it. The caller holds the lock.
func (a *fakeAPI) store(resource, key string, object map[string]any, kind string) map[string]any {
	a.version++
	object = clone(object)
	metadata := object["metadata"].(map[string]any)
	metadata["resourceVersion"] = strconv.Itoa(a.version)
	if a.objects[resource] == nil {
		a.objects[resource] = map[string]map[string]any{}
	}
	if kind == "DELETED" {
		delete(a.objects[resource], key)
	} else {
		a.objects[resource][key] = object
	}
	a.events = append(a.events, fakeEvent{resource: resource, kind: kind, object: clone(object), version: a.version})
	close(a.changed)
	a.changed = make(chan struct{})
	return object
}

func clone(object map[string]any) map[string]any {
	var out map[string]any
	body, _ := json.Marshal(object)
	_ = json.Unmarshal(body, &out)
	return out
}

func (a *fakeAPI) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Content-Type", "application/json")
	rt, ok := parseRoute(r.URL.Path)
	if !ok {
		http.NotFound(w, r)
		return
	}
	a.mu.Lock()
	a.requests[r.Method+" "+rt.resource]++
	refusal := a.refusals[r.Method+" "+rt.resource]
	if selected := a.refusals[r.Method+" "+rt.resource+"?"+r.URL.Query().Get("fieldSelector")]; selected != 0 {
		refusal = selected
	}
	if watch := a.refusals["WATCH "+rt.resource]; watch != 0 && r.URL.Query().Get("watch") == "true" {
		refusal = watch
	}
	a.mu.Unlock()
	if refusal != 0 {
		w.WriteHeader(refusal)
		_, _ = fmt.Fprintf(w, `{"kind":"Status","status":"Failure","code":%d}`, refusal)
		return
	}
	if r.URL.Path == "/apis/authorization.k8s.io/v1/subjectaccessreviews" {
		a.review(w, r)
		return
	}
	switch {
	case r.Method == http.MethodGet && rt.name == "" && r.URL.Query().Get("watch") == "true":
		a.watch(w, r, rt)
	case r.Method == http.MethodGet && rt.name == "":
		a.list(w, r, rt)
	case r.Method == http.MethodGet:
		a.get(w, rt)
	case r.Method == http.MethodPost:
		a.create(w, r, rt)
	case r.Method == http.MethodPut:
		a.replace(w, r, rt)
	case r.Method == http.MethodPatch && r.Header.Get("Content-Type") == "application/json-patch+json":
		a.jsonPatch(w, r, rt)
	case r.Method == http.MethodPatch:
		a.apply(w, r, rt)
	case r.Method == http.MethodDelete:
		a.delete(w, r, rt)
	default:
		http.NotFound(w, r)
	}
}

func (a *fakeAPI) review(w http.ResponseWriter, r *http.Request) {
	var review map[string]any
	_ = json.NewDecoder(r.Body).Decode(&review)
	spec := review["spec"].(map[string]any)
	attributes := spec["resourceAttributes"].(map[string]any)
	user := spec["user"].(string)
	namespace, _ := attributes["namespace"].(string)
	groups, _ := spec["groups"].([]any)
	// A ServiceAccount's RoleBinding to mqtt-client matches only a
	// review that names the ServiceAccount with its groups, and the rule
	// of the ClusterRole: use on signers in certificates.k8s.io.
	allowed := attributes["verb"] == "use" && attributes["name"] == signerName &&
		attributes["group"] == "certificates.k8s.io" && attributes["resource"] == "signers" &&
		slices.Contains(groups, any("system:serviceaccounts:"+namespace)) &&
		strings.HasPrefix(user, "system:serviceaccount:"+namespace+":") &&
		a.allowed(user, namespace)
	review["status"] = map[string]any{"allowed": allowed}
	_ = json.NewEncoder(w).Encode(review)
}

// selects reports whether an object matches a label selector of the
// form key=value or key, and a key=value field selector. An empty
// selector matches every object.
func selects(r *http.Request, object map[string]any) bool {
	labels, _ := object["metadata"].(map[string]any)["labels"].(map[string]any)
	if selector := r.URL.Query().Get("labelSelector"); selector != "" {
		key, value, found := strings.Cut(selector, "=")
		if _, exists := labels[key]; !exists || (found && labels[key] != value) {
			return false
		}
	}
	if key, value, found := strings.Cut(r.URL.Query().Get("fieldSelector"), "="); found {
		var field any = object
		for part := range strings.SplitSeq(key, ".") {
			field, _ = field.(map[string]any)[part]
		}
		if field != value {
			return false
		}
	}
	return true
}

func inNamespace(rt route, object map[string]any) bool {
	return rt.namespace == "" || object["metadata"].(map[string]any)["namespace"] == rt.namespace
}

func (a *fakeAPI) list(w http.ResponseWriter, r *http.Request, rt route) {
	a.mu.Lock()
	defer a.mu.Unlock()
	items := []any{}
	for _, object := range a.objects[rt.resource] {
		if inNamespace(rt, object) && selects(r, object) {
			items = append(items, object)
		}
	}
	_ = json.NewEncoder(w).Encode(map[string]any{
		"apiVersion": "v1", "kind": "List",
		"metadata": map[string]any{"resourceVersion": strconv.Itoa(a.version)},
		"items":    items,
	})
}

// watch serves a watch as the API server does. With sendInitialEvents
// it sends an ADDED event for each object, then the bookmark that ends
// the initial events, and then every later change.
func (a *fakeAPI) watch(w http.ResponseWriter, r *http.Request, rt route) {
	a.mu.Lock()
	watch := rt.resource + "?" + r.URL.Query().Get("fieldSelector")
	a.watching[watch]++
	defer func() {
		a.mu.Lock()
		a.watching[watch]--
		a.mu.Unlock()
	}()
	from, _ := strconv.Atoi(r.URL.Query().Get("resourceVersion"))
	if r.URL.Query().Get("sendInitialEvents") == "true" {
		for _, object := range a.objects[rt.resource] {
			if inNamespace(rt, object) && selects(r, object) {
				writeEvent(w, "ADDED", object)
			}
		}
		from = a.version
		writeEvent(w, "BOOKMARK", map[string]any{"metadata": map[string]any{
			"resourceVersion": strconv.Itoa(from),
			"annotations":     map[string]any{"k8s.io/initial-events-end": "true"},
		}})
	}
	a.mu.Unlock()
	w.(http.Flusher).Flush()
	for {
		a.mu.Lock()
		changed := a.changed
		for _, event := range a.events {
			if event.resource == rt.resource && event.version > from {
				if inNamespace(rt, event.object) && selects(r, event.object) {
					writeEvent(w, event.kind, event.object)
				}
				from = event.version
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

func writeEvent(w http.ResponseWriter, kind string, object map[string]any) {
	body, _ := json.Marshal(map[string]any{"type": kind, "object": object})
	_, _ = fmt.Fprintf(w, "%s\n", body)
}

func (a *fakeAPI) get(w http.ResponseWriter, rt route) {
	a.mu.Lock()
	defer a.mu.Unlock()
	object, found := a.objects[rt.resource][objectKey(rt.namespace, rt.name)]
	if !found {
		w.WriteHeader(http.StatusNotFound)
		return
	}
	_ = json.NewEncoder(w).Encode(object)
}

func (a *fakeAPI) create(w http.ResponseWriter, r *http.Request, rt route) {
	var created map[string]any
	_ = json.NewDecoder(r.Body).Decode(&created)
	a.mu.Lock()
	defer a.mu.Unlock()
	metadata := created["metadata"].(map[string]any)
	name, _ := metadata["name"].(string)
	key := objectKey(rt.namespace, name)
	if _, exists := a.objects[rt.resource][key]; exists {
		w.WriteHeader(http.StatusConflict)
		return
	}
	created, err := track(nil, created, managerOf(r), false, false)
	if err == nil {
		err = validate(created)
	}
	if err != nil {
		refuseWrite(w, err)
		return
	}
	metadata = created["metadata"].(map[string]any)
	if rt.namespace != "" {
		metadata["namespace"] = rt.namespace
	}
	metadata["uid"] = "uid-" + strings.ReplaceAll(key, "/", "-")
	metadata["creationTimestamp"] = time.Now().UTC().Format(time.RFC3339)
	metadata["generation"] = 1
	w.WriteHeader(http.StatusCreated)
	_ = json.NewEncoder(w).Encode(a.store(rt.resource, key, created, "ADDED"))
}

// replace serves PUT: of the status when the path ends in /status, and
// of the whole object otherwise. As the API server does, it answers 409
// when the request's resourceVersion is not the stored one.
func (a *fakeAPI) replace(w http.ResponseWriter, r *http.Request, rt route) {
	var written map[string]any
	_ = json.NewDecoder(r.Body).Decode(&written)
	a.mu.Lock()
	defer a.mu.Unlock()
	key := objectKey(rt.namespace, rt.name)
	current, exists := a.objects[rt.resource][key]
	if !exists {
		w.WriteHeader(http.StatusNotFound)
		return
	}
	version, _ := written["metadata"].(map[string]any)["resourceVersion"].(string)
	if version != "" && version != current["metadata"].(map[string]any)["resourceVersion"] {
		w.WriteHeader(http.StatusConflict)
		return
	}
	next := clone(current)
	if rt.status {
		next["status"] = written["status"]
	} else {
		status := next["status"]
		next = clone(written)
		next["metadata"].(map[string]any)["uid"] = current["metadata"].(map[string]any)["uid"]
		if status != nil {
			next["status"] = status
		}
	}
	next, err := track(current, next, managerOf(r), false, false)
	if err != nil {
		refuseWrite(w, err)
		return
	}
	_ = json.NewEncoder(w).Encode(a.store(rt.resource, key, next, "MODIFIED"))
}

// apply serves a server-side apply. For a built-in kind it merges the
// body into the object as the field manager does. For a custom resource
// it replaces the object's metadata and spec with the body's. In both
// cases it keeps the object's status and uid.
func (a *fakeAPI) apply(w http.ResponseWriter, r *http.Request, rt route) {
	var applied map[string]any
	_ = json.NewDecoder(r.Body).Decode(&applied)
	a.mu.Lock()
	defer a.mu.Unlock()
	key := objectKey(rt.namespace, rt.name)
	current, exists := a.objects[rt.resource][key]
	if !exists {
		current = nil
	}
	next, err := track(current, clone(applied), managerOf(r), true, r.URL.Query().Get("force") == "true")
	if err == nil {
		err = validate(next)
	}
	if err != nil {
		refuseWrite(w, err)
		return
	}
	metadata := next["metadata"].(map[string]any)
	if exists {
		metadata["uid"] = current["metadata"].(map[string]any)["uid"]
		if status, found := current["status"]; found {
			next["status"] = status
		}
	} else {
		metadata["uid"] = "uid-" + strings.ReplaceAll(key, "/", "-")
	}
	_ = json.NewEncoder(w).Encode(a.store(rt.resource, key, next, "MODIFIED"))
}

// delete removes an object. With the propagation policy Foreground, it
// keeps the object with a deletionTimestamp and the finalizer
// foregroundDeletion, as the API server does until the garbage collector
// has deleted the object's dependents. A test acts as the garbage
// collector, and calls remove when the dependents are gone.
func (a *fakeAPI) delete(w http.ResponseWriter, r *http.Request, rt route) {
	a.mu.Lock()
	defer a.mu.Unlock()
	key := objectKey(rt.namespace, rt.name)
	stored, exists := a.objects[rt.resource][key]
	if !exists {
		w.WriteHeader(http.StatusNotFound)
		return
	}
	a.deletions = append(a.deletions, rt.resource+" "+key+" "+r.URL.Query().Get("propagationPolicy"))
	if r.URL.Query().Get("propagationPolicy") != "Foreground" {
		a.store(rt.resource, key, stored, "DELETED")
		_, _ = fmt.Fprint(w, `{"kind":"Status","status":"Success"}`)
		return
	}
	metadata := stored["metadata"].(map[string]any)
	if metadata["deletionTimestamp"] == nil {
		stored = clone(stored)
		metadata = stored["metadata"].(map[string]any)
		metadata["deletionTimestamp"] = time.Now().UTC().Format(time.RFC3339)
		metadata["finalizers"] = []any{"foregroundDeletion"}
		stored = a.store(rt.resource, key, stored, "MODIFIED")
	}
	body, _ := json.Marshal(stored)
	_, _ = w.Write(body)
}

// put stores an object as a person or a controller would write it, and
// answers the stored copy. A change to the spec of an object that exists
// increments its generation.
func (a *fakeAPI) put(resource string, object any) map[string]any {
	a.mu.Lock()
	defer a.mu.Unlock()
	var fields map[string]any
	body, _ := json.Marshal(object)
	_ = json.Unmarshal(body, &fields)
	metadata := fields["metadata"].(map[string]any)
	namespace, _ := metadata["namespace"].(string)
	key := objectKey(namespace, metadata["name"].(string))
	kind := "ADDED"
	if stored, exists := a.objects[resource][key]; exists {
		kind = "MODIFIED"
		storedMeta := stored["metadata"].(map[string]any)
		metadata["uid"] = storedMeta["uid"]
		metadata["generation"] = storedMeta["generation"]
		if fmt.Sprint(stored["spec"]) != fmt.Sprint(fields["spec"]) {
			metadata["generation"] = storedMeta["generation"].(float64) + 1
		}
		// A kind with no status, such as a Secret, keeps none.
		if status, kept := stored["status"]; kept {
			if _, found := fields["status"]; !found {
				fields["status"] = status
			}
		}
	} else {
		if metadata["uid"] == nil {
			metadata["uid"] = "uid-" + strings.ReplaceAll(key, "/", "-")
		}
		metadata["generation"] = 1
	}
	return a.store(resource, key, fields, kind)
}

// remove deletes a stored object, as a person or the garbage collector
// would.
func (a *fakeAPI) remove(resource, namespace, name string) {
	a.mu.Lock()
	defer a.mu.Unlock()
	key := objectKey(namespace, name)
	if stored, found := a.objects[resource][key]; found {
		a.store(resource, key, stored, "DELETED")
	}
}

// deleted answers each DELETE so far, as its resource, its key, and
// its propagation policy.
func (a *fakeAPI) deleted() []string {
	a.mu.Lock()
	defer a.mu.Unlock()
	return slices.Clone(a.deletions)
}

// stored decodes the stored object into out, and answers false when
// there is none.
func (a *fakeAPI) stored(t *testing.T, resource, namespace, name string, out any) bool {
	t.Helper()
	a.mu.Lock()
	defer a.mu.Unlock()
	object, found := a.objects[resource][objectKey(namespace, name)]
	if !found {
		return false
	}
	body, _ := json.Marshal(object)
	if err := json.Unmarshal(body, out); err != nil {
		t.Fatalf("decoding the stored %s %s: %v", resource, name, err)
	}
	return true
}

// all answers every stored object of a resource.
func (a *fakeAPI) all(resource string) []map[string]any {
	a.mu.Lock()
	defer a.mu.Unlock()
	var out []map[string]any
	for _, object := range a.objects[resource] {
		out = append(out, clone(object))
	}
	return out
}

// refuse answers each later request of the method for the resource
// with the HTTP status.
func (a *fakeAPI) refuse(method, resource string, status int) {
	a.mu.Lock()
	defer a.mu.Unlock()
	a.refusals[method+" "+resource] = status
}

// refuseWatches answers each later watch of the resource with the HTTP
// status, and serves its lists, as an API server whose watches fail
// while its reads work.
func (a *fakeAPI) refuseWatches(resource string, status int) {
	a.refuse("WATCH", resource, status)
}

// openWatches answers how many watches of a resource with a field
// selector are open.
func (a *fakeAPI) openWatches(resource, fieldSelector string) int {
	a.mu.Lock()
	defer a.mu.Unlock()
	return a.watching[resource+"?"+fieldSelector]
}

// refuseSelected answers each later request of the method for the
// resource with the field selector, such as the watch of one object,
// with the HTTP status.
func (a *fakeAPI) refuseSelected(method, resource, fieldSelector string, status int) {
	a.mu.Lock()
	defer a.mu.Unlock()
	a.refusals[method+" "+resource+"?"+fieldSelector] = status
}

// count answers how many requests of a method the server received for a
// resource.
func (a *fakeAPI) count(method, resource string) int {
	a.mu.Lock()
	defer a.mu.Unlock()
	return a.requests[method+" "+resource]
}
