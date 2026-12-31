package main

// Which parts of an instrument have a row. A synthesizer in its Performance mode
// can have 16 parts, and most of them are silent. With so many, the screen has
// only the ones that something plays.

import (
	"slices"
	"time"

	"github.com/liken-sh/liken/recording-operator/recording"
)

const (
	// fewParts always have a row each.
	fewParts = 4

	// playedPart is how long a part keeps its row after its last note.
	playedPart = 5 * time.Minute
)

// playedParts has when somebody last played each MIDI channel of an instrument.
type playedParts map[string]map[int]time.Time

// mark says which parts nobody plays. The channel of a Sequencer has a row also
// while it is silent. While somebody has to repair the Sequencer, its channel has one only
// when a person plays it. The first part has one when nothing else does. While keep
// is true, no row goes away, because that would move the others under the hands of
// somebody who plays.
func (p playedParts) mark(drawn *picturedInstrument, synthesizer string, sequencers []sequencer, tempo recording.Tempo, keep bool, now time.Time) {
	played := p[drawn.Name]
	if played == nil {
		played = map[int]time.Time{}
		p[drawn.Name] = played
	}
	for _, channel := range drawn.Channels {
		if len(channel.Notes) > 0 {
			played[channel.Channel] = now
		}
	}
	for channel, last := range played {
		switch {
		case now.Sub(last) >= playedPart:
			delete(played, channel)
		case keep:
			played[channel] = now
		}
	}
	if len(drawn.Parts) <= fewParts {
		return
	}
	players := slices.DeleteFunc(slices.Clone(sequencers), func(s sequencer) bool { return !s.canPlay(synthesizer) })
	shows := len(players) > 0 // each has a row of its own
	for index := range drawn.Parts {
		part := &drawn.Parts[index]
		_, lately := played[part.Channel]
		sequenced := slices.ContainsFunc(players, func(s sequencer) bool {
			return s.Spec.Plays.Channel == part.Channel && s.holdsChannel(tempo)
		})
		part.Idle = !lately && !sequenced
		shows = shows || !part.Idle
	}
	drawn.Parts[0].Idle = drawn.Parts[0].Idle && shows
}
