package main

import (
	"slices"
	"testing"
	"testing/synctest"
	"time"
)

// attacksFrom are the notes from a time on that a synthesizer with legato
// plays, and beginsFrom the ones that the bass sent.
func (r *room) attacksFrom(from time.Duration) int {
	return len(slices.DeleteFunc(slices.Clone(r.synth.attacks), func(at time.Duration) bool { return at < from }))
}

func (r *room) beginsFrom(from time.Duration) int {
	return len(slices.DeleteFunc(slices.Clone(r.heard), func(m message) bool { return m.velocity == 0 || m.at < from }))
}

// The cable loses one end of a note in the second bar.
func TestALostEndSilencesNoMoreThanItsBar(t *testing.T) {
	patterns, err := loadPatterns("patterns")
	if err != nil {
		t.Fatal(err)
	}
	plays := map[string]func(r *room, first, last, beats, unit int){
		"under a hand": (*room).bars,
		"on a loop": func(r *room, first, last, beats, unit int) {
			r.loop(song{1, []string{"Am", "F", "C G", "E"}}, first, last, beats, unit)
		},
	}
	for name, play := range plays {
		for _, p := range patterns {
			t.Run(p.name+" "+name, func(t *testing.T) {
				synctest.Test(t, func(t *testing.T) {
					r := newRoom(t, []pattern{p}, 0)
					r.press(0, cMajor...)
					time.Sleep(100 * ms)
					play(r, 1, 1, p.beats, p.unit)
					r.synth.loses = r.synth.ends + 1
					play(r, 2, 2, p.beats, p.unit)
					after := time.Since(r.started)
					play(r, 3, 2+len(p.bars), p.beats, p.unit)
					if got, want := r.attacksFrom(after), r.beginsFrom(after); got != want || want == 0 {
						t.Errorf("%d of %d notes sounded after the bar of the lost end", got, want)
					}
					r.close()
				})
			})
		}
	}
}

// The bar line is at 2400 ms, and a note ends a tick before it. All Notes Off
// takes a millisecond on a MIDI cable, so it goes with the end of the note.
func TestWhenTheBassSendsAllNotesOff(t *testing.T) {
	cases := []struct {
		name, pattern string
		play          func(*room)
		want          []time.Duration
	}{
		{"after the last note of each bar", walk, func(r *room) { r.bars(1, 2, 4, 4) }, []time.Duration{2375 * ms, 4775 * ms}},
		{"after a note of a whole bar", whole, func(r *room) { r.bars(1, 2, 4, 4) }, []time.Duration{2375 * ms, 4775 * ms}},
		{"not in a bar without notes", halves + "bar 2\nroot ....\n", func(r *room) { r.bars(1, 3, 4, 4) }, []time.Duration{2375 * ms, 7175 * ms}},
		{"once at Stop", whole, func(r *room) {
			r.bars(1, 1, 4, 4)
			r.ticks(30)
			r.send(0xFC)
			r.send(0xFC)
		}, []time.Duration{2375 * ms, 3150 * ms}},
		{"not at a Stop in silence", "tempo 100\nbar 1\nroot 8...\n", func(r *room) {
			r.bars(1, 1, 4, 4)
			r.send(0xFC)
		}, []time.Duration{575 * ms}},
		{"at the next rest after a bar that was cut short", walk, func(r *room) {
			r.send(0xF0, 0x7F, 0x7F, 3, 1, 1, 0, 0xF7)
			r.ticks(10)
			r.bars(2, 2, 4, 4)
		}, []time.Duration{825 * ms, 2625 * ms}},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			patterns := library(t, map[string]string{"rock/001-one": c.pattern})
			synctest.Test(t, func(t *testing.T) {
				r := newRoom(t, patterns, 0)
				r.keyboard.Write(messages(0x90, 100, cMajor))
				c.play(r)
				got := slices.Clone(r.synth.cleared)
				r.close()
				if !slices.Equal(got, c.want) {
					t.Errorf("All Notes Off came at %v, want %v", got, c.want)
				}
			})
		})
	}
}
