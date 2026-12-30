package main

// The part of control's loop that is about the clock of the room. It watches the
// Sequencers of the namespace, and listens to the conductor for the bar.
//
// The watch is apart from the ones that the space bar needs, so reachable in
// control.go doesn't depend on it. Without it only the rows of the Sequencers are
// missing, for example in a cluster without midi-operator.

import (
	"context"
	"net/http"
	"slices"
	"sync"
	"time"

	apierrors "k8s.io/apimachinery/pkg/api/errors"

	"github.com/liken-sh/liken/kubernetes/conditions"
	"github.com/liken-sh/liken/kubernetes/informer"
	"github.com/liken-sh/liken/recording-operator/recording"
	"github.com/liken-sh/liken/studio-operator/studio"
)

// clockSilence is how long the conductor can say nothing before control connects
// again. It repeats its line every 10 seconds.
const clockSilence = 25 * time.Second

// clockKit is what the page needs for the clock while the Recorder has one.
type clockKit struct {
	watch *informer.Collection
	stop  context.CancelFunc
	// all has the Sequencers as the watch showed them last.
	all  []sequencer
	kind kindSeen
	feed *conductorFeed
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
		k.stop, k.kind = cancel, kindUnknown
		k.watch = informer.Start(ctx, c.watcher, informer.Source{Resource: sequencersResource, Namespace: c.namespace},
			informer.Options{Handler: anyChange(c.signal), Synced: c.signal, Recovered: c.signal, Absent: apierrors.IsNotFound, UnreadyOnWatchError: true})
	case wanted == nil && k.watch != nil:
		k.stop()
		ended := k.watch
		c.live.Go(func() { <-ended.Done() })
		k.watch, k.all, k.kind = nil, nil, ""
	}
	if wanted == nil {
		address = ""
	}
	if k.watch != nil {
		// What the watch showed last stays while it is behind.
		if kind := seenOf(k.watch); kind != kindUnknown {
			k.kind, k.all = kind, informer.CachedList[sequencer](k.watch.View())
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

// done stops the watch and returns when it has ended.
func (k *clockKit) done() {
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
	f.ready, _ = conditions.Find(r.Status.Conditions, clockCondition)
	if c.clock.feed != nil {
		f.conductor = c.clock.feed.take()
	}
	f.sequencers = followersOf(wanted.Name, c.namespace, c.clock.all)
	for index := range f.sequencers {
		s := &f.sequencers[index]
		s.Spec = withKeys(c.specs, sequencerPath(c.namespace, s.Metadata.Name), s.Metadata.UID, s.Spec)
	}
	// The ones on another clock sound too, and are no person.
	f.sounds = c.personSounds(c.clock.all, now)
	return f
}

// personSounds reports whether an input is loud that no Sequencer can make loud.
// While nobody knows the levels, a person can be playing.
func (c *control) personSounds(sequencers []sequencer, now time.Time) bool {
	played := c.playedBySequencers(sequencers)
	known := false
	loud := func(name string, peak float64) bool {
		known = true
		return peak >= somebodyThere && !slices.Contains(played, name)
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

// playedBySequencers returns the channels of the instruments that they play. One
// with a selector can play any of them.
func (c *control) playedBySequencers(sequencers []sequencer) []string {
	from := c.wired()
	if from == nil {
		return nil
	}
	current, err := from.CurrentInstruments()
	if err != nil {
		return nil
	}
	var channels []string
	for _, each := range current {
		if slices.ContainsFunc(sequencers, func(s sequencer) bool { return s.canPlay(each.Synthesizer) }) {
			channels = append(channels, returnsOf(each)...)
		}
	}
	return channels
}

func returnsOf(i studio.InstrumentStatus) []string {
	var names []string
	for _, channel := range i.Returns {
		names = append(names, channel.Channel)
	}
	return names
}

// writeClock and writeSequencer hand a change to the writer. The screen can be out
// of date while the API server is away, so a key then does nothing but say so.
func (c *control) writeClock(do writeClock, now time.Time) {
	if !c.reachable || c.seen.recorder == nil {
		c.pages.clockUnwritten(c.facts(now), noAnswer)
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
	lost := func() { tell(func(h *conductorHearing) { *h = conductorHearing{} }) }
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
