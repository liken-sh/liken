package main

// The part of control's loop that is about the live view. It adds the
// levels of the mixer, the notes, and the instruments to a picture, and says
// what of it lights a dark screen.

import (
	"context"
	"reflect"
	"slices"
	"time"

	apierrors "k8s.io/apimachinery/pkg/api/errors"
	"k8s.io/apimachinery/pkg/runtime/schema"
	"k8s.io/client-go/dynamic"

	"github.com/liken-sh/liken/kubernetes/informer"
	"github.com/liken-sh/liken/recording-operator/recording"
	"github.com/liken-sh/liken/studio-operator/studio"
)

const (
	// A signal counts as sound from soundStarts on, and until it falls below
	// soundEnds. The preamplifiers of a mixer and the synthesizers behind
	// them have noise at about -70 to -85 dBFS, and somebody who speaks next
	// to an open microphone gets about -40. The space between the two keeps
	// one slow fade from counting many times. Both are in dBFS. They were
	// chosen from these typical figures, and not measured in a studio.
	soundStarts = -45.0
	soundEnds   = -55.0
)

// mixerLevels has the levels of one mixer since the last line.
type mixerLevels struct {
	loudness
	at time.Time
}

func (m *mixerLevels) current(now time.Time) bool {
	return m != nil && len(m.peaks) > 0 && now.Sub(m.at) <= levelsContact
}

// liveWatches are the watches that only the live view needs. No press waits
// for them, and the account of the pod has the permission only while the
// Recorder asks for something live.
type liveWatches struct {
	mixers, synthesizers *informer.Collection
	mixerCopies          watchCopies[studio.Mixer]
	synthesizerCopies    watchCopies[synthesizer]
	stop                 context.CancelFunc
}

func (w *liveWatches) done() {
	<-w.mixers.Done()
	<-w.synthesizers.Done()
}

// lookLive starts and stops what the live view needs.
func (c *control) lookLive(ctx context.Context) {
	shows := recording.Live{}
	if c.seen.recorder != nil {
		shows = c.seen.recorder.Spec.Shows()
	}
	switch wanted := shows != (recording.Live{}); {
	case wanted && c.watches == nil:
		c.watches = startLiveWatches(ctx, c.watcher, c.signal)
	case !wanted && c.watches != nil:
		c.watches.stop()
		c.live.Go(c.watches.done)
		c.watches = nil
	}
	if c.watches == nil {
		c.view = liveView{}
	} else {
		c.view = seeLive(shows, c.wired(), c.watches.mixerCopies.list(c.watches.mixers.View()), c.watches.synthesizerCopies.list(c.watches.synthesizers.View()))
	}

	var addresses []string
	if !c.recorderMeasures(time.Now()) {
		addresses = c.view.addresses()
	}
	c.keepMeters(ctx, addresses, c.tell)

	address, wired := "", wirePads(c.seen.recorder, c.wired())
	if shows.Notes || wired != nil {
		address = c.seen.recorder.Status.ListenerAddress
	}
	c.notes = c.keepNotes(ctx, c.notes, address, wired, c.tell)
	c.sequenced = c.keepNotes(ctx, c.sequenced, sequencersHeard(c.seen.recorder).Address, nil, c.tellPlayed)
	c.hearLive()
}

// keepNotes returns the feed of a listener, which is a new one after a change of its
// address or of the pads, and nil without an address.
func (c *control) keepNotes(ctx context.Context, feed *noteFeed, address string, wired *padWiring, changed func()) *noteFeed {
	if feed != nil && (feed.address != address || !reflect.DeepEqual(feed.wired, wired)) {
		feed.stop()
		feed = nil
	}
	if feed == nil && address != "" {
		feed = startNotes(ctx, &c.live, c.transport, address, wired, c.began, c.keys.add, changed)
	}
	return feed
}

func startLiveWatches(ctx context.Context, watcher dynamic.Interface, signal func()) *liveWatches {
	ctx, cancel := context.WithCancel(ctx)
	follow := func(resource schema.GroupVersionResource) *informer.Collection {
		return informer.Start(ctx, watcher, informer.Source{Resource: resource},
			informer.Options{Handler: anyChange(signal), Synced: signal, Recovered: signal, Absent: apierrors.IsNotFound})
	}
	return &liveWatches{mixers: follow(mixersResource), synthesizers: follow(synthesizersResource), stop: cancel}
}

// wired returns the Studio of the Recorder, or nil.
func (c *control) wired() *studio.Studio {
	if c.seen.recorder == nil {
		return nil
	}
	at := slices.IndexFunc(c.held.studios, func(s studio.Studio) bool { return s.Metadata.Name == c.seen.recorder.Spec.Studio })
	if at < 0 {
		return nil
	}
	return &c.held.studios[at]
}

// recorderMeasures reports whether the recorder of a session sends levels.
// It measures what it saves, which is better than what the mixer says.
func (c *control) recorderMeasures(now time.Time) bool {
	return len(c.heard.peaks) > 0 && now.Sub(c.heard.peaksAt) <= levelsContact
}

// hearLive takes the levels of the mixers.
func (c *control) hearLive() {
	for address, feed := range c.meters {
		levels, at := feed.take()
		held := c.metered[address]
		held.add(levels)
		held.at = at
	}
}

