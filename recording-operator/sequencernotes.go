package main

// The notes of the Sequencers in the lines of the screen. They come from a listener of their
// own (sequencerlistener.go), and stay apart from the notes of the keyboards: a program that
// plays is no person who is there, and it plays on when the keyboard is unplugged.

import (
	"slices"

	"github.com/liken-sh/liken/recording-operator/recording"
)

// picturedSequencer is what a Sequencer plays, in a line of GET /screen. A Sequencer
// that isn't in the line can play all the same. Nobody hears it then.
type picturedSequencer struct {
	Name string `json:"name"`
	// Drums means that its channel plays a rhythm set.
	Drums bool `json:"drums,omitempty"`
	// Plays has no notes while the Sequencer rests, or is muted.
	Plays heardChannel `json:"plays"`
}

// sequencersHeard returns the listener that the screen follows.
func sequencersHeard(r *recording.Recorder) recording.SequencerListener {
	if r == nil || !r.Spec.Shows().Notes || r.Status.SequencerListener == nil {
		return recording.SequencerListener{}
	}
	return *r.Status.SequencerListener
}

// drawSequencers returns the ones that the listener hears now. A Sequencer plays one
// channel, and its row is about that one.
func (c *control) drawSequencers(sequencers []sequencer) []picturedSequencer {
	if c.sequenced == nil {
		return nil
	}
	ports := sequencerPorts(c.namespace, sequencersHeard(c.seen.recorder).Sequencers)
	var drawn []picturedSequencer
	for _, each := range sequencers {
		at := slices.IndexFunc(ports, func(p recording.Port) bool { return p.Name == each.Metadata.Name })
		if at < 0 {
			continue
		}
		from := []string{ports[at].Request}
		number := each.Spec.Plays.Channel
		held := picturedSequencer{Name: each.Metadata.Name, Drums: c.view.isRhythm(each), Plays: heardChannel{Channel: number, Notes: []heardNote{}, Controllers: map[string]int{}}}
		heard := false
		c.sequenced.read(func(book *notebook) {
			heard, _ = book.connected(from)
			// Also of a muted one, so that its notes don't come when the mute ends.
			for _, channel := range book.view(from) {
				if channel.Channel == number && !each.Spec.Muted {
					held.Plays = channel
				}
			}
		})
		if heard {
			drawn = append(drawn, held)
		}
	}
	return drawn
}

// isRhythm reports whether a Sequencer plays a part with a rhythm set.
func (v liveView) isRhythm(s sequencer) bool {
	return slices.ContainsFunc(v.instruments, func(i viewedInstrument) bool {
		return i.synthesizer != nil && i.synthesizer.Metadata.Name == s.Spec.Plays.Synthesizer &&
			slices.ContainsFunc(i.synthesizer.Status.Parts, func(p synthesizerPart) bool { return p.Channel == s.Spec.Plays.Channel && p.RhythmSet != nil })
	})
}
