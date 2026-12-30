package main

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"path"
	"strconv"
	"strings"
	"sync"
	"testing"
	"testing/synctest"
	"time"

	"github.com/liken-sh/liken/kubernetes/apiclient"
	"github.com/liken-sh/liken/kubernetes/apiservertest"
	"github.com/liken-sh/liken/kubernetes/election/electiontest"
	"github.com/liken-sh/liken/kubernetes/events/eventstest"
	jsonpatch "gopkg.in/evanphx/json-patch.v4"
)

type doc = map[string]any

func encoded(v any) []byte {
	b, err := json.Marshal(v)
	if err != nil {
		panic(err)
	}
	return b
}

func decode(b []byte) doc {
	var v doc
	if err := json.Unmarshal(b, &v); err != nil {
		panic(err)
	}
	return v
}

func merge(old, changes doc) doc {
	if old == nil {
		old = doc{}
	}
	b, err := jsonpatch.MergePatch(encoded(old), encoded(changes))
	if err != nil {
		panic(err)
	}
	return decode(b)
}

func lookup(v doc, fields string) any {
	var value any = v
	for _, k := range strings.Split(fields, ".") {
		m, _ := value.(doc)
		value = m[k]
	}
	return value
}

type world struct {
	t      *testing.T
	server *apiservertest.Server
	log    *apiservertest.Log
	lease  *electiontest.Server
	events eventstest.Events
	stop   func()

	mu        sync.Mutex
	data      map[string]doc
	watches   map[string]chan doc
	writes    map[string][]doc
	version   int
	intercept func(string, doc) int
	onRead    func(string) int
	readDelay time.Duration
	slowRead  string
	// writeDelay holds back every patch, or those to slowWrite alone.
	writeDelay time.Duration
	slowWrite  string
	stored     func(string, doc)
	// replyDelay holds back the response to each stored patch.
	replyDelay time.Duration
	refused    string // the collection whose watch gets an error
	retryAfter string // the wait that a 429 asks for
	// absent has the collections of the kinds that the cluster doesn't have.
	absent map[string]bool
}

func newWorld(t *testing.T) *world {
	w := &world{t: t, lease: electiontest.New("theater-operator", "liken-system"), data: map[string]doc{}, watches: map[string]chan doc{}, writes: map[string][]doc{}}
	w.server = apiservertest.Start(t, w.events.Around(w))
	t.Cleanup(func() {
		if w.stop != nil {
			w.stop()
		}
	})
	return w
}

func (w *world) start() {
	logged, log := apiservertest.CaptureLog(w.t)
	w.log = log
	ctx, cancel := context.WithCancel(logged)
	done := make(chan error, 1)
	config := w.server.Config()
	config.ContentType = "application/json"
	client := apiclient.New(apiservertest.Host, w.server.Client(), "")
	go func() { done <- run(ctx, client, config, "liken-system", "pod") }()
	w.stop = func() {
		cancel()
		select {
		case err := <-done:
			if err != nil {
				w.t.Fatal(err)
			}
		case <-time.After(time.Minute):
			w.t.Fatal("operator did not stop")
		}
		synctest.Wait()
	}
	synctest.Wait()
}

