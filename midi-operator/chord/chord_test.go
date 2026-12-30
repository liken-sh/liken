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
