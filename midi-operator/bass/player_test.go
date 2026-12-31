package main

import (
	"errors"
	"fmt"
	"io"
	"log/slog"
	"regexp"
	"slices"
	"strings"
	"testing"
	"testing/synctest"
	"time"

	"github.com/liken-sh/liken/midi-operator/clock"
)

// whole has one long root in each bar, and halves a root and a fifth. walk has
// a note on each beat.
const (
	whole  = "tempo 100\nbar 1\nroot 8--- ---- ---- ----\n"
	halves = "tempo 100\nbar 1\nroot  8-..\nfifth ..7-\n"
	walk   = "tempo 100\nbar 1\nroot 8...\nthird .8..\nfifth ..8.\noctave ...8\n"
)

// C major, A minor, and F major, as a hand holds them in one place.
var (
	cMajor = []byte{60, 64, 67}
	aMinor = []byte{60, 64, 69}
	fMajor = []byte{60, 65, 69}
)

const ms = time.Millisecond

func TestTheBassComesInAfterTheCountInAndRepeats(t *testing.T) {
	patterns := library(t, map[string]string{"rock/001-halves": halves})
	synctest.Test(t, func(t *testing.T) {
		r := newRoom(t, patterns, 0)
		r.press(300*ms, cMajor...) // in the count-in
		r.lift(900*ms, cMajor...)
		r.bars(0, 2, 4, 4)
		r.close()
		wantLine(t, r, "2400 36 1175", "3600 43 1175", "4800 36 1175", "6000 43 1175")
	})
}

func TestTheBassIsSilentUntilTheFirstChord(t *testing.T) {
	patterns := library(t, map[string]string{"rock/001-halves": halves})
	synctest.Test(t, func(t *testing.T) {
		r := newRoom(t, patterns, 0)
		r.press(700*ms, 72) // a melody
		r.press(1250*ms, cMajor...)
		r.bars(1, 1, 4, 4)
		r.close()
		// The chord is 50 ms behind the third beat, whose note still sounds.
		wantLine(t, r, "1258 43 1117")
	})
}

// The bar line is at 4800 ms. The chord before it is C, and A minor comes at
// each of these times after it.
func TestWhenAChordCounts(t *testing.T) {
	cases := []struct {
		after time.Duration
		want  []string
	}{
		{-310 * ms, []string{"2400 36 2100", "4500 33 275", "4800 33 2375"}}, // from the last eighth of the bar
		{-200 * ms, []string{"2400 36 2375", "4800 33 2375"}},
		{-30 * ms, []string{"2400 36 2375", "4800 33 2375"}},
		{-1 * ms, []string{"2400 36 2375", "4800 33 2375"}},
		{1 * ms, []string{"2400 36 2375", "4800 36 9", "4809 33 2366"}},
		{20 * ms, []string{"2400 36 2375", "4800 36 28", "4828 33 2347"}},
		{late, []string{"2400 36 2375", "4800 36 68", "4868 33 2307"}},
		{90 * ms, []string{"2400 36 2375", "4800 36 300", "5100 33 2075"}}, // from the next eighth on
	}
	for _, c := range cases {
		t.Run(c.after.String(), func(t *testing.T) {
			patterns := library(t, map[string]string{"rock/001-whole": whole})
			synctest.Test(t, func(t *testing.T) {
				r := newRoom(t, patterns, 0)
				r.press(300*ms, cMajor...)
				r.lift(1000*ms, cMajor...)
				r.press(4800*ms+c.after, aMinor...)
				r.bars(0, 2, 4, 4)
				r.close()
				wantLine(t, r, c.want...)
			})
		})
	}
}

// Three notes have a name at the beat, so the bass doesn't wait for a fourth.
func TestAChordThatIsNearlyCompleteAtTheBeat(t *testing.T) {
	patterns := library(t, map[string]string{"rock/001-whole": whole})
	synctest.Test(t, func(t *testing.T) {
		r := newRoom(t, patterns, 0)
		r.press(1195*ms, 60)
		r.press(1196*ms, 65)
		r.press(1197*ms, 69)
		r.press(1210*ms, 74) // D minor 7 after all
		time.Sleep(1200 * ms)
		r.bars(1, 1, 4, 4)
		r.close()
		wantLine(t, r, "1200 29 18", "1218 38 2357")
	})
}

