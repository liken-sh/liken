package main

// A pass takes every Recording one step further. It reads the cluster
// from the stores of the watches, so a pass that changes nothing sends no
// request. Each step is safe to repeat, and what the next step needs is in
// the cluster, so another copy of the operator can continue at any point.

import (
	"context"
	"errors"
	"fmt"
	"maps"
	"net/http"
	"os"
	"time"

	"github.com/liken-sh/liken/kubernetes/apiclient"
	"github.com/liken-sh/liken/kubernetes/events"
	"github.com/liken-sh/liken/kubernetes/informer"
	"github.com/liken-sh/liken/kubernetes/memo"
	"github.com/liken-sh/liken/recording-operator/recording"
	"github.com/liken-sh/liken/studio-operator/studio"
)

// componentName is the source of each Event, and the value of
// labelManagedBy.
const componentName = "recording-operator"

type operator struct {
	client *apiclient.Client
	// recorder posts the Events.
	recorder *events.Recorder
	// image is the recorder's image.
	image string
	// transport carries the requests to the recorders' pods.
	transport http.RoundTripper

	watched    watched
	recordings *memo.Versions
	pods       children[pod, *pod]
	jobs       children[job, *job]
	claims     children[resourceClaim, *resourceClaim]
	readers    *stateReaders

	// replaced is what each session keeps from its last pod, by the UID of
	// the Recording.
	replaced map[string]replacement

	// unreadable has the version of each Recording that the operator
	// reported because it doesn't decode, and warned the warnings about its
	// outbox that it posted. Both are by the Recording's UID, and keep an
	// Event from repeating on every pass. An operator that restarts posts it
	// once more.
	unreadable map[string]string
	warned     map[string]outboxWarnings

	// refusals has the creates that the API server refused, by the UID of
	// the Recording.
	refusals map[string]refusal

	// next is when the pass that runs now wants the next one, or zero when
	// only an event starts it.
	next time.Time
}

func newOperator(client *apiclient.Client, recorder *events.Recorder, transport http.RoundTripper, image string) *operator {
	return &operator{
		client: client, recorder: recorder, transport: transport, image: image,
		recordings: memo.New(), replaced: map[string]replacement{},
		unreadable: map[string]string{}, warned: map[string]outboxWarnings{}, refusals: map[string]refusal{},
	}
}

// wakeAt asks for a pass at a time.
func (o *operator) wakeAt(at time.Time) {
	if o.next.IsZero() || at.Before(o.next) {
		o.next = at
	}
}

func (o *operator) log(format string, arguments ...any) {
	fmt.Fprintf(os.Stderr, componentName+": "+format+"\n", arguments...)
}

func (o *operator) pass(ctx context.Context) error {
	o.next = time.Time{}
	readable, unreadable, err := o.listRecordings()
	if err != nil {
		return err
	}
	// The readable ones come first, and settle changes them in place.
	recordings := append(readable, unreadable...)
	c := &cluster{recordings: recordings, studios: map[string]studio.Studio{}, sources: map[string]audioSource{}}
	studios := o.watched.studios.View()
	c.studioKindMissing = studios.Absent
	for _, each := range informer.CachedList[studio.Studio](studios) {
		c.studios[each.Metadata.Namespace+"/"+each.Metadata.Name] = each
	}
	for _, each := range informer.CachedList[audioSource](o.watched.sources.View()) {
		c.sources[each.Metadata.Name] = each
	}

	existing := map[string]bool{}
	for _, each := range recordings {
		existing[each.Metadata.UID] = true
	}
	o.readers.keepOnly(existing)
	forget(o.replaced, existing)
	forget(o.unreadable, existing)
	forget(o.warned, existing)
	forget(o.refusals, existing)

	var problems []error
	for index := range readable {
		// Stop between two Recordings when the operator shuts down, so it
		// gives up the Lease with no write in flight.
		if ctx.Err() != nil {
			break
		}
		// The steps change the element in place, so the Recordings after it
		// see its new snapshot and directory.
		if err := o.settle(&recordings[index], c); err != nil {
			problems = append(problems, fmt.Errorf("the Recording %s/%s: %w", recordings[index].Metadata.Namespace, recordings[index].Metadata.Name, err))
		}
	}
	return errors.Join(problems...)
}

// forget drops what the operator remembers about the Recordings that no
// longer exist.
func forget[T any](remembered map[string]T, existing map[string]bool) {
	maps.DeleteFunc(remembered, func(uid string, _ T) bool { return !existing[uid] })
}

func (o *operator) settle(r *recording.Recording, c *cluster) error {
	if deleting(r) && !hasFinalizer(r) {
		// Another controller's finalizer holds the object. The operator has
		// nothing left to do for it.
		return nil
	}
	if r.Active() {
		return o.capture(r, c)
	}
	return o.finish(r, c)
}
