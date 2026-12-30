package main

// The examples of the main page with a clock (screen/testdata/page-main-clock-*).

import (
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
	return e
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
		"main-clock-ready": withClock,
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
		"main-clock-crowded": func(t *testing.T) *evening {
			e := jamming(t)
			for number := 1; number <= 12; number++ {
				name := []string{"kick", "snare", "tom-1", "tom-2", "tom-3", "ride", "room-1", "room-2", "piano", "organ", "acoustic", "talkback"}[number-1]
				e.f.inputs = append(e.f.inputs, inputRow{name: name, tracks: []inputTrack{{name: name, number: 18 + number, mixer: "desk", input: name, muted: new(false), tap: studio.Capture{Tap: "PRE"}}}})
			}
			return e
		},
	}
}