// The bar line is at 2400 ms, and the chord before it is F. The bass begins on
// the beat, and has the right note soon after the last key.
func TestARolledChordHasItsNoteSoon(t *testing.T) {
	cases := []struct {
		name     string
		keys     []byte
		gap, end time.Duration
		want     []string
	}{
		{"10 ms, across the beat", aMinor, 5 * ms, 5 * ms, []string{"2400 29 13", "2413 33 2362"}},
		{"20 ms, across the beat", aMinor, 10 * ms, 10 * ms, []string{"2400 29 18", "2418 33 2357"}},
		{"30 ms, across the beat", aMinor, 15 * ms, 15 * ms, []string{"2400 29 23", "2423 33 2352"}},
		{"40 ms, across the beat", aMinor, 20 * ms, 20 * ms, []string{"2400 29 28", "2428 33 2347"}},
		{"50 ms, across the beat", aMinor, 25 * ms, 25 * ms, []string{"2400 29 33", "2433 33 2342"}},
		{"60 ms, across the beat", aMinor, 30 * ms, 30 * ms, []string{"2400 29 38", "2438 33 2337"}},
		{"60 ms, from the beat on", aMinor, 30 * ms, 60 * ms, []string{"2400 29 68", "2468 33 2307"}},
		{"60 ms, to the beat", aMinor, 30 * ms, 0, []string{"2400 33 2375"}},
		{"a minor triad, which can become C major 7", []byte{64, 67, 71}, 10 * ms, 10 * ms, []string{"2400 29 30", "2430 28 2345"}},
		{"a diminished triad, which can become C 7", []byte{64, 67, 70}, 10 * ms, 10 * ms, []string{"2400 29 30", "2430 28 2345"}},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			patterns := library(t, map[string]string{"rock/001-whole": whole})
			synctest.Test(t, func(t *testing.T) {
				r := newRoom(t, patterns, 0)
				r.press(300*ms, fMajor...)
				r.lift(900*ms, fMajor...)
				for i, key := range c.keys {
					r.press(2400*ms+c.end-c.gap*time.Duration(len(c.keys)-1-i), key)
				}
				r.bars(0, 1, 4, 4)
				r.close()
				wantLine(t, r, c.want...)
			})
		})
	}
}

// The first three keys of these chords are another chord, whose root is E. The
// bass never plays it when the fourth key comes in time, unless the beat is
// between the two.
func TestALateFourthKeyMakesNoSecondWrongNote(t *testing.T) {
	seventh, major := []byte{64, 67, 70, 72}, []byte{64, 67, 71, 72}
	cases := []struct {
		name      string
		keys      []byte
		late, end time.Duration
		want      []string
	}{
		{"C 7, 9 ms, on the beat", seventh, 9 * ms, 0, []string{"2400 36 2375"}},
		{"C 7, 9 ms, around the beat", seventh, 9 * ms, 5 * ms, []string{"2400 28 13", "2413 36 2362"}},
		{"C 7, 9 ms, after the beat", seventh, 9 * ms, 15 * ms, []string{"2400 29 23", "2423 36 2352"}},
		{"C 7, 14 ms, after the beat", seventh, 14 * ms, 30 * ms, []string{"2400 29 38", "2438 36 2337"}},
		{"C 7, 18 ms, after the beat", seventh, 18 * ms, 20 * ms, []string{"2400 29 28", "2428 36 2347"}},
		{"C 7, 18 ms, long after the beat", seventh, 18 * ms, 65 * ms, []string{"2400 29 73", "2473 36 2302"}},
		{"C major 7, 9 ms, on the beat", major, 9 * ms, 0, []string{"2400 36 2375"}},
		{"C major 7, 9 ms, around the beat", major, 9 * ms, 5 * ms, []string{"2400 28 13", "2413 36 2362"}},
		{"C major 7, 9 ms, after the beat", major, 9 * ms, 15 * ms, []string{"2400 29 23", "2423 36 2352"}},
		{"C major 7, 14 ms, after the beat", major, 14 * ms, 30 * ms, []string{"2400 29 38", "2438 36 2337"}},
		{"C major 7, 18 ms, after the beat", major, 18 * ms, 20 * ms, []string{"2400 29 28", "2428 36 2347"}},
		{"C major 7, 18 ms, long after the beat", major, 18 * ms, 65 * ms, []string{"2400 29 73", "2473 36 2302"}},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			patterns := library(t, map[string]string{"rock/001-whole": whole})
			synctest.Test(t, func(t *testing.T) {
				r := newRoom(t, patterns, 0)
				r.press(300*ms, fMajor...)
				r.lift(900*ms, fMajor...)
				third := 2400*ms + c.end - c.late
				r.press(third-8*ms, c.keys[0])
				r.press(third-4*ms, c.keys[1])
				r.press(third, c.keys[2])
				r.press(third+c.late, c.keys[3])
				r.bars(0, 1, 4, 4)
				r.close()
				wantLine(t, r, c.want...)
			})
		})
	}
}

