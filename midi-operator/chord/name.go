package chord

import (
	"fmt"
	"regexp"
	"slices"
	"strings"
)

// A quality is what comes after the root in the name of a chord. Several names can
// have the same notes, and Name writes the first one.
type quality struct {
	name                  string
	third, fifth, seventh int
}

var qualities = []quality{
	{"", 4, 7, 0}, {"m", 3, 7, 0}, {"5", 0, 7, 0},
	{"7", 4, 7, 10}, {"m7", 3, 7, 10}, {"maj7", 4, 7, 11}, {"mmaj7", 3, 7, 11},
	{"6", 4, 7, 9}, {"m6", 3, 7, 9},
	{"sus4", 5, 7, 0}, {"sus2", 2, 7, 0}, {"7sus4", 5, 7, 10}, {"7sus2", 2, 7, 10}, {"6sus4", 5, 7, 9},
	{"dim", 3, 6, 0}, {"dim7", 3, 6, 9}, {"m7b5", 3, 6, 10},
	{"aug", 4, 8, 0}, {"7#5", 4, 8, 10}, {"maj7#5", 4, 8, 11}, {"7b5", 4, 6, 10},
	{"7no3", 0, 7, 10},

	{"maj", 4, 7, 0}, {"min", 3, 7, 0}, {"min7", 3, 7, 10}, {"M7", 4, 7, 11},
	{"sus", 5, 7, 0}, {"7sus", 5, 7, 10}, {"+", 4, 8, 0}, {"aug7", 4, 8, 10},

	// A Chord has nothing above the seventh, so these lose it.
	{"add9", 4, 7, 0}, {"madd9", 3, 7, 0}, {"69", 4, 7, 9}, {"m69", 3, 7, 9},
	{"9", 4, 7, 10}, {"m9", 3, 7, 10}, {"maj9", 4, 7, 11}, {"9sus4", 5, 7, 10},
	{"7b9", 4, 7, 10}, {"7#9", 4, 7, 10}, {"7#11", 4, 7, 10}, {"maj7#11", 4, 7, 11},
	{"11", 4, 7, 10}, {"m11", 3, 7, 10}, {"13", 4, 7, 10}, {"m13", 3, 7, 10}, {"maj13", 4, 7, 11},
}

// letters are the notes without a sharp or a flat, by their pitch classes.
const letters = "C D EF G A B"

// The usual names of the roots. A minor chord has C# and G#, and a major one Db
// and Ab.
var (
	sharp = [12]string{"C", "C#", "D", "Eb", "E", "F", "F#", "G", "G#", "A", "Bb", "B"}
	flat  = [12]string{"C", "Db", "D", "Eb", "E", "F", "F#", "G", "Ab", "A", "Bb", "B"}
)

const note = "[A-G][#b]?"

// Pattern is a regular expression for the names that Read takes.
func Pattern() string {
	names := make([]string, 0, len(qualities))
	for _, each := range qualities[1:] {
		names = append(names, regexp.QuoteMeta(each.name))
	}
	return note + "(" + strings.Join(names, "|") + ")?(/" + note + ")?"
}

// Read returns the chord that a name such as Am, F#m7, C/E, or A5 stands for. A
// chord without a third has a 5, because A is A major.
func Read(name string) (Chord, error) {
	above, below, over := strings.Cut(name, "/")
	root, rest, ok := class(above)
	index := slices.IndexFunc(qualities, func(each quality) bool { return each.name == rest })
	bass := root
	if ok && over {
		bass, rest, ok = class(below)
		ok = ok && rest == ""
	}
	if !ok || index < 0 {
		return Chord{}, fmt.Errorf("%q isn't a chord: want a letter from A to G, # or b after it if it needs one, and what kind of chord it is, as in Am, F#m7, C/E, or A5", name)
	}
	found := qualities[index]
	return Chord{Bass: bass, Root: root, Third: found.third, Fifth: found.fifth, Seventh: found.seventh}, nil
}

// class reads the note at the beginning of a text.
func class(text string) (class int, rest string, ok bool) {
	if text == "" || text[0] == ' ' {
		return 0, "", false
	}
	class = strings.IndexByte(letters, text[0])
	if class < 0 {
		return 0, "", false
	}
	rest = text[1:]
	switch {
	case strings.HasPrefix(rest, "#"):
		return (class + 1) % 12, rest[1:], true
	case strings.HasPrefix(rest, "b"):
		return (class + 11) % 12, rest[1:], true
	}
	return class, rest, true
}

// Name writes a chord as Read reads it. One that has no name gets the nearest.
func (c Chord) Name() string {
	names := sharp
	if c.Third > 3 {
		names = flat
	}
	root := names[c.Root]
	text := root + c.quality()
	if c.Bass != c.Root {
		text += "/" + c.bass(root[0])
	}
	return text
}

func (c Chord) quality() string {
	for _, near := range []quality{{"", c.Third, c.Fifth, c.Seventh}, {"", c.Third, c.Fifth, 0}, {"", c.Third, 7, 0}} {
		for _, each := range qualities {
			if each.third == near.third && each.fifth == near.fifth && each.seventh == near.seventh {
				return each.name
			}
		}
	}
	return "5"
}

// steps has how many letters lie between two notes, by their half steps. The
// third of A is a C, so A/C# has no Db.
var steps = [12]int{0, 1, 1, 2, 2, 3, 4, 4, 4, 5, 6, 6}

// bass writes the lowest note of a chord whose root has a letter.
func (c Chord) bass(root byte) string {
	const order = "CDEFGAB"
	letter := order[(strings.IndexByte(order, root)+steps[(c.Bass-c.Root+12)%12])%len(order)]
	switch (c.Bass - strings.IndexByte(letters, letter) + 12) % 12 {
	case 0:
		return string(letter)
	case 1:
		return string(letter) + "#"
	case 11:
		return string(letter) + "b"
	}
	return sharp[c.Bass]
}

// Begins says whether a name that Read takes can begin with the text, as while
// somebody types it. Every name begins with an empty text.
func Begins(text string) bool {
	if text == "" {
		return true
	}
	above, below, over := strings.Cut(text, "/")
	_, kind, ok := class(above)
	if !ok {
		return false
	}
	if !over {
		return slices.ContainsFunc(qualities, func(each quality) bool { return strings.HasPrefix(each.name, kind) })
	}
	_, rest, ok := class(below)
	return slices.ContainsFunc(qualities, func(each quality) bool { return each.name == kind }) && (below == "" || ok && rest == "")
}
