package main

// Both parts of the program work in passes. A pass compares the whole
// state that it needs with what the cluster and the router have, and an
// event starts one: a change of a watched object, or an announcement of
// the router.

import (
	"context"
	"fmt"
	"slices"
	"sync/atomic"
	"time"

	"k8s.io/apimachinery/pkg/runtime/schema"
	"k8s.io/client-go/dynamic"
	"k8s.io/client-go/tools/cache"

	"github.com/liken-sh/liken/kubernetes/failurelog"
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

// optional is a kind that only programs need, such as the MidiClocks. The
// operator's ClusterRole can forbid it, for example when the pod is newer
// than the role. The connections between instruments go on without it, and
// what the operator already knows about programs stays.
type optional struct {
	*informer.Collection
	answer, read atomic.Bool
}

func (w waker) followOptional(ctx context.Context, watcher dynamic.Interface, from informer.Source, options informer.Options) *optional {
	o := &optional{}
	answered := func() {
		if !o.answer.Swap(true) {
			w.signal()
		}
	}
	// Synced runs too when the API server sends the list and refuses the
	// watch. When the first list was refused, Recovered can run before the
	// store has the objects, so Synced starts a pass too.
	read := func() {
		o.read.Store(true)
		answered()
		w.signal()
	}
	options.Synced, options.Recovered, options.ListFailed = read, w.signal, func(error) { answered() }
	o.Collection = informer.Start(ctx, watcher, from, options)
	return o
}

// answered reports whether the API server has sent the objects or an error.
func (o *optional) answered() bool { return o.answer.Load() }

// known reports whether the store has ever had the objects. It keeps them
// after a permission is gone. A list is enough: while the API server refuses
// only the watch, the reflector lists again at least once a minute, and an
// object that a list doesn't have is gone.
func (o *optional) known() bool {
	if o.Synced() {
		o.read.Store(true)
	}
	return o.read.Load()
}

// logFailures returns the log of work that the program tries again until it
// succeeds. report gets one line for each cause, and not one for each try. The line
// about the end names the work, because one program has several of these logs.
func logFailures(work string, report func(string)) *failurelog.Log {
	return failurelog.New(failurelog.Options{
		Failed: func(cause error, _ bool) { report(cause.Error()) },
		Worked: func(lasted time.Duration) {
			report(fmt.Sprintf("%s works again, %s after the first failure", work, lasted))
		},
		Brief: time.Minute,
	})
}

// loop is how one part of the program runs its passes.
type loop struct {
	watched []*informer.Collection
	// programs has the kinds that a pass can go on without.
	programs []*optional
	// changes starts a pass too, and it can be nil.
	changes <-chan struct{}
	// quiet is how long no signal must arrive before a pass starts.
	quiet time.Duration
	// retry is the wait after a pass that didn't finish its work.
	retry  time.Duration
	report func(string)
	// work is what the passes do, for the log.
	work string
	pass func(context.Context) (again bool, err error)
}

// run runs a pass for each signal until ctx ends or changes closes. It
// reports whether changes closed.
//
// No pass runs until every watched collection is complete. A pass before
// that would take an object that it hasn't read yet for a missing one, and
// disconnect a pair that is playing. For the kinds of programs, it's enough
// that the API server has answered, even with an error.
//
// A pass that returns true, or an error, runs again after retry, because
// no event follows a request that failed.
func (l loop) run(ctx context.Context, wake waker) (closed bool) {
	var retry <-chan time.Time
	passes := logFailures(l.work, l.report)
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
		if !synced(l.watched) || slices.ContainsFunc(l.programs, func(o *optional) bool { return !o.answered() }) {
			continue
		}
		retry = nil
		again, err := l.pass(ctx)
		if ctx.Err() == nil {
			passes.Result(err)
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

func synced[C interface{ Synced() bool }](watched []C) bool {
	for _, collection := range watched {
		if !collection.Synced() {
			return false
		}
	}
	return true
}

func waitForEnd(watched []*informer.Collection, programs ...*optional) {
	for _, each := range programs {
		watched = append(watched, each.Collection)
	}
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
