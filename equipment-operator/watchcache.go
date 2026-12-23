package main

import (
	"sync"
	"sync/atomic"

	"github.com/liken-sh/liken/kubernetes/informer"
)

// watchStore records the informer.View of the running informer, so a
// pass can read the informer's store in place of the API server.
// objectcache.go explains when a pass reads the store and when it reads
// the API server. The zero value and a nil pointer have no view, so a
// caller with no watch, such as a test that runs one pass, reads the
// API server.
type watchStore struct {
	relisting func()
	// arrived, when not nil, receives each new or changed object of the
	// Receiver watch before the watch wakes a loop.
	arrived  func(object any)
	reopened atomic.Uint64
	mu       sync.Mutex
	held     informer.View
}

// hold records the view of a running informer, and release clears it
// when the informer stops, so no pass reads a store that nothing keeps
// current. selected is true when the watch has a field or label
// selector. The store then has only part of the collection, so the view
// is not Whole.
func (w *watchStore) hold(view informer.View, selected bool) {
	if w == nil {
		return
	}
	w.mu.Lock()
	defer w.mu.Unlock()
	view.Whole = !selected
	w.held = view
}

func (w *watchStore) release() {
	w.hold(informer.View{}, false)
}

func (w *watchStore) view() informer.View {
	if w == nil {
		return informer.View{}
	}
	w.mu.Lock()
	defer w.mu.Unlock()
	return w.held
}
