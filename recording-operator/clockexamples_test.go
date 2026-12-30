package main

// The examples of the live view with a clock (screen/testdata/page-main-clock-*).

import (
	"strings"
	"testing"
	"time"

	"github.com/liken-sh/liken/kubernetes/conditions"
	"github.com/liken-sh/liken/recording-operator/recording"
	"github.com/liken-sh/liken/studio-operator/studio"
)

// withSoundModule is a room whose click and drums play a synthesizer.
func withSoundModule(e *evening) *evening {
	pair := deskInputs()[2]
	pair.name = "sound-module"
	pair.tracks[0].name, pair.tracks[0].number, pair.tracks[0].input = "sound-left", 13, "13"
	pair.tracks[1].name, pair.tracks[1].number, pair.tracks[1].input = "sound-right", 14, "14"
	e.f.inputs = append(e.f.inputs, pair)
	e.f.clock.returns = []synthesizerSound{{"sound-module", pair.names()}}
	return e.reopened()
}

// aWholeBand is a room with a kit of three microphones, a phone, pads, and a sound module
// on which three Sequencers and a person play. The click and the keyboard are muted.
func aWholeBand(t *testing.T) *evening {
	e := withPhoneMuted(t, false)
	e.withKeyboard()
	base := withBass(t)
	e.f.recorder.Spec.Clock, e.f.clock = base.f.recorder.Spec.Clock, base.f.clock
	padded(e.f.recorder)
	row := func(name string, muted bool, channels ...studio.Channel) inputRow {
		made := inputRow{name: name}
		for _, each := range channels {
			made.tracks = append(made.tracks, inputTrack{name: each.Name, number: each.Number, mixer: "desk", input: inputKeyOf(each.Number), muted: new(muted), tap: studio.Capture{Tap: "PRE"}})
		}
		return made
	}
	phone := row("phone", false, studio.Channel{Name: "phone-left", Number: 17}, studio.Channel{Name: "phone-right", Number: 18})
	phone.backing, phone.split = true, true
	module := row("sound-module", false, studio.Channel{Name: "sound-left", Number: 7}, studio.Channel{Name: "sound-right", Number: 8})
	e.f.inputs = []inputRow{
		row("guitar", false, studio.Channel{Name: "guitar", Number: 1}),
		row("keyboard", true, studio.Channel{Name: "keyboard", Number: 2}),
		row("vocal", false, studio.Channel{Name: "vocal", Number: 9}),
		row("drum-kit", false, studio.Channel{Name: "center", Number: 10}, studio.Channel{Name: "left", Number: 11}, studio.Channel{Name: "kick", Number: 12}),
		phone, module,
	}
	e.f.clock.returns = []synthesizerSound{{"sound-module", module.names()}}
	bass, click, drums := e.f.clock.sequencers[0], e.f.clock.sequencers[1], e.f.clock.sequencers[2]
	bass.Spec.Pattern, drums.Spec.Pattern = "medium-swing", "medium-swing"
	click.Spec.Plays.Channel, click.Spec.Muted = 16, true
	e.f.clock.sequencers = []sequencer{drums, bass, click}
	return e.reopened()
}

// aBandWithALoop is that room with a chord loop. The clock stands.
func aBandWithALoop(t *testing.T, bars ...string) *evening {
	e := aWholeBand(t)
	if len(bars) > 0 {
		e.f.clock.wanted.Loop = &recording.Loop{Bars: bars}
	}
	return e
}

// playsBars starts the clock at 100, and goes to the third beat of a bar.
func (e *evening) playsBars(bar int) {
	e.key("j")
	e.wait(300*time.Millisecond + time.Duration(bar)*2400*time.Millisecond + 1250*time.Millisecond)
}

func (e *evening) unready(name, reason, message string) {
	for index := range e.f.clock.sequencers {
		if s := &e.f.clock.sequencers[index]; s.Metadata.Name == name {
			s.Status.Conditions = []conditions.Condition{{Type: "Ready", Status: conditions.False, Reason: reason, Message: message}}
		}
	}
}

