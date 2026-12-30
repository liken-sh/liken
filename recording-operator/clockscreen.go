package main

// The part of control's loop that is about the clock of the room. It watches the
// Sequencers of the namespace, and listens to the conductor for the bar.
//
// The watch is apart from the ones that the space bar needs, so reachable in
// control.go doesn't depend on it. Without it only the rows of the Sequencers are
// missing, for example in a cluster without midi-operator.

import (
	"context"
	"fmt"
	"net/http"
	"slices"
	"sync"
	"time"

	"github.com/liken-sh/liken/kubernetes/conditions"
	"github.com/liken-sh/liken/kubernetes/informer"
	"github.com/liken-sh/liken/recording-operator/recording"
)

// clockSilence is how long the conductor can say nothing before control connects
// again. It repeats its line every 10 seconds.
const clockSilence = 25 * time.Second

// clockKit is what the page needs for the clock while the Recorder has one.
type clockKit struct {
	watch *informer.Collection
	stop  context.CancelFunc
	// access is for the Role that the operator gives the pod.
	access *lateAccess
	others clocksWatch
	// all has the Sequencers as the watch showed them last.
	all    []sequencer
	copies watchCopies[sequencer]
	kind   kindSeen
	feed   *conductorFeed
	// wentAt is when the clock last ran, and unwantedAt when somebody took its start
	// away.
	wentAt, unwantedAt time.Time
}

// lookClock starts and stops the watch and the connection.
func (c *control) lookClock(ctx context.Context) {
	var wanted *recording.Clock
	address := ""
	if c.seen.recorder != nil {
		wanted, address = c.seen.recorder.Spec.SendsClock(), c.seen.recorder.Status.ConductorAddress
	}
	k := &c.clock
	switch {
	case wanted != nil && k.watch == nil:
		ctx, cancel := context.WithCancel(ctx)
		k.stop, k.kind, k.access = cancel, kindUnknown, &lateAccess{}
		k.watch = informer.Start(ctx, c.watcher, informer.Source{Resource: sequencersResource, Namespace: c.namespace},
			k.access.options(informer.Options{Handler: anyChange(c.signal), Synced: c.signal, Recovered: c.signal, UnreadyOnWatchError: true}))
	case wanted == nil && k.watch != nil:
		k.stop()
		ended := k.watch
		c.live.Go(func() { <-ended.Done() })
		k.watch, k.all, k.kind = nil, nil, ""
	}
	if wanted == nil {
		address = ""
	}
	k.others.look(ctx, c, wanted != nil && c.seen.recorder.Spec.Shows().Notes)
	if k.watch != nil {
		// What the watch showed last stays while it is behind, and while the pod may not
		// read them.
		kind := seenOf(k.watch)
		refused, isNew := k.access.refusal(k.watch)
		if isNew {
			c.log(fmt.Sprintf("the page has no rows for the Sequencers, because the pod may not read them: %v. It sees the access within %s", refused, accessWithin))
		}
		if kind != kindUnknown && refused == nil {
			k.kind, k.all = kind, k.copies.list(k.watch.View())
		}
	}
	if k.feed != nil && k.feed.address != address {
		k.feed.stop()
		k.feed = nil
	}
	if k.feed == nil && address != "" {
		k.feed = startConductorFeed(ctx, &c.live, c.transport, address, c.tell)
	}

	now := time.Now()
	if r := c.seen.recorder; r != nil {
		c.specs.seen(recording.RecorderPath(c.namespace, c.recorder), r.Metadata.UID, r.Metadata.Generation, now)
	}
	for _, each := range k.all {
		c.specs.seen(sequencerPath(c.namespace, each.Metadata.Name), each.Metadata.UID, each.Metadata.Generation, now)
	}
}

// done stops the watches and returns when they have ended.
func (k *clockKit) done() {
	k.others.done()
	if k.watch != nil {
		k.stop()
		<-k.watch.Done()
	}
}

