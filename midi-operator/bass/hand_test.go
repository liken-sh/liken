package main

import (
	"fmt"
	"slices"
	"testing"
	"time"
)

// A pianist plays on a hand without a clock. Each call is at a time of its own,
// after waiting.
type pianist struct {
	hand
	at time.Time
}

func newPianist() *pianist {
	return &pianist{hand: hand{channel: anyChannel}, at: time.Unix(1000, 0)}
}

func (p *pianist) wait(d time.Duration) { p.at = p.at.Add(d) }

func (p *pianist) press(keys ...int) { p.send(0x90, 100, keys) }
func (p *pianist) lift(keys ...int)  { p.send(0x80, 0, keys) }

func (p *pianist) send(status, velocity byte, keys []int) {
	for _, key := range keys {
		for _, b := range []byte{status, byte(key), velocity} {
			p.receive(p.at, b)
		}
	}
}

// root is the root and the bass of the chord now, as the bass would play them.
func (p *pianist) root() [2]int {
	found, known := p.chord(p.at)
	if !known {
		return [2]int{-1, -1}
	}
	return [2]int{found.Root, found.Bass}
}

// The major and minor triads on the white keys, by their root.
var triads = map[int][]int{0: {0, 4, 7}, 2: {2, 5, 9}, 4: {4, 7, 11}, 5: {5, 9, 0}, 7: {7, 11, 2}, 9: {9, 0, 4}}

// A voicing is a way to hold a triad.
type voicing struct {
	root int // or -1 for the one that the keys have without a melody
	keys []int
}

func (v voicing) top() int { return v.keys[len(v.keys)-1] }

// voicings are all close positions of the triads whose lowest key is in the
// range. With a pedal, the left hand holds that key as well, and the chord can
// have another root.
func voicings(from, to, pedal int) []voicing {
	var all []voicing
	for root, notes := range triads {
		for low := from; low <= to; low++ {
			v := voicing{root: root}
			for key := low; len(v.keys) < 3; key++ {
				if slices.Contains(notes, key%12) {
					v.keys = append(v.keys, key)
				}
			}
			if v.keys[0] != low {
				continue
			}
			if pedal != 0 {
				v.root, v.keys = -1, append([]int{pedal}, v.keys...)
			}
			all = append(all, v)
		}
	}
	return all
}

// Each melody has two notes, up to 14 half steps above a chord that stays down,
// with every pair of notes. Some of them name another chord with the keys below.
func TestAMelodyAboveAHeldChordMovesNoRoot(t *testing.T) {
	cases := []struct {
		name string
		held []voicing
	}{
		{"near middle C", voicings(53, 67, 0)},
		{"low in the left hand", voicings(36, 52, 0)},
		{"over a C in the left hand", voicings(55, 66, 36)},
		{"over a D in the left hand", voicings(55, 66, 38)},
	}
	for _, c := range cases {
		for _, legato := range []bool{false, true} {
			t.Run(fmt.Sprintf("%s, legato %v", c.name, legato), func(t *testing.T) {
				t.Parallel()
				moved := 0
				for _, v := range c.held {
					for pair := range 14 * 14 {
						first, second := v.top()+1+pair/14, v.top()+1+pair%14
						if left := melody(v, first, second, legato); left != "" {
							if moved++; moved <= 5 {
								t.Errorf("%v held, melody %d %d: %s", v.keys, first, second, left)
							}
						}
					}
				}
				if moved > 0 {
					t.Errorf("the bass left the root in %d of %d melodies", moved, len(c.held)*14*14)
				}
			})
		}
	}
}

// melody holds the chord, plays two notes above it, and says where the bass
// left its root.
func melody(v voicing, first, second int, legato bool) string {
	p := newPianist()
	p.press(v.keys...)
	p.wait(100 * ms)
	want := p.root()
	if v.root >= 0 && want != [2]int{v.root, v.root} {
		return fmt.Sprintf("the chord itself is %v", want)
	}
	steps := []func(){func() { p.press(first) }, func() { p.lift(first) }, func() { p.press(second) }, func() { p.lift(second) }}
	if legato && first != second {
		steps[1], steps[2] = steps[2], steps[1]
	}
	for i, step := range steps {
		p.wait(200 * ms)
		step()
		p.wait(100 * ms)
		if got := p.root(); got != want {
			return fmt.Sprintf("after step %d root and bass are %v, want %v", i+1, got, want)
		}
	}
	return ""
}

// A melody often has a note on the beat, together with the chord. More than a
// fourth above the chord, it's no part of it.
func TestAMelodyNoteThatComesWithTheChord(t *testing.T) {
	for _, v := range voicings(53, 67, 0) {
		t.Run(fmt.Sprint(v.keys), func(t *testing.T) {
			for note := v.top() + 6; note <= v.top()+19; note++ {
				p := newPianist()
				p.press(append([]int{note}, v.keys...)...)
				p.wait(100 * ms)
				if got := p.root(); got != [2]int{v.root, v.root} {
					t.Errorf("with %d root and bass are %v, want %d", note, got, v.root)
				}
			}
		})
	}
}

