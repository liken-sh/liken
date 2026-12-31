package main

import (
	"fmt"
	"math"
	"math/rand/v2"
	"slices"
	"testing"

	"github.com/liken-sh/liken/recording-operator/recording"
)

// randomJam is a jam whose files began at second 1, with breaks, other tempos, and new
// starts at random. A second here is one of the interface, whose crystal is a little faster
// or slower than the one of the machine.
type randomJam struct {
	drift   float64
	changes []conductorChange
	// at has the second of each change.
	at     []float64
	breaks []aBreak
	// clocks has where each clock of the interface began, and its first position.
	clocks []aBreak
	end    float64
}

func newRandomJam(seed uint64) *randomJam {
	r := rand.New(rand.NewPCG(seed, 7))
	e := &randomJam{drift: (r.Float64()*2 - 1) * 60e-6, clocks: []aBreak{{0, sinkZero}}}
	tempo, run, bar, beat, at := meter(120, 4, 4), 0, 1, 1, 0.0
	add := func(c conductorChange) {
		c.Run = fmt.Sprintf("2026-12-29T20:%02d:07Z", run)
		if !c.End {
			c.Bar, c.Beat, c.SampleRate, c.Tempo = bar, beat, 48_000, tempo
		}
		c.Position, c.Nanoseconds = e.position(at), uint64(e.nanoseconds(at))
		e.changes, e.at = append(e.changes, c), append(e.at, at)
	}
	add(conductorChange{})
	for range 1 + r.IntN(6) {
		beats, kind := 8+r.IntN(300), r.IntN(6)
		if kind == 0 { // Another tempo begins with a bar.
			beats += 4 - (beat-1+beats)%4
		}
		at += float64(beats) * 60 / tempo.BeatsPerMinute
		bar, beat = bar+(beat-1+beats)/4, (beat-1+beats)%4+1
		switch kind {
		case 0:
			tempo = meter([]float64{60, 80, 100, 120, 150}[r.IntN(5)], 4, 4)
			add(conductorChange{})
		case 1:
			add(conductorChange{End: true})
			at += 2 + r.Float64()*60
			run, bar, beat = run+1, 1, 1
			add(conductorChange{})
		default:
			lost := int64(r.IntN(4800))
			if r.IntN(4) == 0 {
				lost = int64(r.IntN(200))
			}
			e.clocks = append(e.clocks, aBreak{at, int64(r.IntN(1_000_000))})
			e.breaks = append(e.breaks, aBreak{at, lost})
			add(conductorChange{NewClock: true})
		}
	}
	e.end = at + 200
	return e
}

func (e *randomJam) nanoseconds(second float64) int64 {
	return machineZero + int64(math.Round(second/(1+e.drift)*1e9))
}

func (e *randomJam) position(second float64) uint64 {
	last := e.clocks[0]
	for _, each := range e.clocks {
		if each.at <= second {
			last = each
		}
	}
	return uint64(last.lost + int64(math.Round((second-last.at)*48_000)))
}

func (e *randomJam) files(second float64) filesClock {
	files := filesClock{Nanoseconds: e.nanoseconds(second), Frame: int64(math.Round((second - 1) * 48_000))}
	for _, each := range e.breaks {
		if each.at <= second {
			files.Frame -= each.lost
		}
	}
	return files
}

func (e *randomJam) said(second float64) conductorState {
	told := 0
	for told < len(e.at) && e.at[told] <= second {
		told++
	}
	state := conductorState{State: conductorRunning, Changes: e.changes[:told]}
	last := e.changes[told-1]
	if last.End {
		return state
	}
	bar := lengthOfBar(last.Tempo).Seconds()
	began := e.at[told-1] - float64(last.Beat-1)*bar/4
	if bars := int((second - began) / bar); bars > 0 {
		at := began + float64(bars)*bar
		state.Bar = &conductorBar{Number: last.Bar + bars, Position: e.position(at), Nanoseconds: uint64(e.nanoseconds(at))}
	}
	return state
}