// clockNow collects what the page knows about the clock.
func (c *control) clockNow(now time.Time) clockFacts {
	r := c.seen.recorder
	if r == nil || r.Spec.SendsClock() == nil {
		return clockFacts{}
	}
	wanted := withKeys(c.specs, recording.RecorderPath(c.namespace, c.recorder), r.Metadata.UID, *r.Spec.Clock)
	f := clockFacts{wanted: &wanted, status: r.Status.Clock, kind: c.clock.kind, playedAt: c.playedAt}
	f.unwritten = c.specs[recording.RecorderPath(c.namespace, c.recorder)] != nil
	f.ready, _ = conditions.Find(r.Status.Conditions, clockCondition)
	if c.clock.feed != nil {
		f.conductor = c.clock.feed.take().at(now)
	}
	f.bySequencers = c.tracksOfSequencers(wanted.Name, f.conductor, now)
	switch {
	case wanted.StartAt != "":
		c.clock.unwantedAt = time.Time{}
	case c.clock.unwantedAt.IsZero():
		c.clock.unwantedAt = now
	}
	f.conductor = f.conductor.unwanted(c.clock.unwantedAt, now)
	f.sequencers = inOrder(followersOf(wanted.Name, c.namespace, c.clock.all), wanted.Sequencers)
	f.returns = c.synthesizerSounds()
	for index := range f.sequencers {
		s := &f.sequencers[index]
		s.Spec = withKeys(c.specs, sequencerPath(c.namespace, s.Metadata.Name), s.Metadata.UID, s.Spec)
	}
	f.sounds = c.personSounds(c.tracksForNobody(f), now)
	return f
}

// personSounds reports whether an input is loud that isn't one of the drums. While nobody
// knows the levels, a person can be playing.
func (c *control) personSounds(drums []string, now time.Time) bool {
	known := false
	loud := func(name string, peak float64) bool {
		known = true
		return peak >= somebodyThere && !slices.Contains(drums, name)
	}
	if now.Sub(c.newLevelsAt) <= levelsContact {
		if slices.ContainsFunc(c.newLevels, func(l heardLevel) bool { return loud(l.name, l.peak) }) {
			return true
		}
		return !known
	}
	for channel := range c.view.inputs {
		if peak, measured := c.peakOf(channel, now); measured && loud(channel, peak) {
			return true
		}
	}
	return !known
}

// writeClock and writeSequencer hand a change to the writer. The screen can be out
// of date while the API server is away, so a key then does nothing but say so.
func (c *control) writeClock(do writeClock, now time.Time) {
	if !c.reachable || c.seen.recorder == nil {
		c.pages.clockUnwritten(c.facts(now), noAnswer, do.Fields)
		return
	}
	c.specs.add(recording.RecorderPath(c.namespace, c.recorder), c.seen.recorder.Metadata.UID, "clock", do.Fields, now.Add(do.Quiet))
}

func (c *control) writeSequencer(do writeSequencer, now time.Time) {
	if !c.reachable {
		c.pages.complain(c.facts(now), noAnswer)
		return
	}
	c.specs.add(sequencerPath(c.namespace, do.Name), do.UID, "", do.Fields, now)
}

// conductorFeed follows the conductor at one address.
type conductorFeed struct {
	address string
	stop    context.CancelFunc

	mu    sync.Mutex
	heard conductorHearing
}

func startConductorFeed(ctx context.Context, running *sync.WaitGroup, transport http.RoundTripper, address string, changed func()) *conductorFeed {
	ctx, cancel := context.WithCancel(ctx)
	f := &conductorFeed{address: address, stop: cancel}
	tell := func(change func(*conductorHearing)) {
		f.mu.Lock()
		change(&f.heard)
		f.mu.Unlock()
		changed()
	}
	lost := func() { tell(func(h *conductorHearing) { h.lose(time.Now()) }) }
	stream := lineStream{program: "conductor", transport: transport, address: address, path: "/state", silence: clockSilence, ended: lost}
	running.Go(func() {
		keepFollowing(ctx, stream, func(line []byte) error {
			said, err := readClockLine(line)
			if err == nil {
				tell(func(h *conductorHearing) { h.hear(said, time.Now()) })
			}
			return err
		})
	})
	return f
}

func (f *conductorFeed) take() conductorHearing {
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.heard
}