// The bar line is at 2400 ms, and the chord before it is F. A roll counts from
// the time of its first key. A key that comes after a chord whose keys went down
// together never makes that chord later.
func TestWhenARollCounts(t *testing.T) {
	const eighths = "tempo 100\nbar 1\nroot 8888 ....\n"
	const seventh = "tempo 100\nbar 1\nseventh 8--- ---- ---- ----\n"
	type key struct {
		after time.Duration
		keys  []byte
	}
	cases := []struct {
		name, pattern string
		down          []key
		up            []byte // at 105 ms
		want          []string
	}{
		{"it begins on the beat", whole, []key{{0, []byte{60}}, {45 * ms, []byte{64}}, {90 * ms, []byte{67}}}, nil,
			[]string{"2400 29 98", "2498 36 2277"}},
		{"it begins before the beat", whole, []key{{-20 * ms, []byte{60}}, {40 * ms, []byte{64}}, {100 * ms, []byte{67}}}, nil,
			[]string{"2400 29 108", "2508 36 2267"}},
		{"it begins too late", whole, []key{{70 * ms, []byte{60}}, {115 * ms, []byte{64}}, {160 * ms, []byte{67}}}, nil,
			[]string{"2400 29 300", "2700 36 2075"}},
		{"it ends in time for the rest of a short note", eighths, []key{{0, []byte{60}}, {45 * ms, []byte{64}}, {90 * ms, []byte{67}}}, nil,
			[]string{"2400 29 98", "2498 36 177", "2700 36 275", "3000 36 275", "3300 36 275"}},
		{"it ends just before the next note", eighths, []key{{40 * ms, []byte{60}}, {130 * ms, []byte{64}}, {220 * ms, []byte{67}}}, nil,
			[]string{"2400 29 275", "2700 36 275", "3000 36 275", "3300 36 275"}},
		{"a second chord after a chord on the beat", whole, []key{{0, cMajor}, {90 * ms, []byte{69}}}, []byte{67},
			[]string{"2400 36 300", "2700 33 2075"}},
		{"a low note after another one, which goes up", whole, []key{{0, []byte{48}}, {125 * ms, []byte{50}}}, []byte{48},
			[]string{"2400 29 20", "2420 36 280", "2700 38 2075"}},
		{"a low note after another one, which overlaps", whole, []key{{0, []byte{43}}, {75 * ms, []byte{48}}}, []byte{43},
			[]string{"2400 29 20", "2420 31 280", "2700 36 2075"}},
		{"a chord after a low key", whole, []key{{0, []byte{52}}, {125 * ms, cMajor}}, nil,
			[]string{"2400 29 20", "2420 28 280", "2700 36 2075"}},
		{"a melody note after a chord on the beat, which adds a seventh", seventh, []key{{0, cMajor}, {90 * ms, []byte{71}}}, nil,
			[]string{"2400 48 300", "2700 47 2075"}},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			patterns := library(t, map[string]string{"rock/001-one": c.pattern})
			synctest.Test(t, func(t *testing.T) {
				r := newRoom(t, patterns, 0)
				r.press(300*ms, fMajor...)
				r.lift(900*ms, fMajor...)
				for _, each := range c.down {
					r.press(2400*ms+each.after, each.keys...)
				}
				r.lift(2505*ms, c.up...)
				r.bars(0, 1, 4, 4)
				r.close()
				wantLine(t, r, c.want...)
			})
		})
	}
}

