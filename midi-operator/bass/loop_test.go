package main

import (
	"bytes"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"log/slog"
	"os"
	"regexp"
	"slices"
	"strings"
	"testing"
	"testing/synctest"
	"time"

	"github.com/liken-sh/liken/midi-operator/chord"
	"github.com/liken-sh/liken/midi-operator/clock"
)

// A song is a chord loop that begins at a bar, with the names of the chords in
// each of its bars.
type song struct {
	begins int
	bars   []string
}

func (s song) at(t *testing.T, bar, beats int) clock.LoopBar {
	t.Helper()
	if bar < s.begins || len(s.bars) == 0 {
		return clock.LoopBar{Bar: bar}
	}
	place := (bar - s.begins) % len(s.bars)
	return describeBar(t, clock.LoopBar{Bar: bar, Place: place + 1, Length: len(s.bars), Round: (bar - s.begins) / len(s.bars) % 128}, s.bars[place], beats)
}

// describeBar adds chords such as "Am" or "C G" to what the clock says about a bar.
func describeBar(t *testing.T, bar clock.LoopBar, chords string, beats int) clock.LoopBar {
	t.Helper()
	for i, name := range strings.Fields(chords) {
		found, err := chord.Read(name)
		if err != nil {
			t.Fatal(err)
		}
		bar.Chords[i] = clock.LoopChord{Beat: 1 + i*((beats+1)/2), Chord: found}
	}
	return bar
}

// loop sends bars as the conductor does: at the last beat of each one it says the
// chords of the next bar, and half a beat later those of the one after.
func (r *room) loop(s song, first, last, beats, unit int) {
	r.t.Helper()
	ticksOfBeat := 96 / unit
	for bar := first; bar <= last; bar++ {
		r.mark(bar, beats, unit)
		r.ticks(ticksOfBeat*(beats-1) + 1)
		r.send(s.at(r.t, bar+1, beats).Message()...)
		r.ticks(ticksOfBeat / 2)
		r.send(s.at(r.t, bar+2, beats).Message()...)
		r.ticks(ticksOfBeat/2 - 1)
	}
}

// leads has the root on 1 and what leads on 4, and numbered another step in each bar.
const (
	leads    = "tempo 100\nbar 1\nroot 8...\napproach ...8\n"
	numbered = "tempo 100\nbar 1\nroot 8...\nbar 2\nthird 8...\nbar 3\nfifth 8...\nbar 4\noctave 8...\n"
)

func TestTheBassPlaysTheChordsOfALoop(t *testing.T) {
	cases := []struct {
		name, pattern string
		chords        []string
		want          []string
	}{
		{"a chord in each bar", whole, []string{"Am", "F"}, []string{"2400 33 2375", "4800 29 2375"}},
		{"two chords in a bar", whole, []string{"C G", "F"}, []string{"2400 36 1200", "3600 31 1175", "4800 29 2375"}},
		{"another bass note", whole, []string{"C/E", "D/F#"}, []string{"2400 28 2375", "4800 30 2375"}},
		{"no third", "tempo 100\nbar 1\nthird 8---\n", []string{"A5", "A"}, []string{"2400 40 2375", "4800 37 2375"}},
		{"a bar without a chord", whole, []string{"Am", ""}, []string{"2400 33 2375"}},
		{"it leads up to the next root", leads, []string{"Am", "F"}, []string{"2400 33 575", "4200 28 575", "4800 29 575", "6600 32 575"}},
		{"it leads down to the lowest string", leads, []string{"B7", "E"}, []string{"2400 35 575", "4200 29 575", "4800 28 575", "6600 34 575"}},
		{"it leads to the bass note", leads, []string{"C", "C/E"}, []string{"2400 36 575", "4200 29 575", "4800 28 575", "6600 35 575"}},
		{"the same root comes again", leads, []string{"Am", "Am7"}, []string{"2400 33 575", "4200 40 575", "4800 33 575", "6600 40 575"}},
		{"it leads to a chord in the same bar", "tempo 100\nbar 1\nroot 8.8.\napproach .8..\n", []string{"G C", "C"},
			[]string{"2400 31 575", "3000 35 575", "3600 36 575", "4800 36 575", "5400 43 575", "6000 36 575"}},
		{"the change is after the next note", "tempo 100\nbar 1\nroot 8.8.\napproach .8..\n", []string{"G", "C"},
			[]string{"2400 31 575", "3000 38 575", "3600 31 575", "4800 36 575", "5400 43 575", "6000 36 575"}},
		{"another step before the same root", "tempo 100\nbar 1\nroot 8...\nthird ...8\napproach ...8\n", []string{"Am", "Am", "F"},
			[]string{"2400 33 575", "4200 36 575", "4800 33 575", "6600 28 575"}},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			patterns := library(t, map[string]string{"rock/001-one": c.pattern})
			synctest.Test(t, func(t *testing.T) {
				r := newRoom(t, patterns, 0)
				r.loop(song{1, c.chords}, 0, 2, 4, 4)
				r.close()
				wantLine(t, r, c.want...)
			})
		})
	}
}

