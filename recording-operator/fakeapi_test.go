package main

// A fake API server that stores the kinds that the operator uses and
// serves the requests that it sends. It uses the in-memory connections of
// apiservertest, so each test runs in a synctest bubble on the fake clock.

import (
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/liken-sh/liken/kubernetes/apiservertest"
	"github.com/liken-sh/liken/kubernetes/events/eventstest"
	"github.com/liken-sh/liken/recording-operator/recording"
	"github.com/liken-sh/liken/studio-operator/studio"
)

const (
	recordingsKind = "recordings"
	studiosKind    = "studios"
	sourcesKind    = "sources"
	podsKind       = "pods"
	jobsKind       = "jobs"
	claimsKind     = "resourceclaims"
	slicesKind     = "resourceslices"
	configMapsKind = "configmaps"
	volumesKind    = "persistentvolumeclaims"

	recordersKind    = "recorders"
	songsKind        = "songs"
	deploymentsKind  = "deployments"
	accountsKind     = "serviceaccounts"
	roleBindingsKind = "rolebindings"
	rolesKind        = "roles"

	midiClocksKind   = "midiclocks"
	synthesizersKind = "synthesizers"
	mixersKind       = "mixers"
	sequencersKind   = "sequencers"
	liveAccessKind   = "clusterrolebindings"
	clusterRolesKind = "clusterroles"
)

// kinds has the apiVersion and kind of the objects of each resource.
var kinds = map[string][2]string{
	recordingsKind: {recording.APIVersion, recording.Kind},
	studiosKind:    {studio.APIVersion, studio.StudioKind},
	sourcesKind:    {"audio.liken.sh/v1alpha1", "Source"},
	podsKind:       {"v1", "Pod"},
	jobsKind:       {"batch/v1", "Job"},
	claimsKind:     {"resource.k8s.io/v1", "ResourceClaim"},
	slicesKind:     {"resource.k8s.io/v1", "ResourceSlice"},
	configMapsKind: {"v1", "ConfigMap"},
	volumesKind:    {"v1", "PersistentVolumeClaim"},

	recordersKind:    {recording.APIVersion, recording.RecorderKind},
	songsKind:        {recording.APIVersion, recording.SongKind},
	deploymentsKind:  {"apps/v1", "Deployment"},
	accountsKind:     {"v1", "ServiceAccount"},
	roleBindingsKind: {"rbac.authorization.k8s.io/v1", "RoleBinding"},
	rolesKind:        {"rbac.authorization.k8s.io/v1", "Role"},

	midiClocksKind:   {"midi.liken.sh/v1alpha1", "MidiClock"},
	synthesizersKind: {"midi.liken.sh/v1alpha1", "Synthesizer"},
	mixersKind:       {studio.APIVersion, studio.MixerKind},
	sequencersKind:   {sequencersGroup + "/" + sequencersVersion, "Sequencer"},
	liveAccessKind:   {"rbac.authorization.k8s.io/v1", "ClusterRoleBinding"},
	clusterRolesKind: {"rbac.authorization.k8s.io/v1", "ClusterRole"},
}

type object = map[string]any

type fakeEvent struct {
	resource string
	kind     string
	object   object
	version  int
}

type fakeAPI struct {
	server *apiservertest.Server

	// recorded collects the Events that the operator posts.
	recorded *eventstest.Events

	mu      sync.Mutex
	version int
	objects map[string]map[string]object // resource, key, object
	events  []fakeEvent
	changed chan struct{}

	// missing has the resources that no CRD defines.
	missing map[string]bool

	// forbidden has the resources that the client has no permission for.
	forbidden map[string]bool

	// unanswered has the resources whose lists and watches never answer.
	unanswered map[string]bool

	// watchDelay is how long a watch takes to deliver a change.
	watchDelay time.Duration

	// terminating has the namespaces that are being deleted.
	terminating map[string]bool

	// overQuota has the resources of which a ResourceQuota allows no more.
	overQuota map[string]bool

	// protected has the resources whose replacements the API server refuses,
	// as it does when the writer would grant what it doesn't have.
	protected map[string]bool
	// refused counts those replacements.
	refused int

	// pruned has the fields that the CRD of a kind doesn't have, such as
	// "mixers commands". A patch of the status loses them.
	pruned map[string]bool

	// requests has each write that succeeded, such as "create pods
	// music/tuesday-practice-recorder".
	requests []string

	// patchedBy has the field manager of each patch that succeeded.
	patchedBy []string

	// refusals is the number of next writes to reject with a 503, as an
	// API server does while it restarts.
	refusals int

	// unreadable refuses each read of one object with a 503.
	unreadable bool

	// mute carries out each create and never answers it. frozen keeps every
	// watch open and sends no change, like a connection that lost its
	// network.
	mute   bool
	frozen bool

	// statusDelay delays each status write, and afterStatusWrite runs when
	// the write is stored.
	statusDelay      time.Duration
	afterStatusWrite func()

	// reacted runs after each change, with the lock held. The fake cluster
	// uses it to act as the scheduler, the kubelet, and the Job controller.
	reacted func(kind, resource, key string)
}