// The tick before the bar comes late, so the one that begins the note seems to come soon
// after it. That says nothing about the end of the note, 95 ticks later: a chord that
// somebody rolls up on its last eighth still changes it.
func TestARollOnTheLastEighthAfterAnUnevenTick(t *testing.T) {
	for _, late := range []time.Duration{0, ms, 3 * ms} {
		t.Run(late.String(), func(t *testing.T) {
			patterns := library(t, map[string]string{"rock/001-whole": whole})
			synctest.Test(t, func(t *testing.T) {
				r := newRoom(t, patterns, 0)
				r.press(300*ms, fMajor...)
				r.lift(900*ms, fMajor...)
				for i, key := range cMajor {
					r.press(4500*ms+time.Duration(i)*45*ms, key)
				}
				r.mark(0, 4, 4)
				r.ticks(95)
				time.Sleep(late)
				r.send(0xF8)
				time.Sleep(interval - late)
				r.mark(1, 4, 4)
				r.ticks(96)
				r.close()
				wantLine(t, r, "2400 29 2198", "4598 36 177")
			})
		})
	}
}

// The clock sends the late ticks of a stall at once, so the note seems to be over then.
// A roll that is complete just after that still counts at the next tick.
func TestARollRightAfterAStall(t *testing.T) {
	patterns := library(t, map[string]string{"rock/001-whole": whole})
	// late is how long after a tick was due the late ones come.
	for _, c := range []struct{ interval, late time.Duration }{{25 * ms, 15 * ms}, {25 * ms, 2 * ms}, {42 * ms, 25 * ms}, {42 * ms, 2 * ms}} {
		t.Run(fmt.Sprintf("%v after a tick of %v", c.late, c.interval), func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				r := newRoom(t, patterns, 0)
				r.interval = c.interval
				r.press(300*ms, fMajor...)
				r.lift(900*ms, fMajor...)
				// The last eighth is at the tick 180, and the tick 184 comes at once after the late
				// ones. The chord is complete at 8 ms after them.
				burst := 183*c.interval + c.late
				for i, key := range cMajor {
					r.press(burst-time.Duration(2-i)*50*ms, key)
				}
				r.mark(0, 4, 4)
				r.ticks(96)
				r.mark(1, 4, 4)
				r.ticks(85)
				time.Sleep(burst - 181*c.interval)
				for range 3 {
					r.send(0xF8)
				}
				time.Sleep(184*c.interval - burst)
				r.ticks(8)
				r.close()
				if got := r.begun(); !slices.Equal(got, []byte{29, 36}) {
					t.Errorf("the bass played %d, want 29 and then 36: %q", got, r.line())
				}
			})
		})
	}
}

func TestANoteThatFitsTheNextChordPlaysOn(t *testing.T) {
	patterns := library(t, map[string]string{"rock/001-whole": whole})
	synctest.Test(t, func(t *testing.T) {
		r := newRoom(t, patterns, 0)
		r.press(300*ms, cMajor...)
		r.lift(3500*ms, cMajor...)
		r.press(3550*ms, 60, 63, 67) // C minor
		r.bars(0, 1, 4, 4)
		r.close()
		wantLine(t, r, "2400 36 2375")
	})
}

func TestARestStaysARest(t *testing.T) {
	patterns := library(t, map[string]string{"rock/001-short": "tempo 100\nbar 1\nroot 8...\nthird ...8\n"})
	synctest.Test(t, func(t *testing.T) {
		r := newRoom(t, patterns, 0)
		r.press(300*ms, cMajor...)
		r.lift(3150*ms, cMajor...)
		r.press(3200*ms, aMinor...) // between the two notes
		r.bars(0, 1, 4, 4)
		r.close()
		wantLine(t, r, "2400 36 575", "4200 36 575") // the C of A minor
	})
}

