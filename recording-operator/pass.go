package main

// A pass takes every Recording and every Recorder one step further, and then
// writes to the Songs where their files are. It reads the cluster from the
// stores of the watches, so a pass that changes nothing sends no request. Each
// step is safe to repeat, and what the next step needs is in the cluster, so
// another copy of the operator can continue at any point.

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
	"github.com/liken-sh/liken/kubernetes/failurelog"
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
	// passes logs each cause that ends a pass with an error.
	passes *failurelog.Log
	// recorder posts the Events.
	recorder *events.Recorder
	images   images
	// transport carries the requests to the recorders' pods.
	transport http.RoundTripper

	watched    watched
	recordings *memo.Versions
	recorders  *memo.Versions
	pods       children[pod, *pod]
	jobs       children[job, *job]
	claims     children[resourceClaim, *resourceClaim]
	// claimCopies has what the watch of claims shows.
	claimCopies watchCopies[resourceClaim]
	readers     *stateReaders

	// These are the objects of a Recorder's screen.
	deployments     children[deployment, *deployment]
	serviceAccounts children[serviceAccount, *serviceAccount]
	roleBindings    children[roleBinding, *roleBinding]
	roles           children[role, *role]
	splitters       *programReaders[splitterState]
	chordModels     *programReaders[chordsModel]
	players         *programReaders[playerSaying]
	conductors      *programReaders[conductorState]
	songs           *memo.Versions

	// volumes is what the operator found out about the claims of a Recorder
	// with spec.layers, by the UID of the Recorder.
	volumes map[string]volumeAnswer
	// outboxes is the same about the outbox of a chord finder.
	outboxes map[string]outboxAnswer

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
	// the Recording or the Recorder.
	refusals map[string]refusal

	// next is when the pass that runs now wants the next one, or zero when
	// only an event starts it.
	next time.Time
}

func newOperator(client *apiclient.Client, recorder *events.Recorder, transport http.RoundTripper, found images) *operator {
	return &operator{
		client: client, passes: failurelog.Lines(componentName, failurelog.To(os.Stderr)), recorder: recorder, transport: transport, images: found,
		recordings: memo.New(), recorders: memo.New(), songs: memo.New(), replaced: map[string]replacement{}, volumes: map[string]volumeAnswer{},
		outboxes:   map[string]outboxAnswer{},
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
	c := &cluster{recordings: recordings, studios: map[string]studio.Studio{}, sources: map[string]audioSource{}, synthesizers: map[string]synthesizer{}}
	studios := o.watched.studios.View()
	c.studioKindMissing = studios.Absent
	for _, each := range informer.CachedList[studio.Studio](studios) {
		c.studios[each.Metadata.Namespace+"/"+each.Metadata.Name] = each
	}
	for _, each := range informer.CachedList[audioSource](o.watched.sources.View()) {
		c.sources[each.Metadata.Name] = each
	}
	for _, each := range informer.CachedList[synthesizer](o.watched.synthesizers.View()) {
		c.synthesizers[each.Metadata.Name] = each
	}

	existing := map[string]bool{}
	for index := range recordings {
		existing[recordings[index].Metadata.UID], existing[ofChords.key(&recordings[index])] = true, true
		for _, second := range secondRecorders {
			existing[secondUID(&recordings[index], second)] = true
		}
	}
	o.readers.keepOnly(existing)
	forget(o.replaced, existing)
	forget(o.unreadable, existing)
	forget(o.warned, existing)
	recorders, outdated := o.listRecorders()
	c.recorders = map[string]*recording.Recorder{}
	for index, each := range recorders {
		existing[each.Metadata.UID], existing[layersKey(&each)] = true, true
		for _, kind := range soundPods {
			existing[kind.key(&each)] = true
		}
		existing[clockKey(&each)], existing[sequencerListenerKey(&each)] = true, true
		c.recorders[each.Metadata.Namespace+"/"+each.Metadata.Name] = &recorders[index]
	}
	for index := range recorders {
		existing[clockAccessKey(&recorders[index])] = true
	}
	forget(o.refusals, existing)
	forget(o.volumes, existing)
	forget(o.outboxes, existing)
	o.splitters.keepOnly(existing)
	o.chordModels.keepOnly(existing)
	o.players.keepOnly(existing)
	o.conductors.keepOnly(existing)

	problems := []error{outdated}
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
	if err := o.settleLiveAccess(recorders); err != nil {
		problems = append(problems, err)
	}
	sound, err := o.settleTunerAccess(recorders, c)
	if err != nil {
		problems = append(problems, err)
	}
	mutes, err := o.settleMuteAccess(recorders, c)
	if err != nil {
		problems = append(problems, err)
	}
	for index := range recorders {
		if ctx.Err() != nil {
			break
		}
		each := &recorders[index]
		// The conductor comes before the listeners, because the one for the Sequencers needs
		// to know whether it runs.
		if err := errors.Join(o.settleScreen(each), o.settlePlayback(each, c, mutes), o.settleLive(each, c), tunerPod.settle(o, each, c, sound), chordsPod.settle(o, each, c, sound), o.settleClockAccess(each)); err != nil {
			problems = append(problems, fmt.Errorf("the Recorder %s/%s: %w", each.Metadata.Namespace, each.Metadata.Name, err))
		}
	}
	if err := o.settleSongs(c); err != nil {
		problems = append(problems, err)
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
	if !r.Active() {
		return errors.Join(o.finish(r, c), o.noteTempo(r, c))
	}
	if o.overLimit(r) {
		if err := o.readAgain(r); err != nil {
			// The recorder keeps running, and the next pass tries again.
			return errors.Join(err, o.capture(r, c))
		}
		if !r.Active() || o.overLimit(r) {
			return errors.Join(o.finish(r, c), o.noteTempo(r, c))
		}
	}
	if err := o.capture(r, c); err != nil {
		return err
	}
	// The first sample can have arrived in this pass, and the operator's
	// own status write starts no other one.
	if o.overLimit(r) {
		o.wakeAt(time.Now())
	}
	// The second recorders and the tempo come last, so that no fault of them keeps
	// the session from a step.
	return errors.Join(o.captureSeconds(r, c), o.noteTempo(r, c))
}
