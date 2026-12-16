package main

// Every watch in this program runs on client-go's reflector through
// the informer package, which also keeps the copy of the collection
// that a pass reads (objectcache.go). The operator watches Displays,
// Layouts, the pods on its node and its own ResourceSlice. display-api
// watches its capture sidecars, TLS Secrets and the client CA ConfigMap.

import (
	"context"
	"sync"

	"k8s.io/apimachinery/pkg/runtime/schema"
	"k8s.io/client-go/dynamic"
	"k8s.io/client-go/tools/cache"

	"github.com/liken-sh/liken/kubernetes/informer"
	"github.com/liken-sh/liken/kubernetes/resourceslice"
)

// The collections this program watches.
var (
	displayResource   = schema.GroupVersionResource{Group: DisplayGroup, Version: DisplayVersion, Resource: "displays"}
	layoutResource    = schema.GroupVersionResource{Group: DisplayGroup, Version: DisplayVersion, Resource: "layouts"}
	podResource       = schema.GroupVersionResource{Version: "v1", Resource: "pods"}
	secretResource    = schema.GroupVersionResource{Version: "v1", Resource: "secrets"}
	configMapResource = schema.GroupVersionResource{Version: "v1", Resource: "configmaps"}
)

// wakeWatch watches one collection and calls wake on each change until
// ctx ends. wake receives no object, because the pass it starts reads
// the returned collection.
//
// A nil handler wakes on every add, update, and delete. openLayouts
// uses it, because a Layout has no status and every update is an edit.
// openPods and openDisplays pass a handler that wakes only on the
// changes their passes read.
//
// wake also runs once when the first list completes, even for an empty
// list. A pass at startup can read the collection before that list,
// and a change made in between shows up in the list and not as an
// event.
//
// When the API server closes the watch, the informer resumes it from
// the last resourceVersion, or lists again after a 410 Gone, so every
// change still calls wake. Each watch opened after the first
// increments display_watch_restarts_total.
func wakeWatch(ctx context.Context, client dynamic.Interface, kind reconcileKind, source informer.Source,
	handler cache.ResourceEventHandler, wake func(), readings *metrics) *informer.Collection {
	if handler == nil {
		handler = cache.ResourceEventHandlerFuncs{
			AddFunc:    func(any) { wake() },
			UpdateFunc: func(any, any) { wake() },
			DeleteFunc: func(any) { wake() },
		}
	}
	return informer.Start(ctx, client, source, informer.Options{
		Handler:  handler,
		Synced:   wake,
		Reopened: func() { readings.watchRestarted(kind) },
	})
}

// slicePublisher gives the output loop and the DRA plugin one view of
// this node's slice. An external edit or deletion requests a settled
// pass, so the watch handler never reads the card.
func slicePublisher(ctx context.Context, client dynamic.Interface, node string, wake func(), readings *metrics,
	pass func(*resourceslice.Watch)) func() {
	watch := resourceslice.Start(ctx, client, sliceName(node), wake, func() {
		readings.watchRestarted(kindResourceSlice)
	})
	// A prepare can publish while the output loop is reading the card.
	// Serialize from the read through the write and its log, or an older
	// reading could replace a newer one. applyMode already holds
	// modeSwitches here, so the pass must never wait for that lock.
	var mu sync.Mutex
	return func() {
		mu.Lock()
		defer mu.Unlock()
		pass(watch)
	}
}
