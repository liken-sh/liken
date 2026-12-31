package main

import (
	"fmt"
	"testing"
	"time"

	"github.com/liken-sh/liken/kubernetes/conditions"
	"github.com/liken-sh/liken/recording-operator/recording"
	"github.com/liken-sh/liken/studio-operator/studio"
)

// sixteenParts is an instrument with a part on each MIDI channel, on which
// somebody plays some channels now.
func sixteenParts(playing ...int) picturedInstrument {
	i := picturedInstrument{Name: "sound-module"}
	for number := 1; number <= 16; number++ {
		i.Parts = append(i.Parts, picturedPart{Number: number, Channel: number})
	}
	for _, channel := range playing {
		i.Channels = append(i.Channels, heardChannel{Channel: channel, Notes: []heardNote{{number: 60}}})
	}
	return i
}

var waltz = recording.Tempo{BeatsPerMinute: 120, Beats: 3, Unit: 4}

func shownParts(i picturedInstrument) string {
	var numbers []int
	for _, part := range i.Parts {
		if !part.Idle {
			numbers = append(numbers, part.Number)
		}
	}
	return fmt.Sprint(numbers)
}

func TestOnlyThePartsThatSomethingPlaysHaveARow(t *testing.T) {
	t.Parallel()
	start := time.Date(2026, 12, 21, 20, 0, 0, 0, time.UTC)
	drums := []sequencer{readySequencer("drums", 10, nil)}
	elsewhere := []sequencer{readySequencer("drums", 10, nil)}
	elsewhere[0].Spec.Plays.Synthesizer = "another"
	selected := []sequencer{readySequencer("drums", 9, nil)}
	selected[0].Spec.Plays.Synthesizer, selected[0].Spec.Plays.Selector = "", "true"
	broken := []sequencer{readySequencer("bass", 2, drumPatterns())}
	broken[0].Spec.Pattern = "straight-eighths"
	broken[0].Status.Conditions = []conditions.Condition{{Type: "Ready", Status: conditions.False, Reason: "MeterNotPlayed"}}
	starting := []sequencer{readySequencer("bass", 2, nil)}
	starting[0].Status.Conditions[0] = conditions.Condition{Type: "Ready", Status: conditions.False, Reason: "Starting"}
	for name, c := range map[string]struct {
		played     []int
		after      time.Duration
		sequencers []sequencer
		keep       bool
		want       string
	}{
		"nothing plays":              {nil, 0, nil, false, "[1]"},
		"a keyboard":                 {[]int{3, 5}, 0, nil, false, "[3 5]"},
		"a keyboard, a while ago":    {[]int{3}, 4 * time.Minute, nil, false, "[3]"},
		"a keyboard, long ago":       {[]int{3}, 6 * time.Minute, nil, false, "[1]"},
		"the same in a session":      {[]int{3}, 6 * time.Minute, nil, true, "[3]"},
		"a Sequencer":                {nil, 0, drums, false, "[10]"},
		"a Sequencer and a keyboard": {[]int{1}, 0, drums, false, "[1 10]"},
		"a Sequencer elsewhere":      {nil, 0, elsewhere, false, "[1]"},
		"a Sequencer by a selector":  {nil, 0, selected, false, "[9]"},
		// Its channel is free for a person. Its own row says why it doesn't play, so the part
		// needs none until somebody plays it.
		"a Sequencer in another meter": {nil, 0, broken, true, "[]"},
		"a person in place of it":      {[]int{2}, 0, broken, true, "[2]"},
		"it and one that plays":        {nil, 0, append(drums, broken...), true, "[10]"},
		"a Sequencer that only starts": {nil, 0, starting, true, "[2]"},
	} {
		t.Run(name, func(t *testing.T) {
			parts := playedParts{}
			first := sixteenParts(c.played...)
			parts.mark(&first, "sound-module", c.sequencers, waltz, c.keep, start)
			for at := time.Second; at < c.after; at += time.Second {
				between := sixteenParts()
				parts.mark(&between, "sound-module", c.sequencers, waltz, c.keep, start.Add(at))
			}
			last := sixteenParts()
			parts.mark(&last, "sound-module", c.sequencers, waltz, c.keep, start.Add(c.after))
			if got := shownParts(last); got != c.want {
				t.Errorf("the parts with a row are %s, want %s", got, c.want)
			}
		})
	}
}