// The conductor's tests in recording-operator have a copy of this list.
func TestTheBassReadsTheMessagesOfTheConductor(t *testing.T) {
	list, err := os.ReadFile("../clock/testdata/loop-messages.jsonl")
	if err != nil {
		t.Fatal(err)
	}
	patterns := library(t, map[string]string{"rock/001-whole": "tempo 100\nmeter 5/4\nbar 1\nroot 8----\n"})
	for line := range bytes.Lines(list) {
		var said struct {
			What, Bytes string
			Bar         int
			Taught      bool
			Chords      [][]int // the beat, the root, the bass, and so on
		}
		if err := json.Unmarshal(line, &said); err != nil {
			t.Fatal(err)
		}
		var want []byte
		for _, each := range said.Chords {
			if !said.Taught {
				want = append(want, byte(lowest+(each[2]-lowest%12+12)%12))
			}
		}
		t.Run(said.What, func(t *testing.T) {
			message, err := hex.DecodeString(strings.ReplaceAll(said.Bytes, " ", ""))
			if err != nil {
				t.Fatal(err)
			}
			synctest.Test(t, func(t *testing.T) {
				r := aloneRoom(t, patterns)
				r.send(message...)
				r.bars(said.Bar, said.Bar, 5, 4)
				r.close()
				if got := r.begun(); !slices.Equal(got, want) {
					t.Errorf("the bass played %d, want %d", got, want)
				}
			})
		})
	}
}

// The loop begins at bar 7 of the clock. Its last bar plays the last one of the
// pattern, which is an octave.
func TestTheBassKeepsThePlaceInALoop(t *testing.T) {
	patterns := library(t, map[string]string{"rock/001-numbered": numbered})
	cases := []struct {
		chords []string
		want   []byte // the notes from bar 7 on
	}{
		{[]string{"C"}, []byte{36, 40, 43, 48, 36, 40}},
		{[]string{"C", "C", "C"}, []byte{36, 40, 36, 40, 43, 48, 36}},
		{[]string{"C", "C", "C", "C", "C"}, []byte{36, 36, 40, 43, 48, 36, 36}},
		{slices.Repeat([]string{"C"}, 12), []byte{36, 40, 43, 48, 36, 40, 43, 48, 36, 40, 43, 48, 36}},
	}
	for _, c := range cases {
		t.Run(fmt.Sprint(len(c.chords)), func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				r := newRoom(t, patterns, 0)
				r.loop(song{7, c.chords}, 6, 6+len(c.want), 4, 4)
				r.close()
				if got := r.begun(); !slices.Equal(got, c.want) {
					t.Errorf("the bass played %d, want %d", got, c.want)
				}
			})
		})
	}
}

// begun lists the keys of the notes.
func (r *room) begun() []byte {
	var keys []byte
	for _, m := range r.heard {
		if m.velocity > 0 {
			keys = append(keys, m.key)
		}
	}
	return keys
}

