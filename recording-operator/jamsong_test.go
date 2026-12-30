package main

import (
	"testing"
	"time"

	"github.com/liken-sh/liken/recording-operator/recording"
)

// jamSession is a session of 10 minutes at 120 in 4/4, where a bar has 2 seconds.
// The clock's first bar in the files is at a second.
func jamSession(second float64, tempo recording.Tempo, more ...recording.TempoChange) recording.Recording {
	r := session("guitar", "bass")
	r.Spec.Clock = &recording.ClockOf{Recorder: "desk"}
	r.Status.SampleRate, r.Status.Frames = songRate, 600*songRate
	r.Status.Tempo = append([]recording.TempoChange{{Frame: int64(second * songRate), Tempo: tempo, StartAt: firstStart, Bar: 5, Beat: 1}}, more...)
	return r
}

// stoppedAt is that session when the clock stopped at a second of the files.
func stoppedAt(r recording.Recording, second int64) recording.Recording {
	r.Status.Tempo[len(r.Status.Tempo)-1].EndFrame = new(second * songRate)
	return r
}

// spanOf is a track with its first sound at the start of a second.
func spanOf(from, to int64) soundSpan { return soundSpan{from: from, to: to, heard: from} }

// openedJam opens a session whose guitar begins at a second, and its bass 10
// seconds later.
func openedJam(t *testing.T, held recording.Recording, first float64) *evening {
	t.Helper()
	e := newEvening(t)
	e.f.sessions = []recording.Recording{held}
	frame := int64(first * songRate)
	e.f.sounds = map[string]map[string]soundSpan{"session-uid": {"guitar": spanOf(frame, 300*songRate), "bass": spanOf(frame+10*songRate, 200*songRate)}}
	e.key("enter", "down", "enter")
	e.wait(time.Second)
	return e
}

func TestAJamOpensWithItsBars(t *testing.T) {
	t.Parallel()
	rock := meter(120, 4, 4)
	cases := []struct {
		name  string
		held  recording.Recording
		first float64
		// from is where the layers begin in the files, and at in the song, both in
		// seconds.
		from, at float64
		beats    int
	}{
		{"a sound in the middle of a bar", jamSession(1.5, rock), 6, 5.5, 0, 4},
		{"a sound on a bar line", jamSession(1.5, rock), 5.5, 5.5, 0, 4},
		{"a sound just before a bar line", jamSession(1.5, rock), 5.49, 3.5, 0, 4},
		{"a hit on a bar line that came a moment early", jamSession(1.5, rock), 5.499, 5.5, 0, 4},
		{"a sound long before the clock", jamSession(101.5, rock), 6, 5.5, 0, 4},
		{"the files begin in the bar of the first sound", jamSession(1.5, rock), 1, 0, 0.5, 4},
		{"another meter", jamSession(1, meter(180, 6, 8)), 6, 5, 0, 6},
		{"the clock stopped a moment before the last sound", stoppedAt(jamSession(1.5, rock), 290), 6, 5.5, 0, 4},
		{"another tempo after the end", jamSession(1.5, rock, recording.TempoChange{Frame: 600 * songRate, Tempo: meter(90, 4, 4), StartAt: firstStart, Bar: 305, Beat: 1}), 6, 5.5, 0, 4},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			e := openedJam(t, c.held, c.first)
			song := e.p.song.view()
			tempo := c.held.Status.Tempo[0]
			if click := song.Spec.Click; click == nil || *click != (recording.Click{BeatsPerMinute: tempo.BeatsPerMinute, Beats: c.beats, Unit: tempo.Unit, CountInBars: 1}) {
				t.Errorf("the click is %+v, want the tempo of the session", click)
			}
			if grid := song.Spec.PlayedTo(); grid == nil || grid.BeatsPerMinute != tempo.BeatsPerMinute {
				t.Errorf("the grid is %+v, want the tempo of the session", grid)
			}
			if _, has := song.Bars(); !has || len(song.Spec.Takes) != 2 {
				t.Fatalf("the song is %+v, want two layers and bars", song.Spec)
			}
			for _, take := range song.Spec.Takes {
				if take.From != int64(c.from*songRate) || take.At != int64(c.at*songRate) || take.From+*take.Frames != 300*songRate {
					t.Errorf("the take is %+v with %d frames, want it from %v s at %v s until 300 s", take, *take.Frames, c.from, c.at)
				}
			}
		})
	}
}