func (w *world) ServeHTTP(out http.ResponseWriter, r *http.Request) {
	if strings.HasPrefix(r.URL.Path, "/apis/coordination.k8s.io/") {
		w.lease.ServeHTTP(out, r)
		return
	}
	out.Header().Set("Content-Type", "application/json")
	if w.lacks(r.URL.Path) {
		http.NotFound(out, r)
		return
	}
	if r.URL.Query().Get("watch") == "true" {
		w.watch(out, r)
		return
	}
	if r.Method == http.MethodGet && (w.slowRead == "" || w.slowRead == r.URL.Path) {
		// Sleeping under mu would block other reads on the mutex
		// and keep the synctest clock from advancing.
		time.Sleep(w.readDelay)
	}
	key := strings.TrimSuffix(r.URL.Path, "/status")
	if r.Method == http.MethodPatch && (w.slowWrite == "" || w.slowWrite == key) {
		time.Sleep(w.writeDelay)
	}
	if r.Method == http.MethodPatch {
		// Runs after the unlock below, before the response is sent.
		defer func() { time.Sleep(w.replyDelay) }()
	}
	w.mu.Lock()
	defer w.mu.Unlock()
	if r.Method == http.MethodGet && w.onRead != nil {
		if code := w.onRead(key); code != 0 {
			out.WriteHeader(code)
			return
		}
	}
	old := w.data[key]
	if old == nil {
		if strings.Count(key, "/") == 4 {
			items := []doc{}
			for k, obj := range w.data {
				if path.Base(path.Dir(k)) == path.Base(key) {
					items = append(items, obj)
				}
			}
			out.Write(encoded(doc{"apiVersion": "v1", "kind": "List", "items": items, "metadata": doc{"resourceVersion": strconv.Itoa(w.version)}}))
			return
		}
		http.NotFound(out, r)
		return
	}
	if r.Method == http.MethodGet {
		out.Write(encoded(old))
		return
	}
	if r.Method != http.MethodPatch {
		w.t.Errorf("unexpected method %s", r.Method)
		out.WriteHeader(400)
		return
	}
	b, _ := io.ReadAll(r.Body)
	patch := decode(b)
	version := lookup(patch, "metadata.resourceVersion")
	if version == nil && lookup(patch, "status.commands.volume") == nil {
		w.t.Errorf("patched %s without a version: %s", key, encoded(patch))
	}
	if version != nil && version != lookup(old, "metadata.resourceVersion") {
		out.WriteHeader(409)
		return
	}
	w.writes[key] = append(w.writes[key], patch)
	code := 0
	if w.intercept != nil {
		code = w.intercept(key, patch)
		if code == 429 {
			out.Header().Set("Retry-After", w.retryAfter)
		}
		if code == 409 || code == 403 {
			out.WriteHeader(code)
			return
		}
	}
	if strings.Contains(r.Header.Get("Content-Type"), "apply") {
		if r.URL.Query().Get("fieldManager") != "theater-operator" || path.Base(path.Dir(key)) != "playercontrols" || lookup(patch, "metadata.name") != path.Base(key) {
			w.t.Errorf("unexpected apply %s", r.URL)
		}
		old = merge(old, doc{"status": doc{"provider": nil}})
	}
	w.store(key, merge(old, patch))
	if w.stored != nil {
		w.stored(key, patch)
	}
	if code != 0 {
		out.WriteHeader(code)
		return
	}
	out.Write(encoded(w.data[key]))
}

func (w *world) watch(out http.ResponseWriter, r *http.Request) {
	collection := path.Base(r.URL.Path)
	ch := make(chan doc, 128)
	w.mu.Lock()
	if collection == w.refused {
		w.mu.Unlock()
		out.WriteHeader(http.StatusInternalServerError)
		return
	}
	w.watches[collection] = ch
	if r.URL.Query().Get("sendInitialEvents") == "true" {
		for k, obj := range w.data {
			if path.Base(path.Dir(k)) == collection {
				ch <- doc{"type": "ADDED", "object": obj}
			}
		}
		ch <- doc{"type": "BOOKMARK", "object": doc{"apiVersion": "v1", "kind": "Bookmark", "metadata": doc{"annotations": doc{"k8s.io/initial-events-end": "true"}, "resourceVersion": strconv.Itoa(w.version)}}}
	}
	w.mu.Unlock()
	out.WriteHeader(200)
	out.(http.Flusher).Flush()
	for {
		select {
		case <-r.Context().Done():
			return
		case m := <-ch:
			if m == nil {
				return
			}
			if json.NewEncoder(out).Encode(m) != nil {
				return
			}
			out.(http.Flusher).Flush()
		}
	}
}

func (w *world) store(key string, obj doc) {
	old := w.data[key]
	kind := "MODIFIED"
	if old == nil {
		kind = "ADDED"
	}
	if obj == nil {
		kind = "DELETED"
		obj = old
		delete(w.data, key)
	} else {
		w.version++
		obj["metadata"].(doc)["resourceVersion"] = strconv.Itoa(w.version)
		w.data[key] = obj
	}
	if ch := w.watches[path.Base(path.Dir(key))]; ch != nil {
		ch <- doc{"type": kind, "object": obj}
	}
}

func (w *world) change(key string, changes doc) {
	w.mu.Lock()
	w.store(key, merge(w.data[key], changes))
	w.mu.Unlock()
	synctest.Wait()
}

func (w *world) status(key string, status doc) { w.change(key, doc{"status": status}) }

func (w *world) get(key, fields string) any {
	w.mu.Lock()
	defer w.mu.Unlock()
	return lookup(w.data[key], fields)
}

