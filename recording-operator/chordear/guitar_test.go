package chordear

import (
	"flag"
	"fmt"
	"math"
	"slices"
	"testing"
	"time"
)

var measure = flag.Bool("measure", false, "print how well the Ear hears a guitar alone")

// played by one hand on six strings, with the other one on the frets.
type guitarist struct {
	*band
	strings      [6][]float64 // what each string sounds like so far
	struck       []strike
	ring, bright float64
}

// strike is when the strings are struck, and what they are then: a chord, or one note alone.
type strike struct {
	at      float64
	chord   int // as in the filter, or noChord for a note alone
	seventh int // half steps above the root, or 0
}

func newGuitarist(seed uint64) *guitarist {
	g := &guitarist{band: newBand(seed)}
	g.cents = g.uniform(-0.1, 0.1)
	g.ring, g.bright = g.uniform(0.995, 0.9985), g.uniform(0.3, 0.8)
	return g
}

// pluckString plays a note on a string from a moment to another one. A string has one note at a
// time, and a hand that leaves it stops it.
func (g *guitarist) pluckString(number, note int, from, to, loud float64) {
	first := int(from * earRate)
	line := &g.strings[number]
	for i := range (*line)[min(first, len(*line)):] {
		(*line)[first+i] *= math.Exp(-float64(i) / 60)
	}
	sound := g.pluck(float64(note)+g.NormFloat64()*0.03, int((to-from)*earRate)+240, g.ring, g.bright)
	for i := range 240 {
		sound[len(sound)-1-i] *= float64(i) / 240
	}
	if more := first + len(sound) - len(*line); more > 0 {
		*line = append(*line, make([]float64, more)...)
	}
	add(*line, sound, first, loud)
}

// hold is where the fingers are for a chord: the note of each string, or 0 for one that's silent.
func (g *guitarist) hold(chord, seventh int) (out [6]int) {
	root, third := chord%12, 4-chord/12
	steps := []int{0, third, 7}
	if seventh > 0 {
		steps = append(steps, seventh)
	}
	for { // until every note of the chord has a string
		capo, begun := g.IntN(6), g.IntN(2)
		out = [6]int{}
		has := map[int]bool{}
		for number, open := range []int{40, 45, 50, 55, 59, 64} {
			var can []int
			for fret := range 4 {
				step := (open + capo + fret - root + 12) % 12
				if slices.Contains(steps, step) && (len(has) > 0 || step == 0 && number >= begun) {
					can = append(can, open+capo+fret)
				}
			}
			if len(can) > 0 {
				out[number] = pick(g.band, can...)
				has[(out[number]-root)%12] = true
			}
		}
		if len(has) == len(steps) {
			return out
		}
	}
}

// strum strikes all strings of a chord within a few hundredths of a second.
func (g *guitarist) strum(held [6]int, at, to float64, up bool) {
	apart, loud := g.uniform(0.003, 0.012), g.uniform(0.6, 1)
	for i := range held {
		number := i
		if up {
			number = 5 - i
		}
		if held[number] > 0 {
			g.pluckString(number, held[number], at+float64(i)*apart, to, loud*g.uniform(0.7, 1))
		}
	}
}