// The player finds sound by the second, and a bar line can come between the start of
// that second and the sound.
func TestAJamHasNoEmptyBarBeforeItsFirstSound(t *testing.T) {
	t.Parallel()
	e := newEvening(t)
	e.f.sessions = []recording.Recording{jamSession(1.5, meter(120, 4, 4))}
	e.f.sounds = map[string]map[string]soundSpan{"session-uid": {
		"guitar": {from: 7 * songRate, to: 300 * songRate, heard: 7.6 * songRate},
		"bass":   {from: 7 * songRate, to: 200 * songRate, heard: 7.9 * songRate},
	}}
	e.key("enter", "down", "enter")
	e.wait(time.Second)
	for _, take := range e.p.song.view().Spec.Takes {
		if take.From != 7.5*songRate || take.At != 0 {
			t.Errorf("the take is %+v, want it from the bar line at 7.5 s", take)
		}
	}
}

// The song is only on the page until somebody changes it, and then the API server
// takes it.
func TestAJamBecomesASongWithBars(t *testing.T) {
	t.Parallel()
	for name, tempo := range map[string]recording.Tempo{"in 4/4": meter(92.5, 4, 4), "a jig, in fast eighths": meter(336, 6, 8)} {
		t.Run(name, func(t *testing.T) {
			e := openedJam(t, jamSession(1.5, tempo), 6)
			if len(e.f.songs) != 0 {
				t.Error("opening the session wrote a Song")
			}
			e.key("m")
			song := e.song()
			next := served(t, &song)
			next["apiVersion"], next["kind"] = recording.APIVersion, recording.SongKind
			delete(next, "status")
			expectErrors(t, validateObject(t, next, nil), "")
			if _, has := song.Bars(); !has || song.Spec.Grid == nil || song.Spec.Grid.BeatsPerMinute != tempo.BeatsPerMinute {
				t.Errorf("the Song is %+v, want its grid and its bars", song.Spec)
			}
		})
	}
}

func TestASessionThatOpensWithoutBars(t *testing.T) {
	t.Parallel()
	rock := meter(120, 4, 4)
	change := func(run string, tempo recording.Tempo) recording.TempoChange {
		return recording.TempoChange{Frame: 100 * songRate, Tempo: tempo, StartAt: run, Bar: 50, Beat: 1}
	}
	plain := session("guitar", "bass")
	plain.Status.SampleRate = songRate
	cases := []struct {
		name string
		held recording.Recording
	}{
		{"no clock", plain},
		{"another tempo", jamSession(1.5, rock, change(firstStart, meter(90, 4, 4)))},
		{"another meter", jamSession(1.5, rock, change(firstStart, meter(120, 3, 4)))},
		{"a second start at the same tempo", jamSession(1.5, rock, change(secondStart, rock))},
		{"a meter that no song can have", jamSession(1.5, meter(120, 5, 4))},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			song := openedJam(t, c.held, 6).p.song.view()
			if song.Spec.Click != nil || song.Spec.Grid != nil || len(song.Spec.Takes) != 2 || song.Spec.Takes[0].From != 6*songRate || song.Spec.Takes[0].At != 0 {
				t.Errorf("the song is %+v, want no tempo, and the first sound at the start", song.Spec)
			}
		})
	}
}