func TestWhatDoesNotChangeTheChord(t *testing.T) {
	cases := []struct {
		name    string
		channel int
		play    func(r *room)
	}{
		{"fingers that leave one at a time", 0, func(r *room) {
			r.lift(3000*ms, 60)
			r.lift(3400*ms, 64)
			r.lift(3700*ms, 67)
		}},
		{"a melody", 0, func(r *room) {
			r.lift(3000*ms, cMajor...)
			r.press(3100*ms, 74)
			r.press(3400*ms, 77)
		}},
		{"a cluster", 0, func(r *room) {
			r.lift(3000*ms, cMajor...)
			r.press(3100*ms, 60, 61, 62)
		}},
		{"the sustain pedal", 0, func(r *room) { r.keys(3000*ms, 0xB0, 64, 127) }},
		{"pads", 0, func(r *room) { r.keys(3000*ms, messages(0x99, 100, aMinor)...) }},
		{"another channel", 1, func(r *room) { r.keys(3000*ms, messages(0x92, 100, aMinor)...) }},
		{"a keyboard that is unplugged", 0, func(r *room) { r.keys(3000*ms, 0xB0, 64, 0, 0xB0, 123, 0) }},
		{"wheels, programs, and SysEx", 0, func(r *room) {
			r.keys(3000*ms, 0xE0, 60, 64, 0xC0, 9, 0xD0, 69, 0xF0, 0x41, 60, 64, 69, 0xF7, 60, 64, 69, 0xFE)
		}},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			patterns := library(t, map[string]string{"rock/001-walk": walk})
			synctest.Test(t, func(t *testing.T) {
				r := newRoom(t, patterns, c.channel)
				r.press(300*ms, cMajor...)
				c.play(r)
				r.bars(0, 1, 4, 4)
				r.close()
				wantLine(t, r, "2400 36 575", "3000 40 575", "3600 43 575", "4200 48 575")
			})
		})
	}
}

func TestTheChannelOfTheChords(t *testing.T) {
	for _, channel := range []int{0, 3} {
		t.Run(fmt.Sprint(channel), func(t *testing.T) {
			patterns := library(t, map[string]string{"rock/001-halves": halves})
			synctest.Test(t, func(t *testing.T) {
				r := newRoom(t, patterns, channel)
				// The status byte that repeats is left out, a tick is inside, and
				// a note on without a velocity is an end.
				r.keys(300*ms, 0x92, 60, 100, 0xF8, 64, 0xF8, 100, 69, 100)
				r.keys(900*ms, 0x92, 60, 0, 64, 0, 69, 0)
				r.bars(0, 1, 4, 4)
				r.close()
				wantLine(t, r, "2400 33 1175", "3600 40 1175")
			})
		})
	}
}

// One finger moves from C to A minor, and the G goes up after the A went down.
func TestAFingerThatLeavesLate(t *testing.T) {
	cases := []struct {
		name string
		up   time.Duration
		want []string
	}{
		{"while the chord comes", 2415 * ms, []string{"2400 36 40", "2440 33 2335"}},
		{"a moment later", 2450 * ms, []string{"2400 36 50", "2450 33 2325"}},
		{"after the bass could correct its note", 2500 * ms, []string{"2400 36 300", "2700 33 2075"}},
		{"much later, when it is C6", 2700 * ms, []string{"2400 36 2375"}},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			patterns := library(t, map[string]string{"rock/001-whole": whole})
			synctest.Test(t, func(t *testing.T) {
				r := newRoom(t, patterns, 0)
				r.press(300*ms, cMajor...)
				r.press(2420*ms, 69)
				r.lift(c.up, 67)
				r.bars(0, 1, 4, 4)
				r.close()
				wantLine(t, r, c.want...)
			})
		})
	}
}

func TestStopForgetsAChordThatNobodyHolds(t *testing.T) {
	cases := []struct {
		name string
		held bool
		want []string
	}{
		{"it was let go", false, []string{"2400 36 600"}},
		{"it is held", true, []string{"2400 36 600", "5400 36 1175", "6600 43 1175"}},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			patterns := library(t, map[string]string{"rock/001-halves": halves})
			synctest.Test(t, func(t *testing.T) {
				r := newRoom(t, patterns, 0)
				r.press(300*ms, cMajor...)
				if !c.held {
					r.lift(900*ms, cMajor...)
				}
				r.bars(0, 0, 4, 4)
				r.send(0xF0, 0x7F, 0x7F, 3, 1, 1, 0, 0xF7)
				r.ticks(24)
				r.send(0xFC)
				r.isQuiet()
				r.bars(0, 1, 4, 4)
				r.close()
				wantLine(t, r, c.want...)
			})
		})
	}
}

