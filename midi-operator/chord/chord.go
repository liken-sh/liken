// Package chord finds the chord that somebody holds on a keyboard.
package chord

// middleC divides the hands. A melody is above it.
const middleC = 60

// Keys are the keys that are down, by their MIDI note.
type Keys [128]bool

// A Chord is what a bass has to know. Bass and Root are pitch classes, from 0
// for C to 11 for B, and are the same unless the hand asked for another note at
// the bottom. The others are the half steps above Root.
type Chord struct {
	Bass, Root int
	Third      int // 4, 3, or the 5 of a sus4, and 0 without a third
	Fifth      int // 7, 6, or 8
	Seventh    int // 10, 11, or the 9 of a sixth, and 0 without either
}

// A shape is a chord without its root. bare has no fifth, as people leave it
// out of a seventh chord.
type shape struct {
	third, second, fifth, seventh int
	bare                          bool
}

// shapes has the simpler names first. When the lowest key doesn't decide, the
// first shape that fits does: Am7 before C6, and sus4 before sus2.
var shapes = []shape{
	{third: 4, fifth: 7}, {third: 3, fifth: 7}, {third: 3, fifth: 6}, {third: 4, fifth: 8},
	{third: 5, fifth: 7}, {second: 2, fifth: 7},
	{third: 4, fifth: 7, seventh: 10}, {third: 4, fifth: 7, seventh: 11},
	{third: 3, fifth: 7, seventh: 10}, {third: 3, fifth: 7, seventh: 11},
	{third: 3, fifth: 6, seventh: 10}, {third: 3, fifth: 6, seventh: 9},
	{third: 4, fifth: 8, seventh: 10}, {third: 4, fifth: 8, seventh: 11},
	{third: 5, fifth: 7, seventh: 10}, {second: 2, fifth: 7, seventh: 10},
	{third: 4, fifth: 7, seventh: 9}, {third: 3, fifth: 7, seventh: 9},
	{third: 4, fifth: 7, seventh: 10, bare: true}, {third: 4, fifth: 7, seventh: 11, bare: true},
	{third: 3, fifth: 7, seventh: 10, bare: true}, {third: 3, fifth: 7, seventh: 11, bare: true},
}

// triads is how many of the shapes, from the first one, have three notes with a
// third.
const triads = 4

func (s shape) intervals() []int {
	all := make([]int, 1, 5) // It begins with the root.
	for _, each := range []int{s.second, s.third, s.fifth, s.seventh} {
		if each != 0 && (each != s.fifth || !s.bare) {
			all = append(all, each)
		}
	}
	return all
}

// classes is a set of pitch classes, with a bit for each.
type classes uint16

func (c classes) has(class int) bool { return c&(1<<class) != 0 }

func (c classes) count() int {
	count := 0
	for class := range 12 {
		if c.has(class) {
			count++
		}
	}
	return count
}

// Notes is how many different notes the keys are. Octaves are the same note.
func (k *Keys) Notes() int {
	var all classes
	for key, down := range k {
		if down {
			all |= 1 << (key % 12)
		}
	}
	return all.count()
}

// Chord names what the keys mean, or returns false for a melody and for keys
// that are no chord.
func (k *Keys) Chord() (Chord, bool) {
	held := make([]int, 0, len(k))
	low := 0
	for key, down := range k {
		if down {
			held = append(held, key)
			if key < middleC {
				low++
			}
		}
	}
	// The left hand has a chord, and the right one plays over it.
	if low >= 3 {
		held = held[:low]
	}
	if len(held) == 0 {
		return Chord{}, false
	}
	var all, above classes
	for i, key := range held {
		all |= 1 << (key % 12)
		if i > 0 {
			above |= 1 << (key % 12)
		}
	}
	lowest := held[0] % 12
	alone := Chord{Bass: lowest, Root: lowest, Fifth: 7}
	// A left hand plays the bass when it's an octave or more below the rest.
	apart := len(held) > 1 && held[1]-held[0] >= 12
	if all.count() < 3 {
		if held[0] >= middleC {
			return Chord{}, false
		}
		if len(held) == 1 || apart {
			return alone, true
		}
		return pair(lowest, all), true
	}
	found, ok := name(all, lowest)
	if below, is := underMelody(held); is && (!ok || found.Root != below.Root) {
		return below, true
	}
	if ok {
		if apart {
			found.Bass = lowest
		}
		return found, true
	}
	if found, ok := name(above, held[1]%12); ok {
		found.Bass = lowest
		return found, true
	}
	return alone, apart && held[0] < middleC
}

// underMelody is the triad of the three lowest keys, when they lie together and
// the next key is more than a fourth above them. A chord of one hand never looks
// like that, so what is above is a melody, and gives the triad no other root.
func underMelody(held []int) (Chord, bool) {
	if len(held) < 4 || held[2]-held[0] >= 12 || held[3]-held[2] <= 5 {
		return Chord{}, false
	}
	var three classes
	for _, key := range held[:3] {
		three |= 1 << (key % 12)
	}
	for _, each := range shapes[:triads] {
		for root := range 12 {
			if each.of(root) == three {
				return each.chord(root), true
			}
		}
	}
	return Chord{}, false
}

// pair is the chord of two notes.
func pair(lowest int, both classes) Chord {
	interval := 0
	for each := range 12 {
		if each != 0 && both.has((lowest+each)%12) {
			interval = each
		}
	}
	root, third := lowest, 0
	switch interval {
	case 3, 4:
		third = interval
	case 5:
		root = lowest + 5
	case 8, 9: // a third, turned around
		root, third = lowest+interval, 12-interval
	}
	return Chord{Bass: root % 12, Root: root % 12, Third: third, Fifth: 7}
}

// name finds the shape of the notes. The lowest one is the root if it can be.
func name(notes classes, lowest int) (Chord, bool) {
	if found, ok := on(notes, lowest); ok {
		return found, true
	}
	// A ninth has a name only above its root. Below it, it's another bass.
	if ninth := (lowest + 2) % 12; notes.has(ninth) {
		if found, ok := on(notes&^(1<<ninth), lowest); ok {
			return found, true
		}
	}
	for _, each := range shapes {
		for root := range 12 {
			if each.of(root) == notes {
				return each.chord(root), true
			}
		}
	}
	return Chord{}, false
}

func on(notes classes, root int) (Chord, bool) {
	for _, each := range shapes {
		if each.of(root) == notes {
			return each.chord(root), true
		}
	}
	return Chord{}, false
}

func (s shape) of(root int) classes {
	var notes classes
	for _, interval := range s.intervals() {
		notes |= 1 << ((root + interval) % 12)
	}
	return notes
}

func (s shape) chord(root int) Chord {
	return Chord{Bass: root, Root: root, Third: s.third, Fifth: s.fifth, Seventh: s.seventh}
}
