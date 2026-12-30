package chord

import (
	"fmt"
	"strings"
	"testing"
)

var names = []string{"C", "C#", "D", "D#", "E", "F", "F#", "G", "G#", "A", "A#", "B"}

// keys holds the keys that a text such as "C3 E3 G3" names. C4 is middle C.
func keys(t *testing.T, text string) *Keys {
	t.Helper()
	var held Keys
	for _, word := range strings.Fields(text) {
		octave := int(word[len(word)-1] - '0')
		found := false
		for class, name := range names {
			if name == word[:len(word)-1] {
				held[12*(octave+1)+class], found = true, true
			}
		}
		if !found {
			t.Fatalf("there's no key %q", word)
		}
	}
	return &held
}

// show writes a chord as its root, its intervals, and the bass when that isn't
// the root.
func show(c Chord) string {
	text := fmt.Sprintf("%s %d %d %d", names[c.Root], c.Third, c.Fifth, c.Seventh)
	if c.Bass != c.Root {
		text += " over " + names[c.Bass]
	}
	return text
}

func TestTheChordsOfAHand(t *testing.T) {
	cases := []struct{ name, keys, want string }{
		{"major", "C3 E3 G3", "C 4 7 0"},
		{"minor", "A3 C4 E4", "A 3 7 0"},
		{"diminished", "B3 D4 F4", "B 3 6 0"},
		{"augmented", "C4 E4 G#4", "C 4 8 0"},
		{"sus2", "D4 E4 A4", "D 0 7 0"},
		{"sus4", "D4 G4 A4", "D 5 7 0"},
		{"seventh", "G3 B3 D4 F4", "G 4 7 10"},
		{"major seventh", "C4 E4 G4 B4", "C 4 7 11"},
		{"minor seventh", "A3 C4 E4 G4", "A 3 7 10"},
		{"minor with a major seventh", "A3 C4 E4 G#4", "A 3 7 11"},
		{"half diminished", "B3 D4 F4 A4", "B 3 6 10"},
		{"diminished seventh", "B3 D4 F4 G#4", "B 3 6 9"},
		{"seventh without its fifth", "C4 E4 A#4", "C 4 7 10"},
		{"minor seventh without its fifth", "D4 F4 C5", "D 3 7 10"},
		{"7sus4", "G3 C4 D4 F4", "G 5 7 10"},
		{"minor sixth", "D4 F4 A4 B4", "D 3 7 9"},
		{"ninth on its root", "C4 E4 G4 A#4 D5", "C 4 7 10"},
		{"an added ninth on its root", "C4 D4 E4 G4", "C 4 7 0"},
		{"one that is spread over two hands", "C2 G2 E4 C5", "C 4 7 0"},

		{"first inversion", "E4 G4 C5", "C 4 7 0"},
		{"second inversion", "G3 C4 E4", "C 4 7 0"},
		{"minor, first inversion", "C4 E4 A4", "A 3 7 0"},
		{"G with the B at the bottom", "B3 D4 G4", "G 4 7 0"},
		{"a seventh at the bottom", "F3 G3 B3 D4", "G 4 7 10"},
		{"minor seventh, turned around", "E4 G4 A4 C5", "A 3 7 10"},
		{"sus4, turned around", "G3 C4 F4", "C 5 7 0"},

		{"C6 with C at the bottom", "C4 E4 G4 A4", "C 4 7 9"},
		{"the same keys with A at the bottom", "A3 C4 E4 G4", "A 3 7 10"},
		{"Csus2", "C4 D4 G4", "C 0 7 0"},
		{"the same keys with G at the bottom", "G3 C4 D4", "G 5 7 0"},

		{"C over D", "D3 C4 E4 G4", "C 4 7 0 over D"},
		{"F over G", "G3 A3 C4 F4", "F 4 7 0 over G"},
		{"G with a left hand on B", "B1 D4 G4 B4", "G 4 7 0 over B"},
		{"C7 with a left hand on Bb", "A#1 C4 E4 G4", "C 4 7 10 over A#"},
		{"no chord, over a left hand", "F2 E4 F#4 G4", "F 0 7 0"},

		{"a fifth", "A2 E3", "A 0 7 0"},
		{"a fourth", "G3 C4", "C 0 7 0"},
		{"a major third", "C3 E3", "C 4 7 0"},
		{"a minor third", "A3 C4", "A 3 7 0"},
		{"a minor sixth", "E3 C4", "C 4 7 0"},
		{"a major sixth", "C3 A3", "A 3 7 0"},
		{"a second", "C3 D3", "C 0 7 0"},
		{"a fifth and its octave", "A2 E3 A3", "A 0 7 0"},
		{"a root under a melody", "F2 C5", "F 0 7 0"},
		{"one low key", "E2", "E 0 7 0"},
		{"an octave", "E2 E3", "E 0 7 0"},
		{"the key below middle C", "B3", "B 0 7 0"},

		{"a chord under a melody", "C3 E3 G3 F4", "C 4 7 0"},
		{"A minor under a high G", "C4 E4 A4 G5", "A 3 7 0"},
		{"C under a high D", "E4 G4 C5 D6", "C 4 7 0"},
		{"C under a high B, which adds to it", "E4 G4 C5 B5", "C 4 7 11"},
		{"A minor 7 with its keys together", "G3 C4 E4 A4", "A 3 7 10"},
		{"a chord under a melody of two notes", "A2 C3 E3 F4 B4", "A 3 7 0"},
		{"A minor under a D, which are the keys of C6/9 without its fifth", "C3 E3 A3 D4", "A 3 7 0"},
		{"Gsus4 with D at the bottom, which is a stack of fourths too", "D3 G3 C4", "G 5 7 0"},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			found, ok := keys(t, c.keys).Chord()
			if got := show(found); !ok || got != c.want {
				t.Errorf("%s is %s, %v, want %s", c.keys, got, ok, c.want)
			}
		})
	}
}