// The clock is at bar 1, from 2400 ms on, and its loop is Am and F.
func TestWhatChangesALoopThatPlays(t *testing.T) {
	loop := song{1, []string{"Am", "F"}}
	tell := func(bar, place int, chords string) func(*room) {
		return func(r *room) {
			said := clock.LoopBar{Bar: bar, Place: place, Length: 2}
			r.send(describeBar(r.t, said, chords, 4).Message()...)
		}
	}
	cases := []struct {
		name, pattern string
		at            int // the ticks of bar 1 before the change
		change        func(*room)
		want          []string
	}{
		{"the next chord, a tick before its bar", whole, 95, tell(2, 2, "Dm"), []string{"2400 33 2375", "4800 38 2375"}},
		{"this chord, a tick after its beat", whole, 1, tell(1, 1, "Dm"), []string{"2400 33 25", "2425 38 2350", "4800 29 2375"}},
		{"this chord, for one with the same root", whole, 40, tell(1, 1, "A7"), []string{"2400 33 2375", "4800 29 2375"}},
		{"the target, a tick after the note that leads", leads, 73, tell(2, 2, "Dm"),
			[]string{"2400 33 575", "4200 28 25", "4225 37 550", "4800 38 575", "6600 45 575"}},
		{"the target, when the note that leads is nearly over", leads, 94, tell(2, 2, "Dm"),
			[]string{"2400 33 575", "4200 28 575", "4800 38 575", "6600 45 575"}},
		{"it goes away", whole, 40, func(r *room) {
			r.send(clock.LoopBar{Bar: 1}.Message()...)
			r.send(clock.LoopBar{Bar: 2}.Message()...)
		}, []string{"2400 33 1200"}},
		{"somebody teaches another one", whole, 40, func(r *room) {
			said := clock.LoopBar{Bar: 1, Place: 1, Length: 4, Taught: true}
			r.send(describeBar(r.t, said, "C", 4).Message()...)
		}, []string{"2400 33 1000", "4800 29 2375"}},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			patterns := library(t, map[string]string{"rock/001-one": c.pattern})
			synctest.Test(t, func(t *testing.T) {
				r := newRoom(t, patterns, 0)
				r.loop(loop, 0, 0, 4, 4)
				r.mark(1, 4, 4)
				r.ticks(c.at)
				c.change(r)
				r.ticks(96 - c.at)
				r.mark(2, 4, 4)
				r.ticks(96)
				r.close()
				wantLine(t, r, c.want...)
			})
		})
	}
}

// Nothing of the hand counts in a loop, also when it comes just before the end.
func TestAHandCountsOnlyWithoutALoop(t *testing.T) {
	patterns := library(t, map[string]string{"rock/001-whole": whole})
	synctest.Test(t, func(t *testing.T) {
		r := newRoom(t, patterns, 0)
		r.press(100*ms, cMajor...)
		r.lift(3000*ms, cMajor...)
		r.press(4830*ms, fMajor...) // just after bar 2 began
		r.loop(song{2, []string{"Am"}}, 0, 2, 4, 4)
		r.send(clock.LoopBar{Bar: 3}.Message()...)
		r.bars(3, 3, 4, 4)
		r.close()
		wantLine(t, r, "2400 36 2375", "4800 33 2375", "7200 29 2375")
	})
}

// Somebody plays along with the loop, a new chord each 110 ms.
func TestAHandChangesNoNoteOfALoop(t *testing.T) {
	loop := song{1, []string{"Am", "F", "C G", "E"}}
	for _, p := range ourPatterns(t) {
		t.Run(p.name, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				alone, r := aloneRoom(t, []pattern{p}), newRoom(t, []pattern{p}, 0)
				alone.loop(loop, 0, len(p.bars), p.beats, p.unit)
				alone.close()
				r.started = time.Now()
				length := time.Duration(96*p.beats/p.unit*(len(p.bars)+1)) * interval
				for at, i := 10*ms, 0; at+90*ms < length; at, i = at+110*ms, i+1 {
					chord := [][]byte{cMajor, fMajor, aMinor}[i%3]
					r.press(at, chord...)
					r.lift(at+90*ms, chord...)
				}
				r.loop(loop, 0, len(p.bars), p.beats, p.unit)
				r.close()
				if got, want := r.line(), alone.line(); !slices.Equal(got, want) {
					t.Errorf("with a hand, the bass played\n%q, want\n%q", got, want)
				}
			})
		})
	}
}

// A tick that comes late makes the time to the next one short, and nothing of the
// notes that begin then.
func TestACorrectionAfterAnUnevenTick(t *testing.T) {
	patterns := library(t, map[string]string{"rock/001-whole": whole})
	for _, late := range []time.Duration{0, 12 * ms, 24 * ms} {
		t.Run(late.String(), func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				r := aloneRoom(t, patterns)
				r.send(describeBar(t, clock.LoopBar{Bar: 1, Place: 1, Length: 1}, "Am", 4).Message()...)
				r.mark(0, 4, 4)
				r.ticks(95)
				time.Sleep(late)
				r.send(0xF8)
				time.Sleep(interval - late)
				r.mark(1, 4, 4)
				r.ticks(5)
				r.send(describeBar(t, clock.LoopBar{Bar: 1, Place: 1, Length: 1}, "Dm", 4).Message()...)
				r.ticks(91)
				r.close()
				wantLine(t, r, "2400 33 125", "2525 38 2250")
			})
		})
	}
}