// Somebody starts the clock, stops it before anybody plays, and starts it again.
func TestAFalseStartDoesntCostTheBars(t *testing.T) {
	t.Parallel()
	rock, slow := meter(120, 4, 4), meter(90, 4, 4)
	// ended is an entry that began at the first second of the files.
	ended := func(tempo recording.Tempo, end int64) recording.TempoChange {
		return recording.TempoChange{Frame: songRate, Tempo: tempo, StartAt: firstStart, Bar: 0, Beat: 1, EndFrame: new(end * songRate)}
	}
	early := ended(slow, 4)
	early.EndFrame = nil
	jam := recording.TempoChange{Frame: 10 * songRate, Tempo: rock, StartAt: secondStart, Bar: 0, Beat: 1}
	last := ended(slow, 5)
	last.Frame, last.Bar = 4*songRate, 1
	cases := []struct {
		name  string
		held  []recording.TempoChange
		first float64
		// tempo is 0 for a song without bars.
		tempo, from float64
	}{
		{"a stop before the first sound", []recording.TempoChange{ended(rock, 5), jam}, 13, 120, 12},
		{"a first sound at the stop", []recording.TempoChange{ended(rock, 5), jam}, 5, 120, 4},
		{"another tempo before the stop", []recording.TempoChange{early, last, jam}, 13, 120, 12},
		{"sound in both", []recording.TempoChange{ended(rock, 5), jam}, 4.9, 0, 4.9},
		{"nobody said where the first one ended", []recording.TempoChange{early, jam}, 13, 0, 13},
		{"nobody played to the only one", []recording.TempoChange{ended(rock, 5)}, 13, 0, 13},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			session := jamSession(0, rock)
			session.Status.Tempo = c.held
			song := openedJam(t, session, c.first).p.song.view()
			tempo := 0.0
			if bars, has := song.Bars(); has && bars.Line(1) > 0 {
				tempo = song.Spec.Click.BeatsPerMinute
			}
			if from := song.Spec.Takes[0].From; tempo != c.tempo || from != int64(c.from*songRate) {
				t.Errorf("the song has the tempo %v and begins at the frame %d, want %v and %v seconds", tempo, from, c.tempo, c.from)
			}
		})
	}
}

// The song has a click of its own, which sounds only when somebody plays the song.
func TestOpeningAJamStopsTheClockOfTheRoom(t *testing.T) {
	t.Parallel()
	e := jamming(t)
	e.f.sessions = []recording.Recording{jamSession(1.5, meter(120, 4, 4))}
	e.f.sounds = map[string]map[string]soundSpan{"session-uid": {"guitar": spanOf(6*songRate, 300*songRate)}}
	e.key("enter", "down", "enter")
	e.wait(time.Second)
	if song := e.p.song.view(); song.Spec.Click == nil || e.f.clock.conductor.goes() {
		t.Errorf("the song has the click %+v, and the clock of the room is %s", song.Spec.Click, e.f.clock.conductor.state)
	}
	e.key("j")
	e.wait(3 * time.Second)
	if e.f.clock.conductor.goes() || e.p.song.run != nil {
		t.Errorf("the clock is %s and the song plays %+v, and nobody asked for either", e.f.clock.conductor.state, e.p.song.run)
	}
}

// Its next take begins a new song, which has the tempo of the clock.
func TestAJamInWhichNothingWasHeard(t *testing.T) {
	t.Parallel()
	e := newEvening(t)
	e.f.sessions = []recording.Recording{jamSession(1.5, meter(120, 4, 4))}
	e.f.sounds = map[string]map[string]soundSpan{"session-uid": {}}
	e.key("enter", "down", "enter")
	e.wait(time.Second)
	song := e.p.song.view()
	if song.Spec.Click == nil || song.Spec.Click.BeatsPerMinute != 120 || song.Spec.PlayedTo() != nil || len(song.Spec.Layers) != 0 {
		t.Errorf("the song is %+v, want a click and no layer", song.Spec)
	}
}

// A person who stops the drums and talks or plays on for some minutes keeps the bars
// of the jam. The click goes on until the end of a song, so it begins muted.
func TestAJamWithALongTailKeepsItsBars(t *testing.T) {
	t.Parallel()
	song := openedJam(t, stoppedAt(jamSession(1.5, meter(120, 4, 4)), 100), 6).p.song.view()
	if _, has := song.Bars(); !has || !song.Spec.Click.Muted || song.Spec.Takes[0].From != int64(5.5*songRate) {
		t.Errorf("the song is %+v, want its bars and a muted click", song.Spec)
	}
}