func (w *world) check(key, fields string, want any) {
	w.t.Helper()
	got := w.get(key, fields)
	if string(encoded(got)) != string(encoded(want)) {
		w.t.Fatalf("%s %s = %s, want %s; object %s", key, fields, encoded(got), encoded(want), encoded(w.data[key]))
	}
}

func (w *world) condition(name, expected string) {
	w.t.Helper()
	list, _ := w.get(roomKey, "status.conditions").([]any)
	for _, item := range list {
		c := item.(doc)
		if c["type"] == name && c["status"] == expected && c["observedGeneration"] == w.get(roomKey, "metadata.generation") {
			return
		}
	}
	w.t.Fatalf("conditions %s, want %s=%s at current generation", encoded(list), name, expected)
}

const (
	roomKey     = "/apis/theater.liken.sh/v1alpha1/namespaces/media/theaters/studio"
	controlKey  = "/apis/media.liken.sh/v1alpha1/namespaces/media/playercontrols/remote"
	playerKey   = "/apis/media.liken.sh/v1alpha1/namespaces/media/players/player"
	receiverKey = "/apis/equipment.liken.sh/v1alpha1/receivers/amp"
	tvKey       = "/apis/equipment.liken.sh/v1alpha1/televisions/tv"
	displayKey  = "/apis/display.liken.sh/v1alpha1/displays/panel"
)

func resource(key, kind string, spec, status doc) doc {
	parts := strings.Split(key, "/")
	meta := doc{"name": path.Base(key), "generation": 1, "uid": fmt.Sprintf("%s-uid", path.Base(key))}
	if parts[4] == "namespaces" {
		meta["namespace"] = parts[5]
	}
	return doc{"apiVersion": parts[2] + "/" + parts[3], "kind": kind, "metadata": meta, "spec": spec, "status": status}
}

func direct(extra string) []doc {
	return directAt(extra, 1)
}

func directAt(extra string, generation int) []doc {
	return []doc{{"type": "ControlReady", "status": "True", "reason": "DirectControl", "observedGeneration": generation}, {"type": "Reachable", "status": "True"}, {"type": extra, "status": "True", "observedGeneration": generation}}
}

func studio(t *testing.T) *world {
	w := newWorld(t)
	w.addStudio("")
	return w
}

func (w *world) addStudio(suffix string) {
	add := func(key, kind string, spec, status doc) {
		w.change(key+suffix, resource(key+suffix, kind, spec, status))
	}
	ref := func(name string) doc { return doc{"name": name + suffix} }
	spec := doc{
		"mode": "Control", "playerRef": ref("player"), "controlRef": ref("remote"),
		"receiverRef": ref("amp"), "input": "MPLAY", "televisionRef": ref("tv"),
		"displayRef": ref("panel"), "volume": doc{"max": 70},
	}
	screen := doc{"node": "node-1" + suffix, "monitor": "panel" + suffix, "idleClaim": "media/idle" + suffix, "playClaim": "media/movie" + suffix}
	add(roomKey, "Theater", spec, nil)
	control := doc{"mode": "External", "name": "remote" + suffix}
	add(playerKey, "Player", doc{"power": "On", "control": control}, doc{
		"control": merge(control, doc{"observedGeneration": 1}), "screen": screen,
	})
	add(controlKey, "PlayerControl", doc{"playerRef": ref("player")}, doc{"player": doc{
		"uid": "player" + suffix + "-uid", "generation": 1, "session": "session" + suffix,
		"power": "On", "screen": screen, "active": false, "awake": true,
	}})
	input := doc{"name": "MPLAY", "machine": screen["node"], "monitor": screen["monitor"], "soundMode": "STEREO"}
	add(receiverKey, "Receiver", doc{"inputs": []doc{input}}, doc{
		"conditions":   direct("Connected"),
		"capabilities": doc{"standby": true, "volume": doc{"min": 0, "max": 98, "step": 0.5}},
		"zones":        doc{"main": doc{"input": "GAME", "power": "On", "volume": "30.5"}},
	})
	add(tvKey, "Television", doc{}, doc{
		"conditions": direct("InCharge"), "power": "On", "displays": []doc{ref("panel")},
	})
	add(displayKey, "Display", nil, doc{"node": screen["node"], "surfaces": []doc{{"claim": screen["idleClaim"], "region": "full"}}})
}

func now() string { return time.Now().UTC().Format(time.RFC3339Nano) }

func press(id int, action string) doc { return doc{"id": id, "action": action, "at": now()} }

func (w *world) player(changes doc) { w.status(controlKey, doc{"player": changes}) }
