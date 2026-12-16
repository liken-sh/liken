package resourceslice

import (
	"context"
	"reflect"
	"sync"
	"sync/atomic"

	"k8s.io/apimachinery/pkg/apis/meta/v1/unstructured"
	"k8s.io/apimachinery/pkg/runtime/schema"
	"k8s.io/client-go/dynamic"
	"k8s.io/client-go/tools/cache"

	"github.com/liken-sh/liken/kubernetes/informer"
	"github.com/liken-sh/liken/kubernetes/memo"
)

// Watch follows one driver's slice on one node.
type Watch struct {
	name    string
	wake    func()
	held    informer.Held
	fresh   atomic.Bool
	publish sync.Mutex

	// The watch can deliver the echo before the API server returns
	// the write. Keep its version until the response arrives so the
	// handler never waits on a network request.
	mu              sync.Mutex
	writing         bool
	during, written string
}

// Start watches the slice until ctx ends. wake requests a pass after
// the first read, a change by another writer, or recovery from a failed
// watch. reopened, if supplied, counts accepted reconnections.
func Start(ctx context.Context, client dynamic.Interface, name string, wake func(), reopened func()) *Watch {
	w := &Watch{name: name, wake: wake}
	source := informer.Source{
		Resource:      schema.GroupVersionResource{Group: "resource.k8s.io", Version: "v1", Resource: "resourceslices"},
		FieldSelector: "metadata.name=" + name,
	}
	collection := informer.Start(ctx, client, source, informer.Options{
		Handler: cache.ResourceEventHandlerDetailedFuncs{
			AddFunc: func(obj any, initial bool) {
				if !initial {
					w.changed(obj)
				}
			},
			UpdateFunc: func(old, obj any) {
				before, after := old.(*unstructured.Unstructured), obj.(*unstructured.Unstructured)
				if before.GetUID() != after.GetUID() || !reflect.DeepEqual(before.Object["spec"], after.Object["spec"]) {
					w.changed(obj)
				}
			},
			DeleteFunc: func(any) { wake() },
		},
		Synced:              wake,
		Reopened:            reopened,
		UnreadyOnWatchError: true,
		Recovered: func() {
			w.Refresh()
			wake()
		},
	})
	w.held = informer.Held{View: collection.View(), Versions: memo.New()}
	return w
}

// Refresh forces the next Ensure to read the API server. A recovered
// watch may still be delivering changes made during the outage.
func (w *Watch) Refresh() {
	if w != nil {
		w.fresh.Store(true)
	}
}

func (w *Watch) confirmAbsence() {
	if w == nil {
		return
	}
	view := w.held.View
	if !view.Ready() || len(view.Store.ListKeys()) != 0 {
		w.Refresh()
	}
}

// At most one event during a write can be its echo. Wake immediately
// for any others. A failed write leaves every event unconfirmed.
func (w *Watch) changed(obj any) {
	version := obj.(*unstructured.Unstructured).GetResourceVersion()
	w.mu.Lock()
	switch {
	case version != "" && version == w.written:
		w.mu.Unlock()
	case w.writing && version != "" && w.during == "":
		w.during = version
		w.mu.Unlock()
	default:
		w.mu.Unlock()
		w.wake()
	}
}

func (w *Watch) write(send func() (string, error)) error {
	w.mu.Lock()
	w.writing = true
	w.mu.Unlock()
	var version string
	err := w.held.Versions.Send(w.name, func() (string, error) {
		var err error
		version, err = send()
		return version, err
	})
	w.mu.Lock()
	if err != nil {
		version = ""
	}
	wake := w.during != "" && w.during != version
	w.writing, w.during, w.written = false, "", version
	w.mu.Unlock()
	if wake {
		w.wake()
	}
	return err
}