// The note of a whole bar ends at the tick 95. Its rest is too short for a
// correction below 60 ms, however long a tick is.
func TestTheLastCorrectionOfANote(t *testing.T) {
	patterns := library(t, map[string]string{"rock/001-whole": whole})
	cases := []struct {
		interval time.Duration
		tick     int
		want     []byte
	}{
		{10 * ms, 89, []byte{33, 38}}, {10 * ms, 90, []byte{33}},
		{25 * ms, 92, []byte{33, 38}}, {25 * ms, 93, []byte{33}},
		{50 * ms, 93, []byte{33, 38}}, {50 * ms, 94, []byte{33}},
	}
	for _, c := range cases {
		t.Run(fmt.Sprintf("tick %d of %v", c.tick, c.interval), func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				r := aloneRoom(t, patterns)
				r.interval = c.interval
				r.send(describeBar(t, clock.LoopBar{Bar: 1, Place: 1, Length: 1}, "Am", 4).Message()...)
				r.mark(1, 4, 4)
				r.ticks(c.tick)
				r.send(describeBar(t, clock.LoopBar{Bar: 1, Place: 1, Length: 1}, "Dm", 4).Message()...)
				r.ticks(96 - c.tick)
				r.close()
				if got := r.begun(); !slices.Equal(got, c.want) {
					t.Errorf("the bass played %d, want %d", got, c.want)
				}
			})
		})
	}
}

// One that starts in bar 3 knows nothing about it, and joins at bar 4.
func TestABassThatBeginsInALoop(t *testing.T) {
	patterns := library(t, map[string]string{"rock/001-numbered": numbered})
	synctest.Test(t, func(t *testing.T) {
		r := newRoom(t, patterns, 0)
		r.loop(song{1, []string{"C", "F", "G", "Am"}}, 3, 5, 4, 4)
		r.close()
		wantLine(t, r, "2400 45 575", "4800 36 575")
	})
}

func TestTheBassRestsWhileSomebodyTeachesTheLoop(t *testing.T) {
	patterns := library(t, map[string]string{"rock/001-whole": whole})
	synctest.Test(t, func(t *testing.T) {
		r := newRoom(t, patterns, 0)
		r.press(100*ms, cMajor...)
		r.send(describeBar(t, clock.LoopBar{Bar: 1, Place: 1, Length: 1, Taught: true}, "", 4).Message()...)
		r.send(describeBar(t, clock.LoopBar{Bar: 2, Place: 1, Length: 1, Round: 1}, "Am", 4).Message()...)
		r.mark(1, 4, 4)
		r.ticks(40)
		r.send(describeBar(t, clock.LoopBar{Bar: 1, Place: 1, Length: 1, Taught: true}, "Am", 4).Message()...)
		r.ticks(56)
		r.bars(2, 2, 4, 4)
		r.close()
		wantLine(t, r, "2400 33 2375")
	})
}

// A guitarist may have no keyboard.
func TestABassWithoutAKeyboard(t *testing.T) {
	patterns := library(t, map[string]string{"rock/001-whole": whole})
	var log strings.Builder
	before := slog.Default()
	t.Cleanup(func() { slog.SetDefault(before) })
	slog.SetDefault(slog.New(slog.NewTextHandler(&log, nil)))
	synctest.Test(t, func(t *testing.T) {
		r := aloneRoom(t, patterns)
		r.loop(song{2, []string{"Am"}}, 0, 2, 4, 4)
		r.send(describeBar(t, clock.LoopBar{Bar: 3, Place: 1, Length: 1, Taught: true}, "", 4).Message()...)
		r.bars(3, 3, 4, 4)
		r.close()
		wantLine(t, r, "4800 33 2375")
	})
	got := regexp.MustCompile(`msg=("[^"]*"|\S+)`).FindAllString(log.String(), -1)
	want := []string{`msg=Ready`, `msg="Silent until the clock has a chord loop, because no keyboard is in spec.hears"`,
		`msg="Playing the chord loop of the clock"`, `msg="Silent while somebody teaches the chord loop"`}
	if !slices.Equal(got, want) {
		t.Errorf("the log says\n%q, want\n%q", got, want)
	}
}

// A line that walks has no rest at the bar line. Its last note ends a tick before,
// and the cable loses that end or another one.
func TestALostEndInAWalkOverALoop(t *testing.T) {
	patterns := library(t, map[string]string{"jazz/049-walk": "tempo 100\nbar 1\nroot 8...\nthird .8..\nfifth ..8.\napproach ...8\n"})
	for lost := 1; lost <= 4; lost++ {
		t.Run(fmt.Sprint("the end of note ", lost), func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				r := newRoom(t, patterns, 0)
				r.synth.loses = lost
				r.loop(song{1, []string{"Am", "F", "C", "G"}}, 0, 1, 4, 4)
				after := time.Since(r.started)
				r.loop(song{1, []string{"Am", "F", "C", "G"}}, 2, 5, 4, 4)
				r.close()
				if got := r.attacksFrom(after); got != 16 {
					t.Errorf("%d of 16 notes sounded after the bar of the lost end", got)
				}
				if len(r.synth.cleared) != 5 {
					t.Errorf("All Notes Off came %d times in 5 bars", len(r.synth.cleared))
				}
			})
		})
	}
}

