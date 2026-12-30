package chord

import (
	_ "embed"
	"fmt"
	"slices"
	"strings"
	"testing"
)

// kinds are the chords that people play, by their half steps above the root.
var kinds = map[string][]int{
	"major": {0, 4, 7}, "minor": {0, 3, 7}, "dim": {0, 3, 6}, "aug": {0, 4, 8}, "sus2": {0, 2, 7}, "sus4": {0, 5, 7},
	"6": {0, 4, 7, 9}, "m6": {0, 3, 7, 9}, "7": {0, 4, 7, 10}, "maj7": {0, 4, 7, 11}, "m7": {0, 3, 7, 10},
	"m(maj7)": {0, 3, 7, 11}, "m7b5": {0, 3, 6, 10}, "dim7": {0, 3, 6, 9}, "7sus4": {0, 5, 7, 10},
	"7b5": {0, 4, 6, 10}, "7#5": {0, 4, 8, 10}, "sus2/4": {0, 2, 5, 7},
	"7-without-5": {0, 4, 10}, "maj7-without-5": {0, 4, 11}, "m7-without-5": {0, 3, 10},
	"add9": {0, 4, 7, 14}, "m(add9)": {0, 3, 7, 14}, "6/9": {0, 4, 7, 9, 14}, "m6/9": {0, 3, 7, 9, 14},
	"9": {0, 4, 7, 10, 14}, "maj9": {0, 4, 7, 11, 14}, "m9": {0, 3, 7, 10, 14}, "9sus4": {0, 5, 7, 10, 14},
	"9-without-5": {0, 4, 10, 14}, "maj9-without-5": {0, 4, 11, 14}, "m9-without-5": {0, 3, 10, 14},
	"add11": {0, 4, 7, 17}, "m(add11)": {0, 3, 7, 17}, "m11": {0, 3, 7, 10, 17}, "m11-with-9": {0, 3, 7, 10, 14, 17},
	"maj7#11": {0, 4, 7, 11, 18}, "m7b5-with-11": {0, 3, 6, 10, 17},
	"13": {0, 4, 7, 10, 21}, "13-without-5": {0, 4, 10, 21}, "maj13": {0, 4, 7, 11, 21}, "m13": {0, 3, 7, 10, 21},
	"7b9": {0, 4, 7, 10, 13}, "7#9": {0, 4, 7, 10, 15}, "7b13": {0, 4, 7, 10, 20}, "13b9": {0, 4, 10, 13, 21},
}

// A voicing is one way to hold a kind of chord, by its keys above the root, and
// the note that the bass should play.
type voicing struct {
	name string
	keys []int
	want int
}

// voicings are in groups of one kind and one layout.
func voicings() map[string][]voicing {
	all := map[string][]voicing{}
	for kind, notes := range kinds {
		add := func(want int, keys []int, layout, format string, words ...any) {
			group := kind + " " + layout
			keys = slices.Compact(slices.Sorted(slices.Values(keys)))
			all[group] = append(all[group], voicing{group + fmt.Sprintf(format, words...), keys, want})
		}
		add(0, notes, "spelled", "")
		classes := make([]int, len(notes))
		for i, note := range notes {
			classes[i] = note % 12
		}
		slices.Sort(classes)
		for turn := range classes {
			var keys []int
			for i := range classes {
				at := turn + i
				keys = append(keys, classes[at%len(classes)]+at/len(classes)*12)
			}
			lowest, top := keys[0], keys[len(keys)-1]
			add(0, keys, "close", " from key %d", turn+1)
			for drop := 2; drop <= 3 && len(keys) > 3; drop++ {
				lower := slices.Clone(keys)
				lower[len(lower)-drop] -= 12
				add(0, lower, fmt.Sprintf("drop-%d", drop), " from key %d", turn+1)
			}
			for below := 7; below <= 14; below++ {
				add(lowest-below, append([]int{lowest - below}, keys...), "over-a-bass", " %d below key %d", below, turn+1)
			}
			for above := 1; above <= 14 && len(classes) <= 4; above++ {
				add(0, append([]int{top + above}, keys...), "under-a-melody", " %d above, from key %d", above, turn+1)
			}
		}
	}
	return all
}

// marks plays each voicing of a group with none of its keys below middle C, and
// then with one, two, and so on. A plus is one where the bass is right.
func marks(group []voicing) string {
	var text strings.Builder
	for _, v := range group {
		for low := range len(v.keys) + 1 {
			move := middleC - 1 - v.keys[len(v.keys)-1]
			if low < len(v.keys) {
				move = middleC - v.keys[low]
			}
			var held Keys
			for _, key := range v.keys {
				held[key+move] = true
			}
			mark := byte('.')
			if found, ok := held.Chord(); ok && found.Bass == (v.want+move+120)%12 {
				mark = '+'
			}
			text.WriteByte(mark)
		}
	}
	return text.String()
}

// The marks of release 2026.12.30-002, a group on each line.
//
//go:embed testdata/release-2026.12.30-002.txt
var released string

// The bass follows most voicings, and can't follow all of them: a ninth at the
// bottom is another bass, and some keys have two names. TestNoVoicingLosesItsRoot
// says which ones a new rule makes worse, by their names, and counts the ones that
// are right.
func TestNoVoicingLosesItsRoot(t *testing.T) {
	// C3 F3 A flat 3 B flat 3 are F minor under a B flat. With a D above middle
	// C, which doesn't count, they'd be B flat 9.
	accepted := map[string]bool{
		"9 drop-2 from key 4, 4 keys below middle C":          true,
		"9sus4 drop-2 from key 4, 4 keys below middle C":      true,
		"m9 drop-2 from key 4, 4 keys below middle C":         true,
		"m11-with-9 drop-3 from key 5, 4 keys below middle C": true,
	}
	const want = 12007
	all, right := voicings(), 0
	for line := range strings.Lines(released) {
		before, name, _ := strings.Cut(strings.TrimSpace(line), " ")
		now, at := marks(all[name]), 0
		right += strings.Count(now, "+")
		if len(now) != len(before) {
			t.Fatalf("%s has %d voicings, and the release had %d", name, len(now), len(before))
		}
		for _, v := range all[name] {
			for low := range len(v.keys) + 1 {
				if before[at] == '+' && now[at] != '+' && !accepted[fmt.Sprintf("%s, %d keys below middle C", v.name, low)] {
					t.Errorf("%s, %d keys below middle C: the bass was right, and isn't now", v.name, low)
				}
				at++
			}
		}
	}
	if right < want {
		t.Errorf("%d voicings have the right bass, want at least %d", right, want)
	}
}
