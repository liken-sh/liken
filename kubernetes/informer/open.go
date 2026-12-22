package informer

// client-go doesn't say when the API server is silent. When a watch request
// times out or its connection ends without an answer, Request.Watch tries
// again, up to ten times, and then returns a watch that has no events and is
// closed, with no error:
//
// https://github.com/kubernetes/client-go/blob/v0.37.3/rest/request.go#L816-L819
//
// That suits the reflector, which then asks again from the last version it
// has. But it isn't an accepted watch. A Collection that took it for one
// would report Synced for as long as the API server is silent. And a request
// that the API server accepts and never answers returns nothing at all.
//
// So open judges the answer itself. The reflector still gets the empty watch,
// because an error would make it read the whole collection again.

import (
	"context"
	"errors"
	"reflect"
	"time"

	"k8s.io/apimachinery/pkg/watch"
)

const (
	// answerTime is how long a watch request can go unanswered before the
	// store counts as out of date (Options.UnreadyOnWatchError). The API
	// server answers a watch at once, also when it has no events.
	answerTime = 3 * time.Second

	// openLimit is when an unanswered request is given up, because its
	// answer can be lost although the API server works again. It is much
	// longer than answerTime, so that an API server that is only slow
	// doesn't get the same request again and again.
	openLimit = 30 * time.Second
)

var errUnanswered = errors.New("the API server didn't answer the watch request")

// open sends a watch request. late runs when the answer takes longer than
// answerTime. When no answer arrives at all, open returns errUnanswered with
// a watch that has no events.
func open(ctx context.Context, request func(context.Context) (watch.Interface, error), late func()) (watch.Interface, error) {
	type answer struct {
		stream watch.Interface
		err    error
	}
	ctx, cancel := context.WithCancelCause(ctx)
	answers := make(chan answer, 1)
	go func() {
		stream, err := request(ctx)
		answers <- answer{stream, err}
	}()
	overdue, limit := time.NewTimer(answerTime), time.NewTimer(openLimit)
	defer overdue.Stop()
	defer limit.Stop()
	for {
		select {
		case <-overdue.C:
			late()
		case <-limit.C:
			// The request ends with its context, and its answer follows.
			cancel(errUnanswered)
		case got := <-answers:
			switch {
			case context.Cause(ctx) == errUnanswered, got.err == nil && isEmpty(got.stream):
				if got.stream != nil {
					got.stream.Stop()
				}
				cancel(nil)
				return watch.NewEmptyWatch(), errUnanswered
			case got.err != nil:
				cancel(nil)
				return nil, got.err
			}
			return openWatch{got.stream, cancel}, nil
		}
	}
}

// isEmpty reports whether stream is what watch.NewEmptyWatch returns. Its
// type is the only sign: a watch that the API server accepted and closed at
// once has a closed channel too.
func isEmpty(stream watch.Interface) bool {
	return reflect.TypeOf(stream) == reflect.TypeOf(watch.NewEmptyWatch())
}

// openWatch is an accepted watch. The context of its request has to last as
// long as the watch, so Stop ends it.
type openWatch struct {
	watch.Interface
	cancel context.CancelCauseFunc
}

func (w openWatch) Stop() {
	w.Interface.Stop()
	w.cancel(nil)
}