func TestAnInstrumentWithFewPartsShowsThemAll(t *testing.T) {
	t.Parallel()
	few := sixteenParts(3)
	few.Parts = few.Parts[:4]
	playedParts{}.mark(&few, "sound-module", nil, waltz, false, time.Now())
	if got := shownParts(few); got != "[1 2 3 4]" {
		t.Errorf("the parts with a row are %s", got)
	}
}

// Drums on a clock of their own sound too, and a program that only listens plays
// nothing.
func TestTheSequencersThatPlayAPart(t *testing.T) {
	t.Parallel()
	for name, c := range map[string]struct {
		change func(*sequencer)
		want   string
	}{
		"on another clock":    {func(s *sequencer) { s.Spec.Clock = "another" }, "[10]"},
		"by a selector":       {func(s *sequencer) { s.Spec.Plays.Synthesizer, s.Spec.Plays.Selector = "", "true" }, "[10]"},
		"another synthesizer": {func(s *sequencer) { s.Spec.Plays.Synthesizer = "organ" }, "[1]"},
		"without plays":       {func(s *sequencer) { s.Spec.Plays.Synthesizer = "" }, "[1]"},
	} {
		t.Run(name, func(t *testing.T) {
			drums, i := readySequencer("drums", 10, nil), sixteenParts()
			c.change(&drums)
			playedParts{}.mark(&i, "sound-module", []sequencer{drums}, waltz, false, time.Now())
			if got := shownParts(i); got != c.want {
				t.Errorf("the parts with a row are %s, want %s", got, c.want)
			}
		})
	}
}

// A clock that nobody plays to stops after a while.
func TestWhoMakesASound(t *testing.T) {
	t.Parallel()
	for name, c := range map[string]struct {
		by   []string
		want bool
	}{
		"certainly the drums":  {[]string{"overhead-left"}, false},
		"perhaps the drums":    {nil, true},
		"the drums of another": {[]string{"vocal"}, true},
	} {
		t.Run(name, func(t *testing.T) {
			now := time.Now()
			control := &control{newLevels: []heardLevel{{"overhead-left", -12}, {"vocal", -70}}, newLevelsAt: now}
			if got := control.personSounds(c.by, now); got != c.want {
				t.Errorf("a person plays: %v, want %v", got, c.want)
			}
		})
	}
}

// Forgotten drums must not play all night, also when nobody can know whether it's only them.
func TestWhoKeepsTheClockGoing(t *testing.T) {
	t.Parallel()
	withNotes := func(r *recording.Recorder) { r.Spec.Live = &recording.Live{Notes: true} }
	for name, c := range map[string]struct {
		drums  func(*sequencer)
		room   func(*recording.Recorder)
		person bool
	}{
		"the drums":                             {nil, nil, false},
		"drums with a selector":                 {func(s *sequencer) { s.Spec.Plays.Synthesizer, s.Spec.Plays.Selector = "", "true" }, nil, false},
		"muted drums":                           {func(s *sequencer) { s.Spec.Muted = true }, nil, true},
		"drums on another clock":                {func(s *sequencer) { s.Spec.Clock = "another" }, nil, true},
		"drums on another synthesizer":          {func(s *sequencer) { s.Spec.Plays.Synthesizer = "organ" }, nil, true},
		"live notes, and nobody hears the keys": {nil, withNotes, false},
		"live notes, and drums with a selector": {func(s *sequencer) { s.Spec.Plays.Synthesizer, s.Spec.Plays.Selector = "", "true" }, withNotes, false},
	} {
		t.Run(name, func(t *testing.T) {
			now := time.Now()
			drums, room, r := readySequencer("drums", 10, nil), practiceRoom(withSynth), practice(withRoomClock)
			room.Metadata.Generation = 1
			drums.Metadata.Namespace, drums.Spec.Plays.Synthesizer = namespace, "jv-2080"
			if c.drums != nil {
				c.drums(&drums)
			}
			if c.room != nil {
				c.room(&r)
			}
			control := &control{namespace: namespace, recorder: recorderName, newLevels: []heardLevel{{"overhead-left", -12}}, newLevelsAt: now}
			control.seen.recorder, control.held.studios, control.clock.all = &r, []studio.Studio{room}, []sequencer{drums}
			facts := control.clockNow(now)
			if facts.sounds != c.person {
				t.Errorf("a person plays: %v, want %v", facts.sounds, c.person)
			}
			if facts.isBySequencer("overhead-left") {
				t.Error("a recording or a take would take the sound for the drums")
			}
		})
	}
}