func clockExamples() map[string]func(t *testing.T) *evening {
	return map[string]func(t *testing.T) *evening{
		"main-clock-ready":      withClock,
		"main-clock-band-ready": aWholeBand,
		"main-clock-band-count-in": func(t *testing.T) *evening {
			e := aWholeBand(t)
			e.key("j")
			e.wait(1700 * time.Millisecond)
			return e
		},
		"main-clock-band": func(t *testing.T) *evening {
			e := aWholeBand(t)
			e.key("j")
			e.wait(300*time.Millisecond + 7*2400*time.Millisecond)
			return e
		},
		"main-clock-starting": func(t *testing.T) *evening {
			e := withClock(t)
			e.key("j")
			return e
		},
		"main-clock-count-in": func(t *testing.T) *evening {
			e := withClock(t)
			e.key("j")
			e.wait(1700 * time.Millisecond)
			return e
		},
		"main-clock-running": func(t *testing.T) *evening {
			e := jamming(t)
			e.key("5")
			return e
		},
		"main-clock-last-bar": func(t *testing.T) *evening {
			e := jamming(t)
			e.key("j")
			e.wait(100 * time.Millisecond)
			return e
		},
		"main-clock-without-a-bar": func(t *testing.T) *evening {
			e := jamming(t)
			e.deafConductor = true
			e.f.clock.status = &recording.ClockStatus{Running: true, Tempo: e.f.clock.tempo(), StartAt: e.p.clock.run}
			e.f.clock.conductor = conductorHearing{}
			return e
		},
		"main-clock-recording": func(t *testing.T) *evening {
			e := withSoundModule(jamming(t))
			e.key("down", "down", "down", "down", "down", "down", "r", "]")
			e.f.room = savedRoom{state: stateRecording, shown: &recording.Recording{}}
			e.wait(4 * time.Second)
			return e
		},
		"main-clock-parts": func(t *testing.T) *evening { return withSoundModule(jamming(t)) },
		"main-clock-not-ready": func(t *testing.T) *evening {
			e := withClock(t)
			e.f.clock.wanted.Beats, e.f.clock.wanted.Unit = 3, 4
			e.f.clock.sequencers = append(e.f.clock.sequencers, readySequencer("piano", 1, nil))
			e.unready("click", "Starting", "The pod starts")
			e.unready("drums", "MeterNotPlayed", "It plays 4/4 only")
			e.unready("piano", "SynthesizerNotFound", "There is no Synthesizer sound-module")
			return e
		},
		"main-clock-cant-start": func(t *testing.T) *evening {
			e := withClock(t)
			e.f.clock.ready = conditions.Condition{Type: clockCondition, Status: conditions.False, Reason: "PlaybackNotReady", Message: "Nothing gives the clock its speed. The Studio practice-room says: rack has no Sink"}
			e.key("j")
			return e
		},
		"main-clock-help": func(t *testing.T) *evening {
			e := jamming(t)
			e.key("/")
			return e
		},
		"main-clock-bass-help": func(t *testing.T) *evening {
			e := withBass(t)
			e.f.clock.sequencers[0].Status.Patterns = drumPatterns()
			e.f.clock.wanted.BeatsPerMinute = 96
			e.key("j")
			e.wait(300*time.Millisecond + 5*2500*time.Millisecond + 700*time.Millisecond)
			e.key("/")
			return e
		},
		"main-clock-no-pattern": func(t *testing.T) *evening {
			e := jamming(t)
			e.key("r", "r", "r")
			e.wait(4 * time.Second)
			e.unready("drums", "MeterNotPlayed", "None of its patterns is in 2/4")
			return e
		},
		"main-clock-help-pads": func(t *testing.T) *evening {
			e := jamming(t)
			padded(e.f.recorder)
			e.key("/")
			return e
		},
		"main-clock-song": func(t *testing.T) *evening {
			e := withPhoneMuted(t, true)
			base := withClock(t)
			e.f.recorder.Spec.Clock, e.f.clock = base.f.recorder.Spec.Clock, base.f.clock
			e.key("j")
			e.wait(4 * time.Second)
			return e
		},
		"main-clock-loop-ready": func(t *testing.T) *evening {
			return aBandWithALoop(t, "Am", "F", "C G", "G")
		},
		"main-clock-loop": func(t *testing.T) *evening {
			e := aBandWithALoop(t, "Am", "F", "C G", "G")
			e.playsBars(6)
			return e
		},
		"main-clock-loop-8": func(t *testing.T) *evening {
			e := aBandWithALoop(t, "Am7", "D7", "Gmaj7", "Cmaj7", "F#m7b5", "B7", "Em", "Em E7")
			e.playsBars(4)
			return e
		},
		"main-clock-loop-32": func(t *testing.T) *evening {
			e := aBandWithALoop(t, strings.Split(strings.Repeat("Am|Am|F|G|C|G|F|E|", 4), "|")[:32]...)
			e.playsBars(8)
			return e
		},
		"main-clock-loop-off": func(t *testing.T) *evening {
			e := aBandWithALoop(t, "Am", "F", "C G", "G")
			e.playsBars(6)
			e.key("shift+l")
			return e
		},
		"main-clock-loop-typing": func(t *testing.T) *evening {
			e := aBandWithALoop(t, "Am", "F", "C G")
			e.key("left", "right", "f", "shift+3", "m")
			return e
		},
		"main-clock-loop-wrong": func(t *testing.T) *evening {
			e := aBandWithALoop(t, "Am", "F", "C G")
			e.key("left", "right", "a", "m", "x")
			return e
		},
		"main-clock-loop-taught-first": func(t *testing.T) *evening {
			e := aBandWithALoop(t)
			e.key("l")
			e.wait(1700 * time.Millisecond)
			return e
		},
		"main-clock-loop-taught": func(t *testing.T) *evening {
			e := aBandWithALoop(t)
			e.key("l")
			e.wait(2700 * time.Millisecond)
			for _, name := range []string{"Am", "Am", "F", "F", "C"} {
				e.holds(chordKeys[name]...)
				e.wait(1200 * time.Millisecond)
			}
			e.holds(chordKeys["G"]...)
			e.wait(300 * time.Millisecond)
			return e
		},
		"main-clock-loop-help": func(t *testing.T) *evening {
			e := aBandWithALoop(t, "Am", "F", "C G", "G")
			e.playsBars(6)
			e.key("/")
			return e
		},
		"main-clock-crowded": func(t *testing.T) *evening {
			e := jamming(t)
			for number := 1; number <= 12; number++ {
				name := []string{"kick", "snare", "tom-1", "tom-2", "tom-3", "ride", "room-1", "room-2", "piano", "organ", "acoustic", "talkback"}[number-1]
				e.f.inputs = append(e.f.inputs, inputRow{name: name, tracks: []inputTrack{{name: name, number: 18 + number, mixer: "desk", input: name, muted: new(false), tap: studio.Capture{Tap: "PRE"}}}})
			}
			return e.reopened()
		},
	}
}
