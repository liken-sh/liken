package informer

// A kind can come from a CRD that another operator installs, and the
// cluster may not run that operator. When Options.Absent matches the
// list error, such as a 404, the informer stores an empty collection
// and reports it synced. The operator then starts, and its passes read
// the empty store without a request to the API server.
//
// No watch reports that a CRD was installed, so the informer must list
// again to find out. After the empty list, the reflector gets
// quietWatch in place of a real watch. quietWatch sends nothing until
// Options.AbsentRecheck has passed and then sends 410 Gone, which makes
// the reflector list the collection again. A real watch would fail with
// 404, and the reflector would back off, list again, and log the
// failure about every 30 seconds while the CRD is missing.
//
// A real watch is also unsafe after the empty list. The list is built
// here and has no resourceVersion, so the watch would open with none.
// A watch with no resourceVersion sends the objects that exist when it
// opens and reports no deletion made before then. If the CRD were
// installed between the list and the watch, the API server would accept
// that watch, the reflector would resume from no version, and an object
// deleted while no watch was open would stay in the store.
//
// A 404 can also be brief, for example while an API server starts. The
// API server deletes the objects of a kind before the kind itself, so a
// watch that ends with a removed CRD leaves an empty store. While the
// store has objects, the informer therefore keeps them and asks again,
// and takes the kind for absent only after heldAbsentAfter.

import (
	"cmp"
	"context"
	"net/http"
	"sync"
	"time"

	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/apis/meta/v1/unstructured"
	"k8s.io/apimachinery/pkg/runtime"
	"k8s.io/apimachinery/pkg/watch"
	"k8s.io/klog/v2"
)

// defaultAbsentRecheck is the interval that Options.AbsentRecheck uses
// when it is zero. A CRD appears when a person installs an operator, so
// a few minutes is soon enough, and it costs one list request per
// interval.
const defaultAbsentRecheck = 5 * time.Minute

// heldAbsentAfter is how long the API server must answer that a
// collection is absent while the store has objects of it. A CRD can be
// removed while no watch is open, and then no event reports the end of
// its objects.
const heldAbsentAfter = 5 * time.Minute

// longestAsk is the longest pause between two lists of a collection that
// may be absent. The first pause is a second, and each one doubles.
const longestAsk = 30 * time.Second

// absence is the part of Options that handles an absent collection. In
// the zero value, matches is nil, so every list error is a failure.
type absence struct {
	matches func(error) bool
	recheck time.Duration

	// after is Options.AbsentAfter.
	after time.Duration

	// first replaces recheck until firstEnds.
	first     time.Duration
	firstEnds time.Time
}

// firstRechecks is how long Options.AbsentRecheckAtFirst applies.
const firstRechecks = time.Minute

// absence copies the options once, before the reflector starts, so the
// reflector's goroutines do not read Options concurrently.
func (o Options) absence() absence {
	recheck := o.AbsentRecheck
	if recheck == 0 {
		recheck = defaultAbsentRecheck
	}
	return absence{matches: o.Absent, recheck: recheck, after: o.AbsentAfter, first: cmp.Or(o.AbsentRecheckAtFirst, recheck), firstEnds: time.Now().Add(firstRechecks)}
}

// wait returns the time until the next list.
func (a absence) wait() time.Duration {
	if time.Now().Before(a.firstEnds) {
		return a.first
	}
	return a.recheck
}

func (a absence) is(err error) bool {
	return err != nil && a.matches != nil && a.matches(err)
}

// confirm calls ask until it returns something else than the error of an
// absent collection, or until that error has lasted long enough. known is
// true for a collection that is already taken for absent. holds reports
// whether the store has objects, and failed gets each error in between.
func (a absence) confirm(ctx context.Context, known bool, holds func() bool, failed func(error), ask func() error) error {
	began := time.Now()
	for pause := time.Second; ; pause = min(2*pause, longestAsk) {
		err := ask()
		if known || !a.is(err) {
			return err
		}
		lasts := a.after
		if holds() {
			lasts = max(lasts, heldAbsentAfter)
		}
		left := lasts - time.Since(began)
		if left <= 0 {
			return err
		}
		failed(err)
		select {
		case <-ctx.Done():
			return ctx.Err()
		case <-time.After(min(pause, left)):
		}
	}
}

// presence logs that a kind is gone for good, and that it is back. It logs
// nothing about a kind that this process has never read, because a cluster can
// do without the component that installs it.
type presence struct {
	log   klog.Logger
	watch string

	mu sync.Mutex
	// read is true once the API server has served the kind. since is the
	// first answer without the kind after that, and logged is true after the
	// line about it.
	read   bool
	since  time.Time
	logged bool
}

func (p *presence) found() {
	p.mu.Lock()
	defer p.mu.Unlock()
	if p.logged {
		p.log.Info("The kind can be read again", "watch", p.watch)
	}
	p.read, p.since, p.logged = true, time.Time{}, false
}

// missing gets each answer that makes the informer take the kind for absent.
// held is true when the store loses its objects with it, and then confirm has
// waited already. An empty store loses nothing, so its line waits until the
// answer has lasted for heldAbsentAfter.
func (p *presence) missing(cause error, held bool) {
	p.mu.Lock()
	defer p.mu.Unlock()
	if !p.read || p.logged {
		return
	}
	if p.since.IsZero() {
		p.since = time.Now()
	}
	if held || time.Since(p.since) >= heldAbsentAfter {
		p.logged = true
		p.log.Info("The kind can't be read any more, so all its objects count as deleted", "watch", p.watch, "error", cause)
	}
}

// list returns an empty collection in place of an error that means the
// collection is absent.
func (a absence) list(items runtime.Object, err error) (runtime.Object, error) {
	if a.is(err) {
		return &unstructured.UnstructuredList{}, nil
	}
	return items, err
}

// watch returns quietWatch and true for the watch that the reflector
// opens after the empty list, which has no resourceVersion. It returns
// false for every other watch, which then goes to the API server. That
// includes the reflector's first read, a streaming list with
// sendInitialEvents set. The API server refuses the streaming list of
// an absent collection, and the reflector falls back to a plain list.
func (a absence) watch(ctx context.Context, request metav1.ListOptions) (watch.Interface, bool) {
	if a.matches == nil || request.ResourceVersion != "" || request.SendInitialEvents != nil {
		return nil, false
	}
	return quietWatch(ctx, a.wait()), true
}

// quietWatch returns a watch that sends nothing for recheck and then
// sends 410 Gone. It stops when ctx ends.
func quietWatch(ctx context.Context, recheck time.Duration) watch.Interface {
	stream := watch.NewRaceFreeFake()
	go func() {
		timer := time.NewTimer(recheck)
		defer timer.Stop()
		select {
		case <-ctx.Done():
			stream.Stop()
		case <-timer.C:
			// The reflector stops the stream after it reads
			// the error, and Error does nothing on a stream
			// that was stopped.
			stream.Error(&metav1.Status{
				Status: metav1.StatusFailure, Code: http.StatusGone, Reason: metav1.StatusReasonExpired,
				Message: "the collection was absent and may exist now, so list it again",
			})
		}
	}()
	return stream
}
