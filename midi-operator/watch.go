package main

// Both parts of the program work in passes. A pass compares the whole
// state that it needs with what the cluster and the router have, and an
// event starts one: a change of a watched object, or an announcement of
// the router.

import (
	"context"
	"time"

	"k8s.io/apimachinery/pkg/runtime/schema"
	"k8s.io/client-go/dynamic"
	"k8s.io/client-go/tools/cache"

	"github.com/liken-sh/liken/kubernetes/informer"
)

var (
	portsResource        = schema.GroupVersionResource{Group: domain, Version: "v1alpha1", Resource: "midiports"}
	connectionsResource  = schema.GroupVersionResource{Group: domain, Version: "v1alpha1", Resource: "midiconnections"}
	synthesizersResource = schema.GroupVersionResource{Group: domain, Version: "v1alpha1", Resource: "synthesizers"}
	clocksResource       = schema.GroupVersionResource{Group: domain, Version: "v1alpha1", Resource: "midiclocks"}
	sequencersResource   = schema.GroupVersionResource{Group: domain, Version: "v1alpha1", Resource: "sequencers"}
	slicesResource       = schema.GroupVersionResource{Group: "resource.k8s.io", Version: "v1", Resource: "resourceslices"}
	claimsResource       = schema.GroupVersionResource{Group: "resource.k8s.io", Version: "v1", Resource: "resourceclaims"}
	podsResource         = schema.GroupVersionResource{Version: "v1", Resource: "pods"}
	nodesResource        = schema.GroupVersionResource{Version: "v1", Resource: "nodes"}
)

// waker starts a pass. Several signals that arrive during one pass start
// one more.
type waker chan struct{}

func newWaker() waker { return make(waker, 1) }

func (w waker) signal() {
	select {
	case w <- struct{}{}:
	default:
	}
}

// follow watches a collection and signals on each change that handler
// lets through. A watch that recovers signals too, because passes stop
// while the API server forbids a watch.
func (w waker) follow(ctx context.Context, watcher dynamic.Interface, from informer.Source, options informer.Options) *informer.Collection {
	options.Synced, options.Recovered = w.signal, w.signal
	return informer.Start(ctx, watcher, from, options)
}

// loop is how one part of the program runs its passes.
type loop struct {
	watched []*informer.Collection
	// changes starts a pass too, and it can be nil.
	changes <-chan struct{}
	// quiet is how long no signal must arrive before a pass starts.
	quiet time.Duration
	// retry is the wait after a pass that didn't finish its work.
	retry  time.Duration
	report func(string)
	pass   func(context.Context) (again bool, err error)
}

// run runs a pass for each signal until ctx ends or changes closes. It
// reports whether changes closed.
//
// No pass runs until every collection is complete. A pass before that
// would take an object that it hasn't read yet for a missing one, and
// disconnect a pair that is playing.
//
// A pass that returns true, or an error, runs again after retry, because
// no event follows a request that failed.
func (l loop) run(ctx context.Context, wake waker) (closed bool) {
	var retry <-chan time.Time
	for {
		select {
		case <-ctx.Done():
		case <-wake:
			wake.waitForQuiet(ctx, l.quiet)
		case <-retry:
		case _, open := <-l.changes:
			if !open {
				return ctx.Err() == nil
			}
		}
		// select picks at random when a signal and the end of ctx are both
		// ready, so check again before a pass starts.
		if ctx.Err() != nil {
			return false
		}
		if !synced(l.watched) {
			continue
		}
		retry = nil
		again, err := l.pass(ctx)
		if err != nil && ctx.Err() == nil {
			l.report(err.Error())
		}
		if again || err != nil {
			retry = time.After(l.retry)
		}
	}
}

// waitForQuiet returns when no signal has arrived for a time, or when ctx
// ends.
func (w waker) waitForQuiet(ctx context.Context, quiet time.Duration) {
	for quiet > 0 {
		select {
		case <-w:
		case <-time.After(quiet):
			return
		case <-ctx.Done():
			return
		}
	}
}

func synced(watched []*informer.Collection) bool {
	for _, collection := range watched {
		if !collection.Synced() {
			return false
		}
	}
	return true
}

func waitForEnd(watched []*informer.Collection) {
	for _, collection := range watched {
		<-collection.Done()
	}
}

// markHandler signals when an object is added or deleted, and when an
// update changes its mark, the part of it that a pass reads. So a write
// of the program's own starts no pass when it doesn't change the mark.
// An object that doesn't convert is reported and signals, because a
// needless pass costs less than a missed change.
func markHandler[T any](signal func(), mark func(T) string) cache.ResourceEventHandler {
	return cache.ResourceEventHandlerFuncs{
		AddFunc:    func(any) { signal() },
		DeleteFunc: func(any) { signal() },
		UpdateFunc: func(previous, current any) {
			before, earlier := informer.Convert[T](previous)
			after, err := informer.Convert[T](current)
			if err != nil {
				informer.Report("a new copy", err)
			}
			if err != nil || earlier != nil || mark(before) != mark(after) {
				signal()
			}
		},
	}
}