// chordSong strums or picks chords, each for one or two bars of a tempo.
func (g *guitarist) chordSong(count int, picked, sevenths bool) {
	beat := 60 / g.uniform(70, 140)
	key, inKey, at := g.IntN(12), -1, 0.5
	for range count {
		for before := inKey; inKey == before; {
			inKey = g.weighted(usual[:])
		}
		chord, seventh := (inKey%12+key)%12+inKey/12*12, 0
		if sevenths && g.Float64() < 0.6 {
			seventh = 10
			if inKey < 12 && inKey != 7 && g.Float64() < 0.7 {
				seventh = 11
			}
		}
		g.struck = append(g.struck, strike{at, chord, seventh})
		held, beats := g.hold(chord, seventh), pick(g.band, 2, 4, 4)
		end := at + float64(beats)*beat
		var sounding []int
		for number, note := range held {
			if note > 0 {
				sounding = append(sounding, number)
			}
		}
		for eighth := range 2 * beats {
			now := at + float64(eighth)*beat/2
			switch {
			case picked:
				// The thumb begins on the lowest string, and the fingers follow.
				number := sounding[0]
				if eighth > 0 {
					number = sounding[(eighth*2+eighth/4)%len(sounding)]
				}
				g.pluckString(number, held[number], now, end, g.uniform(0.6, 1))
			case eighth%2 == 0 || g.Float64() < 0.5:
				g.strum(held, now, end, eighth%2 == 1)
			}
		}
		at = end
	}
	g.struck = append(g.struck, strike{at, noChord, 0})
}

// melody plays notes of a scale, one after the other.
func (g *guitarist) melody(count int) {
	key, step, at := g.IntN(12), 10+g.IntN(5), 0.5
	pace := g.uniform(0.2, 0.7)
	for range count {
		step = max(0, min(20, step+pick(g.band, -2, -1, -1, 1, 1, 2, 3, -3)))
		note := 40 + key + step/7*12 + []int{0, 2, 4, 5, 7, 9, 11}[step%7]
		for note > 76 {
			note -= 12
		}
		length := pace * float64(pick(g.band, 1, 1, 2))
		number := max(0, min(5, (note-40)/5))
		g.pluckString(number, note, at, at+length, g.uniform(0.6, 1))
		g.struck = append(g.struck, strike{at, noChord, 0})
		at += length
	}
	g.struck = append(g.struck, strike{at, noChord, 0})
}

// sound is what a microphone in front of the guitar hears.
func (g *guitarist) sound() []float32 {
	var out []float64
	for _, line := range g.strings {
		if more := len(line) - len(out); more > 0 {
			out = append(out, make([]float64, more)...)
		}
		add(out, line, 0, 1)
	}
	var most float64
	for i := range out {
		out[i] += g.NormFloat64() * 3e-4
		most = max(most, math.Abs(out[i]))
	}
	sound := make([]float32, len(out))
	for i := range out {
		sound[i] = float32(out[i] / most * 0.5)
	}
	return sound
}

// marks is how well the Ear heard a guitar.
type marks struct {
	changes                                  int
	delays                                   []time.Duration // from a strike with a new chord to its root
	looks, rootRight, nameRight, bare, blank int             // from 0.35 s after a new chord on
	sure, sureWrong                          int
	names                                    int // other roots, one after the other
	alone, aloneNamed, aloneSure             int // tenths of a second with one note alone
}

func (m *marks) within(d time.Duration) float64 {
	count := 0
	for _, delay := range m.delays {
		if delay <= d {
			count++
		}
	}
	return share(count, m.changes)
}

func share(part, of int) float64 { return 100 * float64(part) / float64(max(of, 1)) }

func (m *marks) String() string {
	slices.Sort(m.delays)
	median := time.Duration(0)
	if len(m.delays) > 0 {
		median = m.delays[len(m.delays)/2]
	}
	return fmt.Sprintf("%3d changes, %d names, median %v, within .35 s %.0f%%, .5 s %.0f%%, .8 s %.0f%% | root right %.1f%%, name %.1f%%, 5 %.1f%%, nothing %.1f%% | sure %.0f%%, of that wrong %.1f%% | a note alone: named %.1f%%, sure %.1f%%",
		m.changes, m.names, median, m.within(350*time.Millisecond), m.within(500*time.Millisecond), m.within(800*time.Millisecond),
		share(m.rootRight, m.looks), share(m.nameRight, m.looks), share(m.bare, m.looks), share(m.blank, m.looks),
		share(m.sure, m.looks), share(m.sureWrong, m.sure), share(m.aloneNamed, m.alone), share(m.aloneSure, m.alone))
}