// drawLive adds everything to a picture that isn't about the state of the
// session.
func (c *control) drawLive(p *picture, now time.Time) {
	p.Now = milliseconds(now.Sub(c.began))
	p.Live = c.view.shows != (recording.Live{})
	if p.Session != nil && c.seen.shown != nil {
		p.Session.Markers = len(c.seen.shown.Spec.Markers)
		if held, state := c.seen.shown.Status.Snapshot, c.heard.current(now); held != nil && state != nil {
			if left, known := state.room(len(held.Tracks)); known {
				// The seconds would change with each line.
				p.Session.FreeSeconds = new(int64(left.Truncate(time.Minute) / time.Second))
			}
		}
	}
	// A level during a session would say that audio is being saved, and the
	// mixer doesn't know that.
	if p.State == stateReady || p.State == stateStarting || p.State == stateStopping {
		for index := range p.Tracks {
			if peak, known := c.peakOf(p.Tracks[index].Name, now); known {
				p.Tracks[index].Peak = new(tenth(peak))
			}
		}
	}
	if !c.view.shows.Notes {
		return
	}
	known := c.facts(now)
	p.Sequencers = c.drawSequencers(known.clock.sequencers)
	keep := p.Session != nil || c.pages.clockGoes(known)
	for _, each := range c.view.instruments {
		var drawn picturedInstrument
		if c.notes == nil {
			drawn = each.draw(nil)
		} else {
			c.notes.read(func(book *notebook) { drawn = each.draw(book) })
		}
		drawn.Saving = savesNotes(c.seen.shown, c.heard.current(now), each)
		if each.synthesizer != nil {
			c.played.mark(&drawn, each.synthesizer.Metadata.Name, c.clock.all, known.clock.tempo(), keep, now)
		}
		p.Instruments = append(p.Instruments, drawn)
	}
}

// savesNotes reports whether the recorder of a session saves what somebody
// plays on an instrument. The listener hears a keyboard that the recorder
// doesn't have, such as one that was plugged in after the session started.
//
// The recorder reports only on the ports that it has. So every port that
// plays the instrument has to be one of them, also after an edit of the
// Studio.
func savesNotes(r *recording.Recording, heard *recorderState, i viewedInstrument) bool {
	if r == nil || r.Status.Snapshot == nil || heard == nil || !heard.Capturing || !heard.Notes[i.name].Capturing {
		return false
	}
	at := slices.IndexFunc(r.Status.Snapshot.Instruments, func(held recording.Instrument) bool { return held.Name == i.name })
	if at < 0 {
		return false
	}
	return !slices.ContainsFunc(i.devices, func(wanted device) bool {
		return !slices.ContainsFunc(r.Status.Snapshot.Instruments[at].Ports, func(p recording.Port) bool {
			return wanted == device{p.Class, p.Selector} && slices.Contains(r.Status.RecorderPorts, p.Request)
		})
	})
}

// peakOf returns the level of a channel from its mixer.
func (c *control) peakOf(channel string, now time.Time) (float64, bool) {
	input, wired := c.view.inputs[channel]
	if held := c.metered[input.address]; wired && held.current(now) && input.place < len(held.peaks) {
		return held.peaks[input.place], true
	}
	return 0, false
}

// sentLive starts the next line. The levels stay until others come, and
// the notes that ended are gone.
func (c *control) sentLive(now time.Time) {
	c.loud.shown = true
	for _, held := range c.metered {
		held.shown = true
	}
	if c.notes != nil {
		c.notes.read(func(book *notebook) {
			for _, each := range book.sent(now) {
				book.remember(each, now)
			}
		})
	}
	if c.sequenced != nil {
		// Nobody asks for these notes again.
		c.sequenced.read(func(book *notebook) { book.sent(now) })
	}
	if c.backing != nil {
		c.backing.shown()
	}
}

// activity is what somebody in the room does without the space bar.
type activity struct {
	// plays is about an instrument: a key that moved, sound on one of its
	// returns, or a note that the tuner heard for half a second.
	plays bool
	// sounds is about every other channel, and about a song that is split.
	sounds bool
}

// activity looks at everything that came since the last look. The sound of
// a wind chime or of a voice in the next room must not light the screen, so
// it only keeps a lit one on.
func (c *control) activity(now time.Time) activity {
	found := activity{sounds: c.backingSounds()}
	for channel := range c.view.inputs {
		peak, known := c.peakOf(channel, now)
		limit := soundStarts
		if c.sounding[channel] {
			limit = soundEnds
		}
		c.sounding[channel] = known && peak >= limit
		if !c.sounding[channel] {
			delete(c.sounding, channel)
			continue
		}
		if c.view.returns(channel) {
			found.plays = true
		} else {
			found.sounds = true
		}
	}
	// With pads alone, the other keys of their keyboard light nothing.
	if c.notes != nil && c.view.shows.Notes {
		c.notes.read(func(book *notebook) {
			if book.playedAt.After(c.playedAt) {
				c.playedAt, found.plays = book.playedAt, true
			}
		})
	}
	if c.tuner != nil {
		if at := c.tuner.take().playedAt; at.After(c.tunedAt) {
			c.tunedAt, found.plays = at, true
		}
	}
	return found
}
