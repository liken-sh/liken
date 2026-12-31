package chord

import (
	"cmp"
	"flag"
	"fmt"
	"os"
	"regexp"
	"slices"
	"strings"
	"testing"
)

// The crate in this directory gives the same answers as this package, and its tests read
// them from the files in testdata. The tests named TestTheAnswers fail when a file and the
// package disagree. This writes the files again:
//
//	go test ./chord -run TestTheAnswers -update
var update = flag.Bool("update", false, "write the answers in testdata again")

func expectAnswers(t *testing.T, path, now string) {
	t.Helper()
	if *update {
		if err := os.WriteFile(path, []byte(now), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	file, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	want, got := strings.Split(string(file), "\n"), strings.Split(now, "\n")
	for i := range min(len(want), len(got)) {
		if want[i] != got[i] {
			t.Fatalf("line %d of %s has %q, and the package answers %q. If the package is right, run this with -update, and change the crate too", i+1, path, want[i], got[i])
		}
	}
	if len(want) != len(got) {
		t.Fatalf("%s has %d lines, and the package's answers have %d", path, len(want), len(got))
	}
}

// numbers writes a chord as the files do.
func numbers(c Chord) string {
	return fmt.Sprintf("%d %d %d %d %d", c.Root, c.Bass, c.Third, c.Fifth, c.Seventh)
}

const typedHead = `# What the package chord reads in a text. This command writes the file:
#
#     go test ./chord -run TestTheAnswers -update
#
# A line has a text that a name can begin with, and after tabs the chord that it names, how that chord
# is written, and each character with which the text is still the beginning of a name. A dot is none. The
# chord is its root and its bass, from 0 for C to 11 for B, and its third, its fifth, and its seventh, in
# half steps above the root.
#
# The first text is empty. The lines go on after a / only for the names on C.
`

// tried is each character of ASCII, and some that people could take for a part of a name.
func tried() []string {
	all := []string{"♯", "♭", "é", "°", "Δ"}
	for each := range rune(128) {
		all = append(all, string(each))
	}
	slices.Sort(all)
	return all
}

var onC = regexp.MustCompile("^C([^#b]|$)")

func TestTheAnswersToATypedName(t *testing.T) {
	var text strings.Builder
	text.WriteString(typedHead)
	for texts := []string{""}; len(texts) > 0; texts = texts[1:] {
		begun, next := texts[0], ""
		for _, each := range tried() {
			longer := begun + each
			if Begins(longer) {
				next += each
				if each != "/" || onC.MatchString(begun) {
					texts = append(texts, longer)
				}
			} else if found, err := Read(longer); err == nil {
				t.Errorf("%q is %s, and no name begins with it", longer, show(found))
			}
		}
		found, written := ".", "."
		if c, err := Read(begun); err == nil {
			found, written = numbers(c), c.Name()
		}
		fmt.Fprintf(&text, "%s\t%s\t%s\t%s\n", begun, found, written, cmp.Or(next, "."))
	}
	expectAnswers(t, "testdata/typed.txt", text.String())
}

const writtenHead = `# How the package chord writes each chord. This command writes the file:
#
#     go test ./chord -run TestTheAnswers -update
#
# A line has the root of a chord, from 0 for C to 11 for B, its third, its fifth, and its seventh, in half
# steps above the root, with 0 for none, and then its name with each bass from C to B. A chord without a
# name of its own has the nearest one.
`

func TestTheAnswersToAChordToWrite(t *testing.T) {
	var text strings.Builder
	text.WriteString(writtenHead)
	for _, third := range []int{0, 2, 3, 4, 5} {
		for _, fifth := range []int{0, 6, 7, 8} {
			for _, seventh := range []int{0, 9, 10, 11} {
				for root := range 12 {
					fmt.Fprintf(&text, "%d %d %d %d:", root, third, fifth, seventh)
					for bass := range 12 {
						text.WriteString(" " + Chord{bass, root, third, fifth, seventh}.Name())
					}
					text.WriteByte('\n')
				}
			}
		}
	}
	expectAnswers(t, "testdata/written.txt", text.String())
}