// The bass plays the root of a chord with a ninth or an eleventh, whichever of
// its keys is the lowest one. The keys lie from middle C up, because three keys
// below it are a chord of their own.
func TestTheRootOfAnExtendedChord(t *testing.T) {
	cases := []struct {
		name, keys string
		root, bass string
	}{
		{"C with a ninth, on its third", "E4 G4 C5 D5", "C", "C"},
		{"C with a ninth, on its fifth", "G4 C5 D5 E5", "C", "C"},
		{"A minor with a ninth, on its third", "C4 E4 A4 B4", "A", "A"},
		{"C9 on its third", "E4 G4 A#4 C5 D5", "C", "C"},
		{"C6/9", "C4 E4 G4 A4 D5", "C", "C"},
		{"E7 with a flat ninth, on its third", "G#4 B4 D5 E5 F5", "E", "E"},
		{"A minor 11", "A3 C4 E4 G4 D5", "A", "A"},
		{"C major 7 under an A", "C4 E4 G4 B4 A5", "C", "C"},
		{"C6 under a B", "C4 E4 G4 A4 B5", "C", "C"},
		{"C major 7 without its fifth, under an A", "C4 E4 B4 A5", "C", "C"},
		{"B half diminished under an E", "B3 D4 F4 A4 E5", "B", "B"},
		{"D minor over an E flat", "D#2 D3 F3 A3", "D", "D#"},
		{"D minor 11 in fourths", "D4 G4 C5 F5 A5", "D", "D"},
		{"C over D, whose D is a ninth of C", "D4 G4 C5 E5", "C", "D"},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			found, ok := keys(t, c.keys).Chord()
			if root, bass := names[found.Root], names[found.Bass]; !ok || root != c.root || bass != c.bass {
				t.Errorf("%s has the root %s and the bass %s, %v, want %s and %s", c.keys, root, bass, ok, c.root, c.bass)
			}
		})
	}
}

func TestKeysThatAreNoChord(t *testing.T) {
	for name, text := range map[string]string{
		"nothing": "", "middle C": "C4", "a melody": "E5", "a melody in thirds": "C4 E4",
		"three keys side by side": "C4 C#4 D4", "a cluster of the left hand": "C3 C#3 D3 D#3",
	} {
		t.Run(name, func(t *testing.T) {
			if found, ok := keys(t, text).Chord(); ok {
				t.Errorf("%q is %s, want no chord", text, show(found))
			}
		})
	}
}

// TestEveryChordOnEveryRoot turns each shape around on each root. A chord
// whose lowest key is its root has that root, whatever else it could be.
func TestEveryChordOnEveryRoot(t *testing.T) {
	for _, shape := range shapes {
		for root := range 12 {
			var held Keys
			for _, interval := range shape.intervals() {
				held[60+root+interval] = true
			}
			found, ok := held.Chord()
			if !ok || found.Root != root || found.Bass != root || found.Third != shape.third || found.Seventh != shape.seventh {
				t.Errorf("%v on %s is %s, %v", shape.intervals(), names[root], show(found), ok)
			}
		}
	}
}