// Up to a fourth above the chord, a melody note that comes with it can be a
// ninth or an eleventh. These notes make no seventh chord with the triad, which
// would be another name for the same keys.
func TestAMelodyNoteCloseAboveTheChordThatComesWithIt(t *testing.T) {
	cases := []struct {
		name string
		keys []int
		root int
	}{
		{"C on its third, with a D", []int{64, 67, 72, 74}, 0},
		{"C on its third, with an F", []int{64, 67, 72, 77}, 0},
		{"C on its fifth, with an F", []int{55, 60, 64, 65}, 0},
		{"G on its third, with an A", []int{59, 62, 67, 69}, 7},
		{"G on its third, with a C", []int{59, 62, 67, 72}, 7},
		{"F on its fifth, with a B flat", []int{60, 65, 69, 70}, 5},
		{"A minor on its third, with a B", []int{60, 64, 69, 71}, 9},
		{"A minor on its third, with a D", []int{60, 64, 69, 74}, 9},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			p := newPianist()
			p.press(c.keys...)
			p.wait(100 * ms)
			if got := p.root(); got != [2]int{c.root, c.root} {
				t.Errorf("%v: root and bass are %v, want %d", c.keys, got, c.root)
			}
		})
	}
}

// A chord that somebody rolls up has the root of all its notes. The first three
// can have a name of their own.
func TestAChordThatIsRolledUpSlowly(t *testing.T) {
	cases := []struct {
		name string
		keys []int
		root int
	}{
		{"G7 on its third", []int{59, 62, 65, 67}, 7},
		{"C7 on its third", []int{64, 67, 70, 72}, 0},
		{"C major 7 on its third", []int{64, 67, 71, 72}, 0},
		{"G7 on its root", []int{55, 59, 62, 65}, 7},
	}
	for _, c := range cases {
		for _, gaps := range [][3]time.Duration{{10 * ms, 10 * ms, 10 * ms}, {45 * ms, 45 * ms, 45 * ms}, {30 * ms, 40 * ms, 70 * ms}, {100 * ms, 100 * ms, 100 * ms}} {
			t.Run(fmt.Sprintf("%s, %v apart", c.name, gaps), func(t *testing.T) {
				p := newPianist()
				p.press(c.keys[0])
				for i, gap := range gaps {
					p.wait(gap)
					p.press(c.keys[i+1])
				}
				p.wait(100 * ms)
				if got := p.root(); got != [2]int{c.root, c.root} {
					t.Errorf("root and bass are %v, want %d", got, c.root)
				}
			})
		}
	}
}

// A melody note above a chord moves no root, also when it comes so soon that it
// could be the next key of a roll, and nobody has asked for the chord yet.
func TestAMelodyNoteSoonAfterTheChord(t *testing.T) {
	cases := []struct {
		name       string
		gap, after time.Duration
	}{
		{"a chord whose keys go down together", 0, 60 * ms},
		{"one whose keys are a little apart", 8 * ms, 60 * ms},
		{"one whose keys are 17 ms apart", 17 * ms, 110 * ms},
		{"one whose keys are 25 ms apart", 25 * ms, 60 * ms},
		{"one whose keys are 35 ms apart", 35 * ms, 75 * ms},
		{"a quick roll", 45 * ms, 110 * ms},
		{"a slow roll", 100 * ms, rolling + 10*ms},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			for _, v := range voicings(53, 67, 0) {
				for note := v.top() + 1; note <= v.top()+14; note++ {
					p := newPianist()
					for _, key := range v.keys {
						p.wait(c.gap)
						p.press(key)
					}
					p.wait(c.after)
					p.press(note)
					p.wait(100 * ms)
					if got := p.root(); got != [2]int{v.root, v.root} {
						t.Errorf("%v, and then %d: root and bass are %v, want %d", v.keys, note, got, v.root)
					}
				}
			}
		})
	}
}

// The hand moves to a chord with one or two fingers, or puts one down after a low
// key, and a melody follows soon.
func TestAMelodyNoteSoonAfterAMove(t *testing.T) {
	cases := []struct {
		name             string
		held, up, struck []int
		note             int
		want             [2]int
	}{
		{"Csus4 to C with one finger, and an A", []int{55, 60, 65}, []int{65}, []int{64}, 69, [2]int{0, 0}},
		{"G to C with two fingers, and an A", []int{55, 59, 62}, []int{59, 62}, []int{60, 64}, 69, [2]int{0, 0}},
		{"a low E, then C, and an A", []int{52}, nil, []int{60, 64, 67}, 69, [2]int{0, 0}},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			p := newPianist()
			p.press(c.held...)
			p.wait(125 * ms)
			p.lift(c.up...)
			p.press(c.struck...)
			p.wait(110 * ms)
			p.press(c.note)
			p.wait(100 * ms)
			if got := p.root(); got != c.want {
				t.Errorf("root and bass are %v, want %v", got, c.want)
			}
		})
	}
}

