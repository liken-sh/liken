package chordear

import (
	"flag"
	"fmt"
	"math"
	"os"
	"runtime"
	"strings"
	"sync"
	"testing"
)

var learn = flag.Bool("learn", false, "make the numbers of table.go again, in about 5 minutes")

const (
	songsToLearn   = 300
	secondsOfASong = 50
)

// lesson is what one song teaches: the numbers of its frames, seen from each of the 12 roots,
// and which chord it was.
type lesson struct {
	numbers [][numbers]float64
	chord   []int
}

// TestLearnTheTable writes table.go from music that the band makes up. No recording and no
// published chords are in it.
func TestLearnTheTable(t *testing.T) {
	if !*learn {
		t.Skip("it runs with -learn")
	}
	lessons := make([]lesson, songsToLearn)
	seeds := make(chan int)
	var workers sync.WaitGroup
	for range min(6, runtime.NumCPU()) {
		workers.Go(func() {
			for seed := range seeds {
				lessons[seed] = hearLesson(t, uint64(seed), secondsOfASong)
			}
		})
	}
	for seed := range lessons {
		seeds <- seed
	}
	close(seeds)
	workers.Wait()
	found, loss := regress(lessons, 400)
	t.Logf("loss %.3f", loss)
	if err := os.WriteFile("table.go", []byte(tableFile(found)), 0o644); err != nil {
		t.Fatal(err)
	}
}

func hearLesson(t *testing.T, seed uint64, seconds float64) lesson {
	t.Helper()
	sound, chords := newBand(seed).song(seconds)
	ear, err := New(earRate)
	if err != nil {
		t.Fatal(err)
	}
	var out lesson
	for begin := 0; begin+hop <= len(sound); begin += hop {
		ear.Hear(sound[begin : begin+hop])
		at := float64(begin+hop)/earRate - clearAfter*0.1
		for len(chords) > 1 && chords[0].to <= at {
			chords = chords[1:]
		}
		// Neighbors are nearly the same, so every third one is enough.
		if at < 0 || begin/hop%3 > 0 {
			continue
		}
		out.numbers = append(out.numbers, ear.mean)
		out.chord = append(out.chord, chords[0].chord)
	}
	return out
}

// regress finds the table under which the chords that were played are the most likely ones. Major
// and minor count the same, and a small cost of large numbers keeps it from learning by heart.
// The steps are Adam's.
func regress(lessons []lesson, steps int) (found table, loss float64) {
	const cost = 1e-3
	var each [2]float64
	for _, l := range lessons {
		for _, chord := range l.chord {
			each[chord/12] += 1 / float64(len(l.chord))
		}
	}
	var mean, spread table
	for step := 1; step <= steps; step++ {
		var slope table
		loss = 0
		var turn sync.Mutex
		var workers sync.WaitGroup
		for part := range 6 {
			workers.Go(func() {
				var mine table
				var lost float64
				for i := part; i < len(lessons); i += 6 {
					lost += lessons[i].slope(&found, &mine, &each)
				}
				turn.Lock()
				defer turn.Unlock()
				loss += lost
				for third := range slope {
					for i := range slope[third] {
						slope[third][i] += mine[third][i]
					}
				}
			})
		}
		workers.Wait()
		rate := 0.1 * math.Min(1, 2-2*float64(step)/float64(steps+1))
		for third := range found {
			for i := range found[third] {
				g := slope[third][i] + 2*cost*found[third][i]
				loss += cost * found[third][i] * found[third][i]
				mean[third][i] = 0.9*mean[third][i] + 0.1*g
				spread[third][i] = 0.99*spread[third][i] + 0.01*g*g
				m := mean[third][i] / (1 - math.Pow(0.9, float64(step)))
				s := spread[third][i] / (1 - math.Pow(0.99, float64(step)))
				found[third][i] -= rate * m / (math.Sqrt(s) + 1e-8)
			}
		}
	}
	return found, loss
}

func (l *lesson) slope(at, out *table, each *[2]float64) (loss float64) {
	var fits [chords]float64
	var from [numbers]float64
	for frame := range l.numbers {
		chord := l.chord[frame]
		weight := 0.5 / each[chord/12] / float64(len(l.chord))
		scoreWith(at, &l.numbers[frame], &fits)
		loss -= weight * fits[chord]
		for root := range 12 {
			for i := range 12 {
				from[i], from[12+i] = l.numbers[frame][(i+root)%12], l.numbers[frame][12+(i+root)%12]
			}
			for third := range 2 {
				off := math.Exp(fits[third*12+root])
				if chord == third*12+root {
					off--
				}
				for i, value := range from {
					out[third][i] += weight * off * value
				}
				out[third][numbers] += weight * off
			}
		}
	}
	return loss
}

func tableFile(found table) string {
	var out strings.Builder
	out.WriteString(`package chordear

//go:generate go test -run TestLearnTheTable -learn -timeout 30m

// learned says how much each note speaks for a chord, for a major one and for a minor one: 12
// notes from the root up, the same 12 in the bass, and last what a chord has before any sound.
// TestLearnTheTable makes it from music that a program made up.
var learned = table{
`)
	for _, row := range found {
		out.WriteString("\t{\n")
		for from := 0; from < numbers; from += 12 {
			out.WriteString("\t\t")
			for i, value := range row[from : from+12] {
				if i > 0 {
					out.WriteString(" ")
				}
				fmt.Fprintf(&out, "%.2f,", value)
			}
			out.WriteString("\n")
		}
		fmt.Fprintf(&out, "\t\t%.2f,\n\t},\n", row[numbers])
	}
	out.WriteString("}\n")
	return out.String()
}
