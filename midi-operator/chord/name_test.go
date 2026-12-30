package chord

import (
	"regexp"
	"strings"
	"testing"
)

func TestTheNameOfAChord(t *testing.T) {
	cases := []struct{ name, want string }{
		{"C", "C 4 7 0"},
		{"Am", "A 3 7 0"},
		{"F#m7", "F# 3 7 10"},
		{"A5", "A 0 7 0"},
		{"C/E", "C 4 7 0 over E"},
		{"C7/Bb", "C 4 7 10 over A#"},
		{"Bb", "A# 4 7 0"},
		{"Bbmaj7", "A# 4 7 11"},
		{"Bdim", "B 3 6 0"},
		{"Bm7b5", "B 3 6 10"},
		{"G#dim7", "G# 3 6 9"},
		{"Caug", "C 4 8 0"},
		{"E7#5", "E 4 8 10"},
		{"E7b5", "E 4 6 10"},
		{"Dsus4", "D 5 7 0"},
		{"Asus2", "A 2 7 0"},
		{"G7sus4", "G 5 7 10"},
		{"C6", "C 4 7 9"},
		{"Dm6", "D 3 7 9"},
		{"Ammaj7", "A 3 7 11"},
		{"A7no3", "A 0 7 10"},
		{"D/F#", "D 4 7 0 over F#"},
		{"B/D#", "B 4 7 0 over D#"},
		{"Gm/Bb", "G 3 7 0 over A#"},
		{"C#m/G#", "C# 3 7 0 over G#"},
		{"Db/F", "C# 4 7 0 over F"},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			found, err := Read(c.name)
			if got := show(found); err != nil || got != c.want {
				t.Fatalf("%s is %s, %v, want %s", c.name, got, err, c.want)
			}
			if got := found.Name(); got != c.name {
				t.Errorf("%s is written %s", c.name, got)
			}
		})
	}
}

// People write one chord in several ways, and a ninth that no Sequencer plays.
func TestOtherNamesOfAChord(t *testing.T) {
	for name, want := range map[string]string{
		"Amin": "Am", "AM7": "Amaj7", "Dsus": "Dsus4", "G7sus": "G7sus4", "C+": "Caug", "Caug7": "C7#5",
		"C9": "C7", "Am9": "Am7", "Fmaj9": "Fmaj7", "Cadd9": "C", "G13": "G7", "E7#9": "E7", "Am11/G": "Am7/G",
		"A#": "Bb", "Gbm": "F#m", "Cb": "B", "E#": "F", "C/C": "C",
	} {
		t.Run(name, func(t *testing.T) {
			found, err := Read(name)
			if err != nil || found.Name() != want {
				t.Errorf("%s is %s, %v, want %s", name, found.Name(), err, want)
			}
		})
	}
}

func TestATextThatIsNoChord(t *testing.T) {
	pattern := regexp.MustCompile("^" + Pattern() + "$")
	for _, text := range []string{"", "H", "am", "A minor", "Amm", "C//E", "C/", "/E", "C/e", "A##", "A7b", " A", "Am ", "Am\n", "N.C."} {
		t.Run(text, func(t *testing.T) {
			found, err := Read(text)
			if err == nil {
				t.Fatalf("%q is %s, want no chord", text, show(found))
			}
			if !strings.Contains(err.Error(), `F#m7`) {
				t.Errorf("the error is %q, want an example of a chord", err)
			}
			if pattern.MatchString(text) {
				t.Errorf("the pattern takes %q", text)
			}
		})
	}
}

// The page shows the name that it writes, and reads it again.
func TestEveryChordOfAHandHasAName(t *testing.T) {
	pattern := regexp.MustCompile("^" + Pattern() + "$")
	for _, shape := range append(shapes, own[3].shape, own[4].shape) {
		for root := range 12 {
			for bass := range 12 {
				c := shape.chord(root)
				c.Bass = bass
				name := c.Name()
				if again, err := Read(name); err != nil || again != c || !pattern.MatchString(name) {
					t.Errorf("%s is written %s, which is %s, %v", show(c), name, show(again), err)
				}
			}
		}
	}
}

func TestEveryNameFitsThePattern(t *testing.T) {
	pattern := regexp.MustCompile("^" + Pattern() + "$")
	for _, each := range qualities {
		for _, name := range []string{"A" + each.name, "Bb" + each.name + "/F#"} {
			if _, err := Read(name); err != nil || !pattern.MatchString(name) {
				t.Errorf("%s: %v, and the pattern says %v", name, err, pattern.MatchString(name))
			}
		}
	}
}

// A sender can leave out a note that nobody knows.
func TestTheNearestNameOfAChordThatHasNone(t *testing.T) {
	for want, c := range map[string]Chord{
		"C": {Third: 4}, "Am": {Bass: 9, Root: 9, Third: 3, Fifth: 7, Seventh: 1}, "G5": {Bass: 7, Root: 7},
	} {
		t.Run(want, func(t *testing.T) {
			if got := c.Name(); got != want {
				t.Errorf("%s is written %s, want %s", show(c), got, want)
			}
		})
	}
}

func TestWhatANameCanBeginWith(t *testing.T) {
	t.Parallel()
	for text, want := range map[string]bool{
		"": true, "A": true, "Am": true, "Amaj": true, "F#m7b": true, "Bb": true, "C/": true, "C/E": true, "C/Eb": true, "C7s": true, "E+": true,
		"H": false, "a": false, "Amx": false, "Ab#": false, "/": false, "Ama/": false, "C/Em": false, "C/H": false, "C/E/": false, " ": false,
	} {
		t.Run(text, func(t *testing.T) {
			t.Parallel()
			if got := Begins(text); got != want {
				t.Errorf("Begins(%q) is %v, want %v", text, got, want)
			}
		})
	}
}