// follow plays a guitar to the Ear, looks at each hundredth of a second, and marks what it reads.
func (m *marks) follow(ear *Ear, sound []float32, struck []strike) {
	const look = earRate / 100
	var s State
	at, found, last := -1, true, -1
	for begin := 0; begin+look <= len(sound); begin += look {
		ear.Hear(sound[begin : begin+look])
		ear.At(ear.Heard(), &s)
		now := ear.Heard().Seconds()
		if s.Sounds && s.Now.Chord.Root != last {
			last = s.Now.Chord.Root
			m.names++
		}
		for at+1 < len(struck) && struck[at+1].at <= now {
			at++
			if found = struck[at].chord == noChord; !found {
				m.changes++
			}
		}
		if at < 0 || at == len(struck)-1 {
			continue
		}
		since, chord := now-struck[at].at, struck[at].chord
		if chord == noChord {
			if since > 0.25 {
				m.alone++
				if s.Sounds {
					m.aloneNamed++
					if s.Now.Sure {
						m.aloneSure++
					}
				}
			}
			continue
		}
		third := Major
		if chord >= 12 {
			third = Minor
		}
		root := s.Sounds && s.Now.Chord.Root == chord%12
		if root && !found {
			found = true
			m.delays = append(m.delays, time.Duration(since*1000)*time.Millisecond)
		}
		if since < 0.35 {
			continue
		}
		m.looks++
		if !s.Sounds {
			m.blank++
		}
		if root {
			m.rootRight++
			if s.Now.Chord.Third == third {
				m.nameRight++
			} else if s.Now.Chord.Third == NoThird {
				m.bare++
			}
		}
		if s.Sounds && s.Now.Sure {
			m.sure++
			if !root || s.Now.Chord.Third != NoThird && s.Now.Chord.Third != third {
				m.sureWrong++
			}
		}
	}
}

func TestMeasureAGuitar(t *testing.T) {
	if !*measure {
		t.Skip("it runs with -measure")
	}
	for name, play := range map[string]func(*guitarist){
		"strummed":           func(g *guitarist) { g.chordSong(16, false, false) },
		"picked":             func(g *guitarist) { g.chordSong(16, true, false) },
		"strummed, sevenths": func(g *guitarist) { g.chordSong(16, false, true) },
		"picked, sevenths":   func(g *guitarist) { g.chordSong(16, true, true) },
		"chord after melody": func(g *guitarist) { g.afterMelody() },
		"one note at a time": func(g *guitarist) { g.melody(60) },
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			var m marks
			for seed := range uint64(20) {
				g := newGuitarist(1000 + seed)
				play(g)
				m.follow(listens(t, earRate), g.sound(), g.struck)
			}
			fmt.Printf("%-20s %s\n", name, &m)
		})
	}
}

// afterMelody plays some notes one after the other, and then a chord.
func (g *guitarist) afterMelody() {
	g.melody(8)
	at := g.struck[len(g.struck)-1].at
	g.struck = g.struck[:len(g.struck)-1]
	chord := g.IntN(24)
	g.strum(g.hold(chord, 0), at, at+1.5, false)
	g.struck = append(g.struck, strike{at, chord, 0}, strike{at + 1.5, noChord, 0})
}

// heardFrom is the marks of some made-up guitars at a level in decibels.
func heardFrom(t *testing.T, guitars int, level float64, play func(*guitarist)) *marks {
	t.Helper()
	var m marks
	for seed := range uint64(guitars) {
		g := newGuitarist(2000 + seed)
		play(g)
		sound := g.sound()
		for i := range sound {
			sound[i] *= float32(math.Pow(10, level/20))
		}
		m.follow(listens(t, earRate), sound, g.struck)
	}
	return &m
}

