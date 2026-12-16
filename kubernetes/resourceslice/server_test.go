package resourceslice

import (
	"encoding/json"
	"fmt"
	"net/http"
	"slices"
	"sync/atomic"
	"testing"
	"testing/synctest"
	"time"

	"k8s.io/client-go/dynamic"

	"github.com/liken-sh/liken/kubernetes/apiclient"
	"github.com/liken-sh/liken/kubernetes/apiservertest"
)

const (
	node   = "worker"
	driver = "test.liken.sh"
	name   = node + "-" + driver
)

type device struct {
	Name string `json:"name"`
}

func published(version, deviceName string, generation int64) *Slice[device] {
	return &Slice[device]{
		APIVersion: "resource.k8s.io/v1", Kind: "ResourceSlice",
		Metadata: Meta{Name: name, ResourceVersion: version},
		Spec:     Spec[device]{NodeName: node, Driver: driver, Pool: Pool{Name: node, Generation: generation, ResourceSliceCount: 1}, Devices: []device{{deviceName}}},
	}
}

// The fake serves a slice and its watch independently so a test can
// delay an echo or change the slice while a watch is down.
type sliceServer struct {
	t              *testing.T
	client         *apiclient.Client
	dynamic        dynamic.Interface
	watch          *Watch
	current        *Slice[device]
	events         chan string
	requests       chan string
	wakes, reopens atomic.Int32
	watchFailure   atomic.Int32
	version        int
	writeReply     string
	beforeReply    chan struct{}
	readFailure    int
}

func newServer(t *testing.T, current *Slice[device]) *sliceServer {
	t.Helper()
	s := &sliceServer{t: t, current: current, events: make(chan string, 8), requests: make(chan string, 128), version: 10}
	server := apiservertest.Start(t, s)
	s.client = apiclient.New(apiservertest.Host, server.Client(), "")
	var err error
	s.dynamic, err = dynamic.NewForConfig(server.Config())
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { time.Sleep(time.Minute) })
	return s
}

func (s *sliceServer) start() {
	s.watch = Start(s.t.Context(), s.dynamic, name, func() { s.wakes.Add(1) }, func() { s.reopens.Add(1) })
	synctest.Wait()
}

func (s *sliceServer) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Content-Type", "application/json")
	if r.Method == http.MethodGet && r.URL.Path == Path {
		s.stream(w, r)
		return
	}
	s.requests <- r.Method

	want := Path + "/" + name
	if r.Method == http.MethodPost {
		want = Path
	}
	if r.URL.Path != want {
		s.t.Errorf("unexpected request to %s", r.URL)
	}
	switch r.Method {
	case http.MethodPost, http.MethodPut:
		var next Slice[device]
		if err := json.NewDecoder(r.Body).Decode(&next); err != nil {
			s.t.Error(err)
			w.WriteHeader(400)
			return
		}
		stale := s.current == nil || next.Metadata.ResourceVersion != s.current.Metadata.ResourceVersion
		if r.Method == http.MethodPut && stale || r.Method == http.MethodPost && s.current != nil {
			w.WriteHeader(http.StatusConflict)
			return
		}
		s.version++
		next.Metadata.ResourceVersion = fmt.Sprint(s.version)
		s.current = &next
		if s.beforeReply != nil {
			<-s.beforeReply
		}
		if s.writeReply != "" {
			fmt.Fprint(w, s.writeReply)
			return
		}
	case http.MethodDelete:
		if s.current == nil {
			w.WriteHeader(http.StatusNotFound)
			return
		}
		var options struct {
			Preconditions struct{ ResourceVersion string }
		}
		if r.ContentLength != 0 {
			if err := json.NewDecoder(r.Body).Decode(&options); err != nil {
				s.t.Error(err)
			}
			if options.Preconditions.ResourceVersion != s.current.Metadata.ResourceVersion {
				w.WriteHeader(http.StatusConflict)
				return
			}
		}
		s.current = nil
		return
	case http.MethodGet:
		if s.readFailure != 0 {
			w.WriteHeader(s.readFailure)
			return
		}
		if s.current == nil {
			w.WriteHeader(http.StatusNotFound)
			return
		}
	}
	_ = json.NewEncoder(w).Encode(s.current)
}

func (s *sliceServer) stream(w http.ResponseWriter, r *http.Request) {
	q := r.URL.Query()
	if selector := q.Get("fieldSelector"); selector != "metadata.name="+name {
		s.t.Errorf("field selector = %q", selector)
	}
	if q.Get("watch") != "true" {
		s.requests <- "LIST"
		items := []*Slice[device]{}
		if s.current != nil {
			items = append(items, s.current)
		}
		_ = json.NewEncoder(w).Encode(map[string]any{"kind": "ResourceSliceList", "apiVersion": "resource.k8s.io/v1", "metadata": map[string]string{"resourceVersion": "10"}, "items": items})
		return
	}
	s.requests <- "WATCH"
	if failure := int(s.watchFailure.Load()); failure != 0 {
		w.WriteHeader(failure)
		fmt.Fprintf(w, `{"kind":"Status","apiVersion":"v1","status":"Failure","reason":%q,"code":%d}`, http.StatusText(failure), failure)
		return
	}
	if q.Get("sendInitialEvents") == "true" {
		if s.current != nil {
			fmt.Fprintln(w, event("ADDED", s.current))
		}
		fmt.Fprintln(w, `{"type":"BOOKMARK","object":{"apiVersion":"resource.k8s.io/v1","kind":"ResourceSlice","metadata":{"resourceVersion":"10","annotations":{"k8s.io/initial-events-end":"true"}}}}`)
	}
	w.(http.Flusher).Flush()
	for {
		select {
		case <-r.Context().Done():
			return
		case line := <-s.events:
			if line == "" {
				return
			}
			fmt.Fprintln(w, line)
			w.(http.Flusher).Flush()
		}
	}
}

func event(kind string, item *Slice[device]) string {
	raw, _ := json.Marshal(item)
	return fmt.Sprintf(`{"type":%q,"object":%s}`, kind, raw)
}

func (s *sliceServer) ensure(action Action, devices ...device) Result[device] {
	s.t.Helper()
	result, err := Ensure(s.watch, s.client, node, driver, OwnerReference{UID: "node-uid"}, devices, slices.Equal)
	if err != nil || result.Action != action {
		s.t.Fatalf("Ensure returned %+v, %v, want %v", result, err, action)
	}
	return result
}

func (s *sliceServer) checkRequests(want ...string) {
	s.t.Helper()
	if got := s.sent(); !slices.Equal(got, want) {
		s.t.Fatalf("requests = %v, want %v", got, want)
	}
}

func (s *sliceServer) sent() []string {
	var sent []string
	for len(s.requests) > 0 {
		sent = append(sent, <-s.requests)
	}
	return sent
}

func (s *sliceServer) deliver(kind string, item *Slice[device]) {
	s.events <- event(kind, item)
	synctest.Wait()
}

func (s *sliceServer) checkWakes(want int32) {
	s.t.Helper()
	if got := s.wakes.Swap(0); got != want {
		s.t.Fatalf("the watch woke the operator %d times, want %d", got, want)
	}
}
