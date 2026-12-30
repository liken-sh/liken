package main

import (
	"fmt"
	"slices"
	"strings"
	"testing"

	"github.com/liken-sh/liken/midi-operator/chord"
)

// others is where a pattern finds the lines of another one.
func others(name string) (string, bool) {
	text, ok := map[string]string{
		"halves":   halves,
		"waltz":    "tempo 90\nmeter 3/4\nbar 1\nroot 8--\n",
		"borrower": "tempo 90\nlike halves\n",
		"broken":   "tempo 90\nbar 1\nroot 8x..\n",
	}[name]
	return text, ok
}

// show lists the notes of a pattern as "tick step end", in the ticks of a
// clock, with the part of a tick in percent.
func show(p pattern) []string {
	var list []string
	for _, bar := range p.bars {
		for _, each := range bar {
			if each.step != noStep {
				line := fmt.Sprintf("%d.%02d %d %d %d", each.tick, each.after*100>>16, each.step, each.velocity, each.end)
				if each.leads {
					line += " leads"
				}
				list = append(list, line)
			}
		}
	}
	return list
}

func TestTheTextOfAPattern(t *testing.T) {
	cases := []struct {
		name, text string
		want       []string
	}{
		{"short and long notes", "tempo 100\nbar 1\nroot 9.1- ----", []string{"0.00 1 126 11", "24.00 1 14 95"}},
		{"two lines", "tempo 100\nbar 1\nroot 8...\nfifth ..8-", []string{"0.00 1 112 23", "48.00 3 112 95"}},
		{"two bars", "tempo 100\nbars 1 2\nroot 8...\nbar 2\nseventh ...8", []string{"0.00 1 112 23", "0.00 1 112 23", "72.00 5 112 95"}},
		{"3/4", "tempo 100\nmeter 3/4\nbar 1\nroot 8--", []string{"0.00 1 112 71"}},
		{"a swing", "tempo 100\nswing 8 60\nbar 1\nroot 88.. ....", []string{"0.00 1 112 13", "14.39 1 112 23"}},
		{"triplets that stay as they are", "tempo 100\nswing 8 60\nbar 1\nroot 8.8 ... ... ...", []string{"0.00 1 112 7", "16.00 1 112 23"}},
		{"the lines of another one", "tempo 60\nlike halves", []string{"0.00 1 112 47", "48.00 3 98 95"}},
		{"a note that leads, over another step", "tempo 100\nbar 1\napproach ...8\nroot 8...\nseventh ...8", []string{"0.00 1 112 23", "72.00 5 112 95 leads"}},
		{"a note that leads", "tempo 100\nbar 1\nroot 8...\napproach ...8", []string{"0.00 1 112 23", "72.00 7 112 95 leads"}},
		{"the shortest note", "tempo 100\nbar 1\nroot 8" + strings.Repeat(".", 95), []string{"0.00 1 112 1"}},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			p, err := parse(c.text, others)
			if err != nil {
				t.Fatal(err)
			}
			if got := show(p); !slices.Equal(got, c.want) {
				t.Errorf("got %q, want %q", got, c.want)
			}
		})
	}
}

func TestMistakesInAPatternNameTheirLine(t *testing.T) {
	cases := []struct{ text, want string }{
		{"", "the pattern has no tempo, want a line such as: tempo 104"},
		{"tempo 100", "the pattern has no notes"},
		{"tempo fast", `line 1: tempo is "fast"`},
		{"tempo 100\nbar 1\nsixth 8...", `line 3: there's no step or setting named "sixth"`},
		{"tempo 100\nroot 8...", "line 2: root comes before the first line with bars"},
		{"tempo 100\nbar 1\nroot 8......", "line 3: root has 7 steps, which don't divide a bar of 4/4"},
		{"tempo 100\nbar 1\nroot 8.-.", "line 3: root has a - in step 3, and no note before it to hold"},
		{"tempo 100\nbar 1\nroot 8.f.", "line 3: root has the step 'f', want 1 to 9, - to hold a note, or a dot"},
		{"tempo 100\nbar 1\nroot 8...\ntempo 90", "line 4: tempo has to come before the first note"},
		{"tempo 100\nbar 2\nroot 8-..\nfifth .8..", "fifth begins in bar 2 while root sounds, and a bass plays one note at a time"},
		{"tempo 100\nbar 1\nroot 8...\nseventh ...8\napproach ..8-", "seventh begins in bar 1 while approach sounds, and a bass plays one note at a time"},
		{"tempo 100\nbar 1\nseventh ...8\napproach ...6", "approach begins in bar 1 while seventh sounds, and a bass plays one note at a time"},
		{"tempo 100\nlike nobody", "line 2: like nobody names no pattern with lines of its own"},
		{"tempo 100\nlike borrower", "line 2: like borrower: line 2: like halves names no pattern with lines of its own"},
		{"tempo 100\nlike waltz", "line 2: like waltz: line 2: the meter is 3/4, want 4/4 as in the pattern that borrows these lines"},
		{"tempo 100\nlike broken", "line 2: like broken: line 3: root has the step 'x'"},
		{"tempo 100\nbar 1\nroot 8...\nlike halves", "line 4: like takes all lines of another pattern, so it can't come after a note"},
		{"tempo 100\nmeter 3/16\nmeter 1/16\nbar 1\nroot 8", ""},
	}
	for _, c := range cases {
		t.Run(c.want, func(t *testing.T) {
			_, err := parse(c.text, others)
			if c.want == "" && err != nil || c.want != "" && (err == nil || !strings.Contains(err.Error(), c.want)) {
				t.Errorf("the error is %v, want %s", err, c.want)
			}
		})
	}
}

func TestTheKeyOfAStep(t *testing.T) {
	const c, d, e, g, a = 0, 2, 4, 7, 9
	cases := []struct {
		name  string
		chord chord.Chord
		// want has the root, the third, the fifth, the low fifth, the seventh,
		// the octave, and the approach.
		want [7]byte
	}{
		{"C", chord.Chord{Bass: c, Root: c, Third: 4, Fifth: 7}, [7]byte{36, 40, 43, 31, 48, 48, 43}},
		{"Em7, on the lowest string", chord.Chord{Bass: e, Root: e, Third: 3, Fifth: 7, Seventh: 10}, [7]byte{28, 31, 35, 35, 38, 40, 35}},
		{"D sharp, the highest root", chord.Chord{Bass: 3, Root: 3, Third: 4, Fifth: 7, Seventh: 11}, [7]byte{39, 43, 46, 34, 50, 51, 46}},
		{"a power chord on A", chord.Chord{Bass: a, Root: a, Fifth: 7}, [7]byte{33, 40, 40, 28, 45, 45, 40}},
		{"Dsus4", chord.Chord{Bass: d, Root: d, Third: 5, Fifth: 7}, [7]byte{38, 43, 45, 33, 50, 50, 45}},
		{"G6", chord.Chord{Bass: g, Root: g, Third: 4, Fifth: 7, Seventh: 9}, [7]byte{31, 35, 38, 38, 40, 43, 38}},
		{"C over E", chord.Chord{Bass: e, Root: c, Third: 4, Fifth: 7}, [7]byte{28, 40, 31, 31, 40, 40, 31}},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			var got [7]byte
			for i, each := range []step{root, third, fifth, lowFifth, seventh, octave, approach} {
				got[i] = each.key(c.chord)
			}
			if got != c.want {
				t.Errorf("the steps are %d, want %d", got, c.want)
			}
		})
	}
}