// The keys go down and up at 0 ms, 500 ms, and so on, and the root and the bass
// are read after each step.
func TestTheChordOfAHand(t *testing.T) {
	type step struct {
		up, down []int
		overlap  time.Duration // how long after down the other keys go up
		want     [2]int
	}
	c, e, f, g, a, d := [2]int{0, 0}, [2]int{4, 4}, [2]int{5, 5}, [2]int{7, 7}, [2]int{9, 9}, [2]int{2, 2}
	cases := []struct {
		name  string
		steps []step
	}{
		{"C to A minor with one finger", []step{
			{down: []int{60, 64, 67}, want: c}, {down: []int{69}, up: []int{67}, overlap: 60 * ms, want: a}}},
		{"C to A minor low in the left hand", []step{
			{down: []int{48, 52, 55}, want: c}, {down: []int{57}, up: []int{55}, overlap: 60 * ms, want: a}}},
		{"C to E minor with one finger", []step{
			{down: []int{60, 64, 67}, want: c}, {down: []int{59}, up: []int{60}, overlap: 60 * ms, want: e}}},
		{"another inversion, and then a melody", []step{
			{down: []int{60, 64, 67}, want: c}, {down: []int{64, 67, 72}, up: []int{60, 64, 67}, want: c},
			{down: []int{74}, want: c}}},
		{"another inversion above the last one, and then a melody", []step{
			{down: []int{52, 55, 60}, want: c}, {down: []int{64, 67, 72}, up: []int{52, 55, 60}, overlap: 200 * ms, want: c},
			{down: []int{74}, want: c}}},
		{"a chord above the last one, which goes up late", []step{
			{down: []int{60, 64, 67}, want: c}, {down: []int{69, 72, 76}, up: []int{60, 64, 67}, overlap: 250 * ms, want: a}}},
		{"D minor above C, which goes up late", []step{
			{down: []int{48, 52, 55}, want: c}, {down: []int{62, 65, 69}, up: []int{48, 52, 55}, overlap: 250 * ms, want: d}}},
		{"C to F with two fingers that leave late", []step{
			{down: []int{60, 64, 67}, want: c}, {down: []int{65, 69}, up: []int{64, 67}, overlap: 250 * ms, want: f}}},
		{"a low note that comes after the chord", []step{
			{down: []int{60, 64, 67}, want: c}, {down: []int{38}, want: [2]int{0, 2}}}},
		{"a low note that comes after the chord and a melody", []step{
			{down: []int{64, 67, 72}, want: c}, {down: []int{83}, want: c}, {down: []int{38}, up: []int{83}, want: [2]int{0, 2}}}},
		{"a melody note together with the chord, and others after it", []step{
			{down: []int{64, 67, 72, 83}, want: c}, {down: []int{74}, up: []int{83}, want: c}}},
		{"chords over a low note that stays", []step{
			{down: []int{36, 60, 64, 67}, want: c}, {down: []int{65, 69}, up: []int{64, 67}, want: [2]int{5, 0}},
			{down: []int{59, 62, 67}, up: []int{60, 65, 69}, want: [2]int{7, 0}}}},
		{"G from its fingers, one after the other", []step{
			{down: []int{55}, want: g}, {down: []int{59}, want: g}, {down: []int{62}, want: g}}},
		{"C from its third up, one after the other", []step{
			{down: []int{52}, want: e}, {down: []int{55}, want: e}, {down: []int{60}, want: c}}},
	}
	for _, k := range cases {
		t.Run(k.name, func(t *testing.T) {
			p := newPianist()
			for i, s := range k.steps {
				if s.overlap == 0 {
					p.lift(s.up...)
					p.wait(5 * ms)
				}
				p.press(s.down...)
				if s.overlap != 0 {
					p.wait(s.overlap)
					p.lift(s.up...)
				}
				p.wait(500 * ms)
				if got := p.root(); got != s.want {
					t.Errorf("after step %d root and bass are %v, want %v", i, got, s.want)
				}
			}
		})
	}
}

// The chord goes up a moment after a melody key went down, in each order of
// its fingers.
func TestAChordThatIsLetGoUnderAMelody(t *testing.T) {
	for _, note := range []int{74, 76, 77, 79, 81, 83} {
		for _, order := range [][]int{{60, 64, 67}, {67, 64, 60}, {64, 60, 67}} {
			t.Run(fmt.Sprint(note, order), func(t *testing.T) {
				p := newPianist()
				p.press(60, 64, 67)
				p.wait(2 * time.Second)
				p.press(note)
				for _, key := range order {
					p.wait(30 * ms)
					p.lift(key)
					if got := p.root(); got != [2]int{0, 0} {
						t.Errorf("without %d root and bass are %v, want C", key, got)
					}
				}
			})
		}
	}
}