func startFakeAPI(t *testing.T) *fakeAPI {
	api := &fakeAPI{
		objects: map[string]map[string]object{}, changed: make(chan struct{}),
		missing: map[string]bool{}, forbidden: map[string]bool{}, unanswered: map[string]bool{}, terminating: map[string]bool{}, overQuota: map[string]bool{}, protected: map[string]bool{},
		recorded: &eventstest.Events{}, reacted: func(string, string, string) {},
	}
	for resource := range kinds {
		api.objects[resource] = map[string]object{}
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

// store saves an object at the next resource version and wakes every
// watch. A kind of DELETED removes it. The caller holds the lock.
func (a *fakeAPI) store(resource, key string, next object, kind string) object {
	a.version++
	next = clone(next)
	meta(next)["resourceVersion"] = strconv.Itoa(a.version)
	if kind == "DELETED" {
		delete(a.objects[resource], key)
	} else {
		a.objects[resource][key] = next
	}
	a.events = append(a.events, fakeEvent{resource: resource, kind: kind, object: clone(next), version: a.version})
	close(a.changed)
	a.changed = make(chan struct{})
	a.reacted(kind, resource, key)
	return next
}

func clone(value any) object {
	var out object
	body, _ := json.Marshal(value)
	_ = json.Unmarshal(body, &out)
	return out
}

func meta(o object) object { return o["metadata"].(object) }

func keyOf(o object) string {
	if namespace, _ := meta(o)["namespace"].(string); namespace != "" {
		return namespace + "/" + meta(o)["name"].(string)
	}
	return meta(o)["name"].(string)
}

// add stores a new object as the API server does. The caller holds the
// lock.
func (a *fakeAPI) add(resource string, value any) object {
	next := clone(value)
	next["apiVersion"], next["kind"] = kinds[resource][0], kinds[resource][1]
	if uid, _ := meta(next)["uid"].(string); uid == "" {
		meta(next)["uid"] = fmt.Sprintf("uid-%s-%d", meta(next)["name"], a.version)
	}
	meta(next)["generation"] = 1
	meta(next)["creationTimestamp"] = time.Now().UTC().Format(time.RFC3339)
	return a.store(resource, keyOf(next), next, "ADDED")
}

// put creates an object, or replaces it.
func (a *fakeAPI) put(resource string, value any) {
	a.change(func(a *fakeAPI) {
		next := clone(value)
		held, exists := a.objects[resource][keyOf(next)]
		if !exists {
			a.add(resource, value)
			return
		}
		next["apiVersion"], next["kind"] = kinds[resource][0], kinds[resource][1]
		meta(next)["uid"], meta(next)["generation"] = meta(held)["uid"], meta(held)["generation"]
		a.store(resource, keyOf(next), next, "MODIFIED")
	})
}

// edit changes a stored object as a person does, and a changed spec gets a
// new generation.
func (a *fakeAPI) edit(resource, key string, act func(object)) {
	a.change(func(a *fakeAPI) {
		next := clone(a.objects[resource][key])
		before := fmt.Sprint(next["spec"])
		act(next)
		if fmt.Sprint(next["spec"]) != before {
			meta(next)["generation"] = meta(next)["generation"].(float64) + 1
		}
		a.store(resource, key, next, "MODIFIED")
	})
}

// remove takes an object away, whatever its finalizers say.
func (a *fakeAPI) remove(resource, key string) {
	a.change(func(a *fakeAPI) { a.store(resource, key, a.objects[resource][key], "DELETED") })
}

// requestDelete deletes an object as kubectl does: an object with a
// finalizer stays until nothing holds it. The caller holds the lock.
func (a *fakeAPI) requestDelete(resource, key string) {
	next := clone(a.objects[resource][key])
	finalizers, _ := meta(next)["finalizers"].([]any)
	if len(finalizers) == 0 {
		a.store(resource, key, next, "DELETED")
		return
	}
	meta(next)["deletionTimestamp"] = time.Now().UTC().Format(time.RFC3339)
	a.store(resource, key, next, "MODIFIED")
}

func (a *fakeAPI) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Content-Type", "application/json")
	resource, namespace, name, status := splitPath(r.URL.Path)
	if _, known := kinds[resource]; !known || a.isMissing(resource) {
		http.NotFound(w, r)
		return
	}
	if a.isUnanswered(resource) {
		<-r.Context().Done()
		return
	}
	if a.isForbidden(resource) {
		w.WriteHeader(http.StatusForbidden)
		_, _ = fmt.Fprint(w, `{"kind":"Status","reason":"Forbidden","code":403}`)
		return
	}
	key := strings.TrimPrefix(namespace+"/"+name, "/")
	matches := selects(r.URL.Query().Get("labelSelector"), r.URL.Query().Get("fieldSelector"))
	switch {
	case name == "" && r.URL.Query().Get("watch") == "true":
		a.watch(w, r, resource, matches)
	case name == "" && r.Method == http.MethodGet:
		a.list(w, resource, namespace, matches)
	case r.Method == http.MethodGet:
		a.get(w, resource, key)
	case r.Method == http.MethodPost && a.isMute():
		a.write(httptest.NewRecorder(), r, resource, namespace, key, status)
		<-r.Context().Done()
	default:
		a.write(w, r, resource, namespace, key, status)
	}
}

func (a *fakeAPI) isMute() bool {
	a.mu.Lock()
	defer a.mu.Unlock()
	return a.mute
}

func (a *fakeAPI) freeze(frozen bool) {
	a.change(func(a *fakeAPI) {
		a.frozen = frozen
		close(a.changed)
		a.changed = make(chan struct{})
	})
}

func (a *fakeAPI) isMissing(resource string) bool {
	a.mu.Lock()
	defer a.mu.Unlock()
	return a.missing[resource]
}

func (a *fakeAPI) isUnanswered(resource string) bool {
	a.mu.Lock()
	defer a.mu.Unlock()
	return a.unanswered[resource]
}

func (a *fakeAPI) isForbidden(resource string) bool {
	a.mu.Lock()
	defer a.mu.Unlock()
	return a.forbidden[resource]
}

// splitPath splits the path of a collection, an object, or a status
// subresource, such as /apis/batch/v1/namespaces/music/jobs/x.
func splitPath(path string) (resource, namespace, name string, status bool) {
	path, status = strings.CutSuffix(path, "/status")
	parts := strings.Split(strings.Trim(path, "/"), "/")
	parts = parts[min(len(parts), map[string]int{"api": 2, "apis": 3}[parts[0]]):]
	if len(parts) > 2 && parts[0] == "namespaces" {
		namespace, parts = parts[1], parts[2:]
	}
	if len(parts) == 0 {
		return "", "", "", false
	}
	if len(parts) > 1 {
		name = parts[1]
	}
	return parts[0], namespace, name, status
}

// selects returns whether an object matches a selector of equal labels, and
// one of the object's name.
func selects(selector, fields string) func(object) bool {
	name, named := strings.CutPrefix(fields, "metadata.name=")
	return func(o object) bool {
		if named && meta(o)["name"] != name {
			return false
		}
		labels, _ := meta(o)["labels"].(object)
		for _, term := range strings.Split(selector, ",") {
			key, value, equality := strings.Cut(term, "=")
			if equality && labels[key] != value {
				return false
			}
		}
		return true
	}
}

func (a *fakeAPI) list(w http.ResponseWriter, resource, namespace string, matches func(object) bool) {
	a.mu.Lock()
	defer a.mu.Unlock()
	items := []any{}
	for key, each := range a.objects[resource] {
		if matches(each) && (namespace == "" || strings.HasPrefix(key, namespace+"/")) {
			items = append(items, each)
		}
	}
	_ = json.NewEncoder(w).Encode(object{
		"apiVersion": kinds[resource][0], "kind": kinds[resource][1] + "List",
		"metadata": object{"resourceVersion": strconv.Itoa(a.version)}, "items": items,
	})
}

// watch serves a watch as the API server does. With sendInitialEvents it
// sends an ADDED event for each object, then the bookmark that ends the
// initial events, and then every later change. Without it, the watch
// sends each change after resourceVersion.
func (a *fakeAPI) watch(w http.ResponseWriter, r *http.Request, resource string, matches func(object) bool) {
	a.mu.Lock()
	from, _ := strconv.Atoi(r.URL.Query().Get("resourceVersion"))
	if r.URL.Query().Get("sendInitialEvents") == "true" {
		for _, each := range a.objects[resource] {
			if matches(each) {
				writeEvent(w, "ADDED", each)
			}
		}
		from = a.version
		writeEvent(w, "BOOKMARK", object{"apiVersion": kinds[resource][0], "kind": kinds[resource][1], "metadata": object{
			"resourceVersion": strconv.Itoa(from), "annotations": object{"k8s.io/initial-events-end": "true"},
		}})
	}
	a.mu.Unlock()
	w.(http.Flusher).Flush()
	for {
		a.mu.Lock()
		changed := a.changed
		for _, event := range a.events {
			if !a.frozen && event.resource == resource && event.version > from && matches(event.object) {
				writeEvent(w, event.kind, event.object)
				from = event.version
			}
		}
		a.mu.Unlock()
		w.(http.Flusher).Flush()
		select {
		case <-changed:
			a.mu.Lock()
			delay := a.watchDelay
			a.mu.Unlock()
			time.Sleep(delay)
		case <-r.Context().Done():
			return
		}
	}
}

func writeEvent(w http.ResponseWriter, kind string, value object) {
	body, _ := json.Marshal(object{"type": kind, "object": value})
	_, _ = fmt.Fprintf(w, "%s\n", body)
}

func (a *fakeAPI) get(w http.ResponseWriter, resource, key string) {
	a.mu.Lock()
	defer a.mu.Unlock()
	if a.unreadable {
		w.WriteHeader(http.StatusServiceUnavailable)
		return
	}
	held, found := a.objects[resource][key]
	if !found {
		w.WriteHeader(http.StatusNotFound)
		return
	}
	_ = json.NewEncoder(w).Encode(held)
}

// write serves a create, a delete, a merge patch of the metadata and the
// spec, or a replacement of the object or its status.
func (a *fakeAPI) write(w http.ResponseWriter, r *http.Request, resource, namespace, key string, status bool) {
	body, _ := io.ReadAll(r.Body)
	var sent object
	_ = json.Unmarshal(body, &sent)
	if status {
		a.mu.Lock()
		delay := a.statusDelay
		a.mu.Unlock()
		time.Sleep(delay)
	}
	a.mu.Lock()
	defer a.mu.Unlock()
	if a.refusals > 0 {
		a.refusals--
		w.WriteHeader(http.StatusServiceUnavailable)
		return
	}
	dryRun := r.URL.Query().Get("dryRun") == "All"
	if r.Method == http.MethodPost && !dryRun {
		key = keyOf(sent)
	}
	held, exists := a.objects[resource][key]
	switch {
	case r.Method == http.MethodPost && a.terminating[namespace]:
		w.WriteHeader(http.StatusForbidden)
		_, _ = fmt.Fprint(w, `{"kind":"Status","reason":"Forbidden","details":{"causes":[{"reason":"NamespaceTerminating"}]}}`)
		return
	case r.Method == http.MethodPost && a.overQuota[resource]:
		a.requests = append(a.requests, "refuse "+resource+" "+key)
		w.WriteHeader(http.StatusForbidden)
		_, _ = fmt.Fprintf(w, `{"kind":"Status","reason":"Forbidden","message":"%s is forbidden: exceeded quota: studio, requested: count/%s=1"}`, meta(sent)["name"], resource)
		return
	case dryRun && a.objects[resource][keyOf(sent)] != nil:
		w.WriteHeader(http.StatusConflict)
		return
	case dryRun:
		held = sent
	case r.Method == http.MethodPost && exists:
		w.WriteHeader(http.StatusConflict)
		return
	case r.Method == http.MethodPost:
		held = a.add(resource, sent)
		a.requests = append(a.requests, "create "+resource+" "+key)
	case !exists:
		w.WriteHeader(http.StatusNotFound)
		return
	case r.Method == http.MethodDelete:
		if conditions, _ := sent["preconditions"].(object); conditions != nil &&
			(conditions["uid"] != meta(held)["uid"] || conditions["resourceVersion"] != nil && conditions["resourceVersion"] != meta(held)["resourceVersion"]) {
			w.WriteHeader(http.StatusConflict)
			return
		}
		a.requests = append(a.requests, "delete "+resource+" "+key)
		if sent["gracePeriodSeconds"] == 0.0 {
			// The kubelet isn't asked.
			a.store(resource, key, held, "DELETED")
			break
		}
		a.requestDelete(resource, key)
	case status && r.Method == http.MethodPatch:
		next := clone(held)
		if _, given := next["status"].(object); !given {
			next["status"] = object{}
		}
		for field, value := range sent["status"].(object) {
			if !a.pruned[resource+" "+field] {
				merge(next["status"].(object), object{field: value})
			}
		}
		held = a.store(resource, key, next, "MODIFIED")
		a.requests = append(a.requests, "patch the status of "+resource+" "+key)
		a.patchedBy = append(a.patchedBy, r.URL.Query().Get("fieldManager"))
	case status:
		if meta(sent)["resourceVersion"] != meta(held)["resourceVersion"] {
			w.WriteHeader(http.StatusConflict)
			return
		}
		next := clone(held)
		next["status"] = sent["status"]
		held = a.store(resource, key, next, "MODIFIED")
		a.requests = append(a.requests, "status "+resource+" "+key)
		if a.afterStatusWrite != nil {
			a.afterStatusWrite()
		}
	case r.Method == http.MethodPut && a.protected[resource]:
		a.refused++
		w.WriteHeader(http.StatusForbidden)
		_, _ = fmt.Fprintf(w, `{"kind":"Status","reason":"Forbidden","message":"%s is forbidden: attempting to grant RBAC permissions not currently held"}`, meta(sent)["name"])
		return
	case r.Method == http.MethodPut:
		if version, given := meta(sent)["resourceVersion"]; given && version != meta(held)["resourceVersion"] {
			w.WriteHeader(http.StatusConflict)
			return
		}
		next := clone(held)
		next["spec"] = sent["spec"]
		if resource == liveAccessKind {
			next["subjects"] = sent["subjects"]
		}
		if resource == clusterRolesKind || resource == rolesKind {
			next["rules"] = sent["rules"]
		}
		merge(meta(next), object{"annotations": meta(sent)["annotations"], "labels": meta(sent)["labels"]})
		held = a.store(resource, key, next, "MODIFIED")
		a.requests = append(a.requests, "replace "+resource+" "+key)
	case r.Method == http.MethodPatch:
		patch := meta(sent)
		if version, given := patch["resourceVersion"]; given && version != meta(held)["resourceVersion"] {
			w.WriteHeader(http.StatusConflict)
			return
		}
		next := clone(held)
		merge(meta(next), patch)
		if spec, given := sent["spec"].(object); given {
			merge(next["spec"].(object), spec)
			meta(next)["generation"] = meta(next)["generation"].(float64) + 1
		}
		a.requests = append(a.requests, "patch "+resource+" "+key)
		a.patchedBy = append(a.patchedBy, r.URL.Query().Get("fieldManager"))
		held = a.store(resource, key, next, "MODIFIED")
		if finalizers, _ := meta(next)["finalizers"].([]any); meta(next)["deletionTimestamp"] != nil && len(finalizers) == 0 {
			held = a.store(resource, key, next, "DELETED")
		}
	}
	_ = json.NewEncoder(w).Encode(held)
}

// merge applies a JSON merge patch.
func merge(into, patch object) {
	for key, value := range patch {
		inner, isObject := value.(object)
		switch {
		case value == nil:
			delete(into, key)
		case isObject:
			if _, held := into[key].(object); !held {
				into[key] = object{}
			}
			merge(into[key].(object), inner)
		default:
			into[key] = value
		}
	}
}

// count returns how many writes start with a prefix. A write that a quota refused is one that
// starts with refuse.
func (a *fakeAPI) count(prefix string) int {
	a.mu.Lock()
	defer a.mu.Unlock()
	found := 0
	for _, request := range a.requests {
		if strings.HasPrefix(request, prefix) {
			found++
		}
	}
	return found
}

func (a *fakeAPI) exists(resource, key string) bool {
	a.mu.Lock()
	defer a.mu.Unlock()
	return a.objects[resource][key] != nil
}

// stored returns an object of the fake as its type.
func stored[T any](t *testing.T, a *fakeAPI, resource, key string) T {
	t.Helper()
	a.mu.Lock()
	defer a.mu.Unlock()
	held, found := a.objects[resource][key]
	if !found {
		t.Fatalf("the API server has no %s %s", kinds[resource][1], key)
	}
	return convert[T](t, held)
}

func convert[T any](t *testing.T, value any) T {
	t.Helper()
	var out T
	body, _ := json.Marshal(value)
	if err := json.Unmarshal(body, &out); err != nil {
		t.Fatalf("decoding %s: %v", body, err)
	}
	return out
}