// Every pattern on every kind of chord, with each other root after it. The stage
// fails for a note that the bass doesn't have, and for two at once.
func TestEachPatternLeadsToEveryChord(t *testing.T) {
	kinds := []string{"", "m", "5", "7", "m7", "maj7", "6", "sus4", "sus2", "dim7", "m7b5", "aug"}
	roots := strings.Fields("C Db D Eb E F F# G Ab A Bb B")
	for _, p := range ourPatterns(t) {
		t.Run(p.name, func(t *testing.T) {
			out := &stage{t: t, name: p.name, sounds: map[byte]bool{}}
			player := newPlayer(out, 2, []pattern{p}, nil, 0)
			now := time.Now()
			receive := func(data []byte) {
				for _, b := range data {
					player.Receive(now, b)
				}
			}
			ticks := 96 * p.beats / p.unit
			bars := 12 * 12 * len(p.bars)
			loop := func(bar int) clock.LoopBar {
				at := bar - 1
				name := roots[at*(1+at/12%11)%12] + kinds[at%len(kinds)]
				said := clock.LoopBar{Bar: bar, Place: at%len(p.bars) + 1, Length: len(p.bars), Round: at / len(p.bars) % 128}
				return describeBar(t, said, name, p.beats)
			}
			receive([]byte{0xF0, 0x7F, 0x7F, 3, 2, 4, byte(p.beats), map[int]byte{4: 2, 8: 3}[p.unit], 24, 8, 0xF7})
			receive(loop(1).Message())
			receive(loop(2).Message())
			for bar := 1; bar <= bars; bar++ {
				receive([]byte{0xF0, 0x7F, 0x7F, 3, 1, byte(bar & 0x7F), byte(bar >> 7), 0xF7})
				first := true
				for range ticks {
					now = now.Add(20 * time.Millisecond)
					receive([]byte{0xF8})
					if root := byte(lowest + (loop(bar).Chords[0].Bass-lowest%12+12)%12); first && startsWithTheRoot(p, loop(bar)) && out.last != root {
						t.Fatalf("bar %d begins with %d, want the root %d", bar, out.last, root)
					}
					if first {
						first = false
						receive(loop(bar + 2).Message())
					}
				}
				now, next := loop(bar).Chords[0], loop(bar + 1).Chords[0]
				if gap := int(out.last) - lowest - (next.Bass-lowest%12+12)%12; lastNote(p, loop(bar)).leads && now.Bass != next.Bass && gap != -1 && gap != 1 {
					t.Fatalf("the last note of bar %d is %d, want a half step from %s", bar, out.last, next.Name())
				}
			}
			receive([]byte{0xFC})
			if len(out.sounds) != 0 {
				t.Errorf("the notes %v are still on", out.sounds)
			}
		})
	}
}

func startsWithTheRoot(p pattern, bar clock.LoopBar) bool {
	return p.bars[bar.PatternBar(len(p.bars))][0].step == root
}

func lastNote(p pattern, bar clock.LoopBar) point {
	points := slices.DeleteFunc(slices.Clone(p.bars[bar.PatternBar(len(p.bars))]), func(each point) bool { return each.step == noStep })
	return points[len(points)-1]
}

func TestALoopAllocatesNothing(t *testing.T) {
	patterns := library(t, map[string]string{"rock/001-leads": leads})
	p := newPlayer(nobody{}, 2, patterns, nil, 0)
	now := time.Now()
	var data []byte
	for bar := range 2 {
		data = append(data, 0xF0, 0x7F, 0x7F, 3, 1, byte(bar+1), 0, 0xF7)
		data = append(data, song{1, []string{"Am", "F"}}.at(t, bar+1, 4).Message()...)
		data = append(data, song{1, []string{"Am", "F"}}.at(t, bar+2, 4).Message()...)
		data = append(data, strings.Repeat("\xF8", 96)...)
	}
	play := func() {
		for _, b := range data {
			now = now.Add(interval)
			p.Receive(now, b)
		}
	}
	play() // The first bar writes to the log.
	if count := testing.AllocsPerRun(10, play); count != 0 {
		t.Errorf("two bars allocated %v times", count)
	}
}