// Somebody strikes a chord while the clock stands still, and lets it go. A
// clock says more than once that it stands still.
func TestAChordBeforeTheStart(t *testing.T) {
	patterns := library(t, map[string]string{"rock/001-halves": halves})
	synctest.Test(t, func(t *testing.T) {
		r := newRoom(t, patterns, 0)
		r.press(100*ms, aMinor...)
		r.lift(400*ms, aMinor...)
		time.Sleep(500 * ms)
		r.send(0xF0, 0x7F, 0x7F, 3, 1, 0, 0x40, 0xF7)
		time.Sleep(100 * ms)
		r.bars(1, 1, 4, 4)
		r.close()
		wantLine(t, r, "600 33 1175", "1800 40 1175")
	})
}

// Nobody looks at the hand between two eighths, in the count-in, or before the
// start, and a key that comes there throws no chord away.
func TestAChordIsNotLostToTheNextKey(t *testing.T) {
	cases := []struct {
		name  string
		start time.Duration
		first int
		play  func(r *room)
		want  []string
	}{
		{"in the count-in", 0, 0, func(r *room) {
			r.press(300*ms, cMajor...)
			r.lift(900*ms, cMajor...)
			r.press(1800*ms, 76)
			r.lift(2100*ms, 76)
		}, []string{"2400 36 1175", "3600 43 1175"}},
		{"before the start", 600 * ms, 1, func(r *room) {
			r.press(100*ms, aMinor...)
			r.lift(300*ms, aMinor...)
			r.press(400*ms, 76)
			r.lift(500*ms, 76)
		}, []string{"600 33 1175", "1800 40 1175"}},
		{"between two eighths", 0, 0, func(r *room) {
			r.press(300*ms, cMajor...)
			r.lift(900*ms, cMajor...)
			r.press(3390*ms, fMajor...) // The eighths are at 3300 and 3600.
			r.lift(3470*ms, fMajor...)
			r.press(3540*ms, 76)
			r.lift(3590*ms, 76)
		}, []string{"2400 36 1175", "3600 36 1175"}}, // the fifth of F
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			patterns := library(t, map[string]string{"rock/001-halves": halves})
			synctest.Test(t, func(t *testing.T) {
				r := newRoom(t, patterns, 0)
				c.play(r)
				time.Sleep(c.start)
				r.bars(c.first, 1, 4, 4)
				r.close()
				wantLine(t, r, c.want...)
			})
		})
	}
}

// The log is where somebody looks when the bass is silent.
func TestTheLogSaysWhyTheBassIsSilent(t *testing.T) {
	patterns := library(t, map[string]string{"rock/001-halves": halves})
	var log strings.Builder
	before := slog.Default()
	t.Cleanup(func() { slog.SetDefault(before) })
	slog.SetDefault(slog.New(slog.NewTextHandler(&log, nil)))
	synctest.Test(t, func(t *testing.T) {
		r := newRoom(t, patterns, 0)
		r.press(5000*ms, cMajor...)
		r.bars(0, 4, 4, 4)
		r.close()
	})
	got := regexp.MustCompile(`msg=("[^"]*"|\S+)`).FindAllString(log.String(), -1)
	want := []string{`msg=Ready`, `msg="Silent until somebody plays a chord"`, `msg=Playing`}
	if !slices.Equal(got, want) {
		t.Errorf("the log says %q, want %q", got, want)
	}
}

func TestTheEighthsOfAShuffleAreSwung(t *testing.T) {
	patterns := library(t, map[string]string{"blues/013-whole": "tempo 100\nswing 8 66.67\nbar 1\nroot 8--- ----\n"})
	synctest.Test(t, func(t *testing.T) {
		r := newRoom(t, patterns, 0)
		r.press(100*ms, cMajor...)
		r.lift(2000*ms, cMajor...)
		// The second eighth is at 2800, and a straight one would be at 2700.
		r.press(2810*ms, fMajor...)
		r.bars(0, 1, 4, 4)
		r.close()
		wantLine(t, r, "2400 36 418", "2818 29 1957")
	})
}

func TestAProgramChangeCountsFromTheNextBar(t *testing.T) {
	patterns := library(t, map[string]string{"rock/001-halves": halves, "jazz/049-walk": walk})
	synctest.Test(t, func(t *testing.T) {
		r := newRoom(t, patterns, 0)
		r.press(100*ms, cMajor...)
		r.bars(0, 0, 4, 4)
		r.send(0xF0, 0x7F, 0x7F, 3, 1, 1, 0, 0xF7)
		r.ticks(12)
		r.send(0xC1, 48)
		r.send(0xC1, 99) // No pattern has this number.
		r.ticks(84)
		r.bars(2, 2, 4, 4)
		r.close()
		wantLine(t, r, "2400 36 1175", "3600 43 1175", "4800 36 575", "5400 40 575", "6000 43 575", "6600 48 575")
	})
}

