package main

// Which sounds in the room are a Sequencer's. Drums that play on a synthesizer come
// back to the mixer like a person's.
//
// Only what is certain is a Sequencer's. In every doubt a sound is a person's, because a
// take or a recording that ends while somebody plays is worse than one that goes on for
// nobody. Only the clock's own stop has another rule (tracksForNobody). It is certain when
// all of this is known:
//
//  1. A Sequencer that is ready and not muted plays the instrument, and names it. One
//     with a selector can play any.
//  2. Its MidiClock runs. The conductor says it for the clock of the room, and the
//     MidiClock for every other one.
//  3. Nobody plays the keys of the instrument. That takes spec.live.notes, and a
//     listener that hears every keyboard of it. The listener hears no keys of the
//     instrument itself. They come on its port out, and drums on a sound module with
//     such a cable would never be certain.

import (
	"context"
	"fmt"
	"slices"
	"time"

	"github.com/liken-sh/liken/kubernetes/conditions"
	"github.com/liken-sh/liken/kubernetes/informer"
	"github.com/liken-sh/liken/studio-operator/studio"
)

const (
	// drumsRing is how long the last notes of the Sequencers sound after the clock of
	// the room.
	drumsRing = 5 * time.Second

	// keyRings is how long after a key that moved a synthesizer can have the sound of
	// a person.
	keyRings = 10 * time.Second
)

// isBySequencer reports whether the sound of a track is certainly a Sequencer's.
func (c clockFacts) isBySequencer(track string) bool { return slices.Contains(c.bySequencers, track) }

// tracksOfSequencers returns the tracks whose sound is certainly a Sequencer's. A track
// that also has another instrument isn't one.
func (c *control) tracksOfSequencers(wanted string, heard conductorHearing, now time.Time) []string {
	from := c.wired()
	if from == nil {
		return nil
	}
	current, err := from.CurrentInstruments()
	if err != nil {
		return nil
	}
	if heard.goes() && heard.lostAt.IsZero() {
		c.clock.wentAt = now
	}
	ours := heard.lostAt.IsZero() && (heard.goes() || heard.state == clockStopped && now.Sub(c.clock.wentAt) < drumsRing)
	var certain, doubtful []string
	for _, each := range current {
		plays := func(s sequencer) bool {
			ready, _ := conditions.Find(s.Status.Conditions, conditionReady)
			return each.Synthesizer != "" && s.Spec.Plays.Synthesizer == each.Synthesizer && !s.Spec.Muted && ready.Status == conditions.True &&
				(s.Spec.Clock == wanted && ours || c.clock.others.runs(s.Spec.Clock))
		}
		if slices.ContainsFunc(c.clock.all, plays) && c.isUntouched(each.Name, now) {
			certain = append(certain, returnsOf(each)...)
		} else {
			doubtful = append(doubtful, returnsOf(each)...)
		}
	}
	return slices.DeleteFunc(certain, func(track string) bool { return slices.Contains(doubtful, track) })
}

// tracksForNobody returns the tracks whose sound doesn't keep the clock going, which stops
// by itself after 30 minutes without a person. Here the rule is the other way round than
// for a take or a recording: besides the certain ones, the drums of the clock count as
// nobody, even if somebody can be playing the same synthesizer. A clock that stops too
// early loses nothing, and forgotten drums would play all night. A key that moves starts
// the 30 minutes again anyway.
func (c *control) tracksForNobody(f clockFacts) []string {
	drums := slices.Clone(f.bySequencers)
	from := c.wired()
	if from == nil {
		return drums
	}
	current, err := from.CurrentInstruments()
	if err != nil {
		return drums
	}
	for _, each := range current {
		if slices.ContainsFunc(f.sequencers, func(s sequencer) bool { return !s.Spec.Muted && s.canPlay(each.Synthesizer) }) {
			drums = append(drums, returnsOf(each)...)
		}
	}
	return drums
}

// synthesizerSounds returns what the Studio says about its Synthesizers.
func (c *control) synthesizerSounds() []synthesizerSound {
	from := c.wired()
	if from == nil {
		return nil
	}
	current, err := from.CurrentInstruments()
	if err != nil {
		return nil
	}
	var sounds []synthesizerSound
	for _, each := range current {
		sounds = append(sounds, synthesizerSound{each.Synthesizer, returnsOf(each)})
	}
	return sounds
}

func returnsOf(i studio.InstrumentStatus) []string {
	var names []string
	for _, channel := range i.Returns {
		names = append(names, channel.Channel)
	}
	return names
}

// isUntouched reports whether it's known that nobody plays the keys of an instrument.
func (c *control) isUntouched(instrument string, now time.Time) bool {
	at := slices.IndexFunc(c.view.instruments, func(i viewedInstrument) bool { return i.name == instrument })
	if c.notes == nil || !c.view.shows.Notes || at < 0 {
		return false
	}
	untouched := false
	c.notes.read(func(book *notebook) { untouched = book.isUntouched(c.view.instruments[at].requests, now) })
	return untouched
}

// clocksWatch has the MidiClocks of the cluster, for Sequencers that don't follow the
// clock of the room. The access comes with spec.live.
type clocksWatch struct {
	watch  *informer.Collection
	stop   context.CancelFunc
	access *lateAccess
}

func (w *clocksWatch) look(ctx context.Context, c *control, wanted bool) {
	switch {
	case wanted && w.watch == nil:
		ctx, cancel := context.WithCancel(ctx)
		w.stop, w.access = cancel, &lateAccess{}
		w.watch = informer.Start(ctx, c.watcher, informer.Source{Resource: midiClocksResource},
			w.access.options(informer.Options{Handler: markHandler(c.signal, midiClockMark), Synced: c.signal, Recovered: c.signal, UnreadyOnWatchError: true}))
	case !wanted && w.watch != nil:
		w.stop()
		ended := w.watch
		c.live.Go(func() { <-ended.Done() })
		*w = clocksWatch{}
	}
	if w.watch == nil {
		return
	}
	if refused, isNew := w.access.refusal(w.watch); isNew {
		c.log(fmt.Sprintf("the page takes the Sequencers on another MidiClock for a person who plays, because the pod may not read the MidiClocks: %v. It sees the access within %s", refused, accessWithin))
	}
}

// runs reports whether it's known that a MidiClock runs.
func (w *clocksWatch) runs(name string) bool {
	if w.watch == nil || seenOf(w.watch) != kindThere {
		return false
	}
	return slices.ContainsFunc(informer.CachedList[midiClock](w.watch.View()), func(m midiClock) bool {
		ready, _ := conditions.Find(m.Status.Conditions, conditionReady)
		return m.Metadata.Name == name && m.Status.Running && ready.Status == conditions.True
	})
}

// done stops the watch and returns when it has ended.
func (w *clocksWatch) done() {
	if w.watch != nil {
		w.stop()
		<-w.watch.Done()
	}
}
