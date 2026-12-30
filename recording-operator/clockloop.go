package main

// The chord loop on its way from the Recorder to the conductor. The conductor knows
// no names, so follow-clock turns each chord into the numbers that a Sequencer gets.

import (
	"fmt"
	"strings"

	"github.com/liken-sh/liken/midi-operator/chord"
	"github.com/liken-sh/liken/recording-operator/recording"
)

type loopRun struct {
	Run string `json:"run"`
	Bar int    `json:"bar"`
}

type loopLearn struct {
	loopRun
	Length int          `json:"length"`
	Heard  []loopChords `json:"heard,omitempty"`
}

// loopChords are the chords of one bar. Each has its root, its bass, its third, its
// fifth, and its seventh, as the message to the Sequencers does. Words would make the
// longest loop longer than a line can be.
type loopChords [][5]int

// loopCommand returns what the conductor has to know about a loop. Without bars and
// without learn, there is none. The API server
// refuses a name that this can't read, so an error is about an object from an older
// or a newer schema.
func loopCommand(clock *recording.Clock) (conductorCommand, error) {
	none := conductorCommand{Do: "loop"}
	if clock == nil || clock.Loop == nil {
		return none, nil
	}
	loop := clock.Loop
	bars, err := chordsOf("bars", loop.Bars)
	if err != nil {
		return none, err
	}
	if loop.Off {
		// Somebody can teach a new loop while the old one is off.
		bars = nil
	}
	command := conductorCommand{Do: "loop", Bars: bars}
	if loop.Begins != nil && len(bars) > 0 {
		command.Begins = &loopRun{loop.Begins.StartAt, loop.Begins.Bar}
	}
	if loop.Learn != nil {
		heard, err := chordsOf("learn.heard", loop.Learn.Heard)
		if err != nil {
			return none, err
		}
		command.Learn = &loopLearn{loopRun{loop.Learn.StartAt, loop.Learn.Bar}, loop.Learn.Length, heard}
	}
	return command, nil
}

func chordsOf(field string, bars []string) ([]loopChords, error) {
	var all []loopChords
	for i, bar := range bars {
		chords := loopChords{} // An empty bar is [] for the conductor, and not null.
		for _, name := range strings.Fields(bar) {
			c, err := chord.Read(name)
			if err != nil {
				return nil, fmt.Errorf("reading spec.clock.loop.%s[%d]: %w", field, i, err)
			}
			chords = append(chords, [5]int{c.Root, c.Bass, c.Third, c.Fifth, c.Seventh})
		}
		all = append(all, chords)
	}
	return all, nil
}