func TestAPatternInAnotherMeterIsSilent(t *testing.T) {
	patterns := library(t, map[string]string{"rock/001-halves": halves})
	synctest.Test(t, func(t *testing.T) {
		r := newRoom(t, patterns, 0)
		r.press(100*ms, cMajor...)
		r.bars(0, 2, 3, 4)
		r.close()
		wantLine(t, r)
	})
}

// A Bar Marker in the middle of a bar begins a new one.
func TestABarThatEndsEarlyEndsItsNote(t *testing.T) {
	patterns := library(t, map[string]string{"rock/001-whole": whole})
	synctest.Test(t, func(t *testing.T) {
		r := newRoom(t, patterns, 0)
		r.press(100*ms, cMajor...)
		r.bars(0, 0, 4, 4)
		r.send(0xF0, 0x7F, 0x7F, 3, 1, 1, 0, 0xF7)
		r.ticks(24)
		r.bars(2, 2, 4, 4)
		r.close()
		wantLine(t, r, "2400 36 600", "3000 36 2375")
	})
}

func TestTheNoteEndsWhenTheTicksDo(t *testing.T) {
	patterns := library(t, map[string]string{"rock/001-whole": whole})
	synctest.Test(t, func(t *testing.T) {
		r := newRoom(t, patterns, 0)
		r.press(100*ms, cMajor...)
		r.bars(0, 0, 4, 4)
		r.send(0xF0, 0x7F, 0x7F, 3, 1, 1, 0, 0xF7)
		r.ticks(4)
		r.press(2700*ms, aMinor...) // The keyboard doesn't keep the note.
		time.Sleep(time.Minute)
		r.isQuiet()
		wantLine(t, r, "2400 36 610")
		r.close()
	})
}

func TestTheBassEndsWithItsDevices(t *testing.T) {
	refused := errors.New("no such device")
	cases := []struct {
		name string
		end  func(r *room)
		want error
		word string
	}{
		{"the clock", func(r *room) { r.clock.Close() }, io.EOF, "reading the clock"},
		{"the keyboard", func(r *room) { r.keyboard.Close() }, io.EOF, "reading the chords"},
		{"the output", func(r *room) {
			r.refuses = refused
			r.clock.Write([]byte{0xF0, 0x7F, 0x7F, 3, 1, 1, 0, 0xF7, 0xF8, 0xF8})
		}, refused, "sending notes to the output"},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			patterns := library(t, map[string]string{"rock/001-whole": whole})
			synctest.Test(t, func(t *testing.T) {
				r := newRoom(t, patterns, 0)
				r.press(0, cMajor...)
				synctest.Wait()
				time.Sleep(settling)
				go c.end(r)
				if err := <-r.done; !errors.Is(err, c.want) || !strings.Contains(err.Error(), c.word) {
					t.Errorf("the bass ended with %v, want %s", err, c.word)
				}
				r.clock.Close()
				r.keyboard.Close()
			})
		})
	}
}

type nobody struct{ clock.Input }

func (nobody) Write(data []byte) (int, error)   { return len(data), nil }
func (nobody) SetWriteDeadline(time.Time) error { return nil }

func TestPlayingAllocatesNothing(t *testing.T) {
	patterns := library(t, map[string]string{"jazz/049-walk": walk})
	p := newPlayer(nobody{}, 2, patterns, nobody{}, 0)
	now := time.Now()
	bar := append([]byte{0xF0, 0x7F, 0x7F, 3, 1, 1, 0, 0xF7}, []byte(strings.Repeat("\xF8", 96))...)
	chords := messages(0x90, 100, cMajor)
	play := func() {
		for _, b := range chords {
			p.hand.receive(now, b)
		}
		for _, b := range bar {
			now = now.Add(interval)
			p.Receive(now, b)
		}
	}
	play() // The first bar writes to the log.
	if count := testing.AllocsPerRun(10, play); count != 0 {
		t.Errorf("one bar allocated %v times", count)
	}
}