// Somebody who plays a guitar alone sees the new chord while the strum is still in the ear, at any
// level of the input.
func TestAGuitarAloneHasItsNameSoonAfterTheStrum(t *testing.T) {
	if testing.Short() {
		t.Skip("only numbers, which the race detector makes slow")
	}
	t.Parallel()
	strummed := func(g *guitarist) { g.chordSong(10, false, false) }
	picked := func(g *guitarist) { g.chordSong(10, true, false) }
	for name, c := range map[string]struct {
		play             func(*guitarist)
		level            float64
		soon, right, lie float64 // percent: within 0.35 s, the root from then on, and wrong ones that are sure
	}{
		"strummed":           {strummed, 0, 85, 90, 6},
		"strummed, at +20dB": {strummed, 20, 85, 90, 6},
		"strummed, at -20dB": {strummed, -20, 85, 90, 6},
		"picked":             {picked, 0, 70, 75, 10},
		"picked, at +20dB":   {picked, 20, 70, 75, 10},
		"picked, at -20dB":   {picked, -20, 70, 75, 10},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			m := heardFrom(t, 4, c.level, c.play)
			if m.within(350*time.Millisecond) < c.soon || share(m.rootRight, m.looks) < c.right || share(m.sureWrong, m.sure) > c.lie {
				t.Errorf("%s; want at least %.0f%% within .35 s, %.0f%% of the roots right, and at most %.0f%% of the sure ones wrong", m, c.soon, c.right, c.lie)
			}
		})
	}
}

// A melody, or a string that somebody tunes, belongs to the tuner.
func TestOneNoteAtATimeIsNoChord(t *testing.T) {
	if testing.Short() {
		t.Skip("only numbers, which the race detector makes slow")
	}
	t.Parallel()
	for _, level := range []float64{0, 20, -20} {
		t.Run(fmt.Sprintf("%+.0fdB", level), func(t *testing.T) {
			t.Parallel()
			m := heardFrom(t, 4, level, func(g *guitarist) { g.melody(40) })
			if named := share(m.aloneNamed, m.alone); named > 20 || share(m.aloneSure, m.alone) > 1 {
				t.Errorf("%s; want names for at most 20%% of the time, and hardly a sure one", m)
			}
		})
	}
}

func TestAChordAfterAMelodyIsThereAtOnce(t *testing.T) {
	if testing.Short() {
		t.Skip("only numbers, which the race detector makes slow")
	}
	t.Parallel()
	m := heardFrom(t, 20, 0, func(g *guitarist) { g.afterMelody() })
	if m.within(350*time.Millisecond) < 75 {
		t.Errorf("%s; want 75%% of the chords within .35 s", m)
	}
}

// In a band, a drum or a voice is often what was struck, over a chord that stays. After some of
// these, their strikes don't make the name jump any more.
func TestWhatIsStruckOverAChordDoesNotMakeTheNameJump(t *testing.T) {
	t.Parallel()
	const seconds = 40
	b := newBand(5)
	chord, struck := make([]float64, seconds*earRate), make([]float64, seconds*earRate)
	for _, note := range []int{48, 60, 64, 67} { // C
		for i := range chord {
			chord[i] += math.Sin(2*math.Pi*440*math.Pow(2, float64(note-69)/12)*float64(i)/earRate) / 4
		}
	}
	for at := 1.0; at < seconds-1; at += 0.8 {
		root := pick(b, 50, 53, 54, 56, 58)
		for _, note := range []int{root, root + 7, root + 12} {
			add(struck, b.pluck(float64(note), earRate*3/10, 0.99, 0.6), int(at*earRate), 2)
		}
	}
	none := make([]float64, len(chord))
	ear := listens(t, earRate)
	var s State
	var others, looks int
	for left := b.mix(chord, struck, none, none); len(left) >= earRate/50; left = left[earRate/50:] {
		ear.Hear(left[:earRate/50])
		if ear.At(ear.Heard(), &s); ear.Heard() > 10*time.Second {
			looks++
			if s.Sounds && s.Now.Chord.Root != 0 {
				others++
			}
		}
	}
	if others*20 > looks {
		t.Errorf("another root than C in %d of %d looks, want at most 1 of 20", others, looks)
	}
}