// anAbsence is from one second of a jam until another.
type anAbsence struct{ from, to float64 }

// seenBy returns the entries of an operator with these absences. keeps is how many lines
// the recorder still has when it comes back. With stays, only its connection was gone.
func (e *randomJam) seenBy(absences []anAbsence, keeps int, stays bool) []recording.TempoChange {
	var held []recording.TempoChange
	var last *filesClock
	var missed []filesClock
	var lines [][2]int64
	for second := 1.5; second < e.end; second++ {
		files := e.files(second)
		lines = append(lines, [2]int64{files.Nanoseconds, files.Frame})
		if slices.ContainsFunc(absences, func(a anAbsence) bool { return a.from <= second && second < a.to }) {
			if !stays {
				last, missed = nil, nil
			}
			continue
		}
		if missesClocks(last, &files) {
			had := lines[:len(lines)-1]
			if more := missedClocks(had[max(0, len(had)-keeps):], last, 48_000); len(more) > 0 {
				missed, last = append(missed, more...), newestMissed(more, last, &files)
			}
		}
		files.follow(last, 48_000)
		last = &files
		j := jam{said: e.said(second + 0.3), files: last, rate: 48_000, isActive: true}
		held = j.tempo(j.replay(missed, held))
	}
	return held
}

func (e *randomJam) absences(seed uint64, longest float64) []anAbsence {
	r := rand.New(rand.NewPCG(seed, 8))
	var absences []anAbsence
	for range 1 + r.IntN(2) {
		from := 3 + r.Float64()*(e.end-80)
		absences = append(absences, anAbsence{from, min(from+2+r.Float64()*longest, e.end-70)})
	}
	return absences
}

// isWithinAMillisecond reports whether two operators found the same bars.
func isWithinAMillisecond(one, other []recording.TempoChange) bool {
	near := func(a, b int64) bool { return max(a-b, b-a) <= 48 }
	return slices.EqualFunc(one, other, func(a, b recording.TempoChange) bool {
		if a.EndFrame != nil && b.EndFrame != nil && !near(*a.EndFrame, *b.EndFrame) || (a.EndFrame == nil) != (b.EndFrame == nil) || !near(a.Frame, b.Frame) {
			return false
		}
		a.Frame, a.EndFrame, b.Frame, b.EndFrame = 0, nil, 0, nil
		return a == b
	})
}

// The bars are the same after an absence as without one. The seeds are fixed. After the
// first three of each case come jams in which a replay did harm once. When the recorder has
// only some of the lines, all of these jams have bars that can be told without the others.
func TestAnAbsenceChangesNoBar(t *testing.T) {
	t.Parallel()
	const all = math.MaxInt
	cases := []struct {
		name  string
		seeds []uint64
		// longest is how many seconds an absence takes at most.
		longest float64
		keeps   int
		stays   bool
	}{
		{"the operator is away", []uint64{0, 1, 2, 3, 4, 5}, 400, all, false},
		{"the recorder has only the last 40 seconds", []uint64{0, 1, 2, 6, 47, 72, 147}, 400, 40, false},
		{"the recorder has only the last 100 seconds", []uint64{0, 1, 2, 9, 12, 16, 23}, 400, 100, false},
		{"the connection is gone", []uint64{0, 1, 2, 632, 1769, 2556}, 400, all, true},
		{"the connection is gone for a moment", []uint64{0, 1, 2, 118, 390, 756}, 4, all, true},
	}
	for _, c := range cases {
		for _, seed := range c.seeds {
			t.Run(fmt.Sprintf("%s, seed %d", c.name, seed), func(t *testing.T) {
				t.Parallel()
				e := newRandomJam(seed)
				absences := e.absences(seed, c.longest)
				want, got := e.seenBy(nil, 0, true), e.seenBy(absences, c.keeps, c.stays)
				if !isWithinAMillisecond(got, want) {
					t.Errorf("away in %.0f, the entries are\n%q, want\n%q", absences, tempoLog(got), tempoLog(want))
				}
			})
		}
	}
}
