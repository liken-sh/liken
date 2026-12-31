package chord

import (
	"cmp"
	"fmt"
	"maps"
	"runtime"
	"slices"
	"strings"
	"sync"
	"testing"
)

// spans is how far the highest key of a set is above the lowest one at most, by how many
// keys the set has. A larger set has more ways to lie, so it gets less room.
var spans = map[int]int{2: 48, 3: 48, 4: 36, 5: 24, 6: 17, 7: 14, 8: 11, 9: 11, 10: 11, 11: 11, 12: 11}

const heldHead = `# What the package chord finds in the keys that are down. This command writes the file:
#
#     go test ./chord -run TestTheAnswers -update
#
# First comes a letter for each answer, with its root and its bass in half steps above the lowest key, and
# its third, its fifth, and its seventh in half steps above the root, with 0 for none. A dot is no chord.
#
# Then come the sets of keys. A line has all keys but the highest one, in half steps above the lowest key,
# and a word for each highest key, from the one beside the others up. The word has a letter for each number
# of keys that can be below middle C, from none to all.
#
# A few sets have another answer when the same keys lie higher or lower. Each has a line with an @ at
# the end, with all its keys and a letter for each place of the lowest key. The last letter is for the B
# above middle C, and each one before it for a key lower. These letters count, and not those of the word.
`

// A set is some keys in half steps above the lowest one, with the answers to them.
type set struct {
	keys   []int
	places []answer // by the lowest key, from first to last
	below  []answer // by the number of keys below middle C
	moves  bool     // The same number of keys below middle C has several answers.
}

type answer struct {
	Chord
	ok bool
}

// last is the highest place of the lowest key, and first the lowest one. Between them, any
// number of keys that can be below middle C is there on each root on which it can be.
const last = middleC + 11

func (s *set) first() int { return middleC - 12 - s.keys[len(s.keys)-1] }

func (s *set) ask() {
	s.below = make([]answer, len(s.keys)+1)
	asked := make([]bool, len(s.below))
	for lowest := s.first(); lowest <= last; lowest++ {
		var held Keys
		low := 0
		for _, key := range s.keys {
			held[lowest+key] = true
			if lowest+key < middleC {
				low++
			}
		}
		var now answer
		if found, ok := held.Chord(); ok {
			found.Root, found.Bass = (found.Root-lowest%12+12)%12, (found.Bass-lowest%12+12)%12
			now = answer{found, true}
		}
		s.places = append(s.places, now)
		s.moves = s.moves || asked[low] && s.below[low] != now
		s.below[low], asked[low] = now, true
	}
}

// sets are all sets within spans, in the order of the file.
func sets() []*set {
	all := []*set{{keys: []int{0}}}
	var add func(keys []int, size int)
	add = func(keys []int, size int) {
		for next := keys[len(keys)-1] + 1; next <= spans[size]; next++ {
			more := append(slices.Clone(keys), next)
			if len(more) < size {
				add(more, size)
			} else {
				all = append(all, &set{keys: more})
			}
		}
	}
	for size := 2; size <= 12; size++ {
		add([]int{0}, size)
	}
	var asking sync.WaitGroup
	for part := range slices.Chunk(all, len(all)/runtime.GOMAXPROCS(0)+1) {
		asking.Go(func() {
			for _, each := range part {
				each.ask()
			}
		})
	}
	asking.Wait()
	return all
}

// lettersOf gives each answer a letter, and the most common ones a letter of ASCII. It also
// returns the list of them for the file.
func lettersOf(all []*set) (letters map[answer]string, list string) {
	counts := map[answer]int{}
	for _, each := range all {
		for _, a := range each.places {
			counts[a]++
		}
	}
	delete(counts, answer{})
	common := slices.SortedFunc(maps.Keys(counts), func(a, b answer) int {
		return cmp.Or(counts[b]-counts[a], strings.Compare(numbers(a.Chord), numbers(b.Chord)))
	})
	text := []rune("abcdefghijklmnopqrstuvwxyzABCDEFGHIJKLMNOPQRSTUVWXYZ0123456789")
	letters = map[answer]string{{}: "."}
	for i, each := range common {
		if i == len(text) {
			text = append(text, 'Ā'+rune(i-62))
		}
		letters[each] = string(text[i])
		list += fmt.Sprintf("%c = %s\n", text[i], numbers(each.Chord))
	}
	return letters, list
}

// This only computes, and takes a minute with the race detector, which runs with -short,
// or with the counters of the coverage. So `make test-go` has a run for it without both.
func TestTheAnswersToHeldKeys(t *testing.T) {
	if testing.Short() || testing.CoverMode() != "" {
		t.Skip("asks for the chords of a million sets of keys")
	}
	all := sets()
	letters, list := lettersOf(all)
	var text strings.Builder
	text.WriteString(heldHead + list)
	word := func(answers []answer) string {
		word := ""
		for _, each := range answers {
			word += letters[each]
		}
		return word
	}
	keys := func(keys []int) string { return strings.Trim(fmt.Sprint(keys), "[]") }
	before := "\n"
	for _, each := range all {
		others := keys(each.keys[:len(each.keys)-1])
		if others != before {
			fmt.Fprintf(&text, "\n%s:", others)
		}
		before = others
		text.WriteString(" " + word(each.below))
	}
	text.WriteByte('\n')
	for _, each := range all {
		if each.moves {
			fmt.Fprintf(&text, "%s@ %s\n", keys(each.keys), word(each.places))
		}
	}
	expectAnswers(t, "testdata/held-keys.txt", text.String())
}
