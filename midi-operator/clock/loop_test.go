package clock

import (
	"bytes"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"os"
	"slices"
	"strings"
	"testing"
	"testing/synctest"
	"time"

	"github.com/liken-sh/liken/midi-operator/chord"
)

// An example is a line of testdata/loop-messages.jsonl. The conductor's tests in
// recording-operator read a copy of the list.
type example struct {
	What                      string
	Bar, Place, Length, Round int
	Taught                    bool
	Chords                    [][6]int
	Bytes                     string
}

func (e example) bar() LoopBar {
	bar := LoopBar{Bar: e.Bar, Place: e.Place, Length: e.Length, Round: e.Round, Taught: e.Taught}
	for i, c := range e.Chords {
		bar.Chords[i] = LoopChord{c[0], chord.Chord{Root: c[1], Bass: c[2], Third: c[3], Fifth: c[4], Seventh: c[5]}}
	}
	return bar
}

func (e example) message(t *testing.T) []byte {
	t.Helper()
	message, err := hex.DecodeString(strings.ReplaceAll(e.Bytes, " ", ""))
	if err != nil {
		t.Fatal(err)
	}
	return message
}

func examples(t *testing.T) []example {
	t.Helper()
	text, err := os.ReadFile("testdata/loop-messages.jsonl")
	if err != nil {
		t.Fatal(err)
	}
	var all []example
	for line := range bytes.Lines(text) {
		var e example
		if err := json.Unmarshal(line, &e); err != nil {
			t.Fatal(err)
		}
		all = append(all, e)
	}
	return all
}

func TestTheMessageOfALoop(t *testing.T) {
	for _, e := range examples(t) {
		t.Run(e.What, func(t *testing.T) {
			if got := fmt.Sprintf("% X", e.bar().Message()); got != e.Bytes {
				t.Errorf("the message is\n%s, want\n%s", got, e.Bytes)
			}
			if got, ok := ReadLoopBar(e.message(t)); !ok || got != e.bar() {
				t.Errorf("the message says %+v, %v, want %+v", got, ok, e.bar())
			}
		})
	}
}

func TestAMessageThatIsNoneOfALoop(t *testing.T) {
	good := examples(t)[0].message(t)
	change := func(at int, to byte) []byte {
		message := slices.Clone(good)
		message[at] = to
		return message
	}
	for name, message := range map[string][]byte{
		"too short": good[:23], "too long": append(slices.Clone(good), 0xF7), "another maker": change(1, 0x7E),
		"other letters": change(2, 0), "another version": change(4, 2), "a place after the end": change(7, 5),
		"no place": change(7, 0), "a root that is no note": change(12, 12), "a bass that is no note": change(13, 12), "nothing": nil,
	} {
		t.Run(name, func(t *testing.T) {
			if got, ok := ReadLoopBar(message); ok {
				t.Errorf("% X says %+v, want nothing", message, got)
			}
		})
	}
}

// loop sends the message about a bar with some chords, such as "Am" or "C G".
func (d *desk) loop(bar, place, length, round int, chords string) {
	d.t.Helper()
	said := LoopBar{Bar: bar, Place: place, Length: length, Round: round}
	for i, name := range strings.Fields(chords) {
		found, err := chord.Read(name)
		if err != nil {
			d.t.Fatal(err)
		}
		said.Chords[i] = LoopChord{1 + 2*i, found}
	}
	d.send(said.Message()...)
}

// harmony writes what a part knows at a tick of the bar that plays.
func (d *desk) harmony(position int) string {
	synctest.Wait() // ticks ends with a sleep, and the follower can wake at its end.
	name := func(c chord.Chord, ok bool) string {
		if !ok {
			return "-"
		}
		return c.Name()
	}
	f := d.diary.Follower
	return name(f.ChordAt(position)) + " " + name(f.ChordAfter(position))
}

func (d *desk) expect(what string, position int, want string) {
	d.t.Helper()
	if got := d.harmony(position); got != want {
		d.t.Errorf("%s, the chord at the tick %d and the next one are %q, want %q", what, position, got, want)
	}
}

// A program can begin just before a bar that nobody described.
func TestAMessageAboutAnotherBarSaysNothingAboutThisOne(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		d := newDesk(t)
		d.loop(9, 1, 4, 0, "Am F")
		d.bar(5)
		d.ticks(1)
		d.expect("in bar 5", 0, "- -")
		d.leave()
		<-d.done
	})
}

func TestTheChordsOfNowAndNext(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		d := newDesk(t)
		d.bar(0)
		d.ticks(73)
		d.loop(1, 1, 2, 0, "Am")
		d.expect("in the count-in", 72, "- Am")
		d.ticks(11)
		d.loop(2, 2, 2, 0, "C G")
		d.ticks(12)
		d.bar(1)
		d.ticks(1)
		d.expect("in bar 1", 0, "Am C")
		d.ticks(95)
		d.bar(2)
		d.ticks(1)
		d.expect("in bar 2", 0, "C G")
		d.expect("just before the middle", 47, "C G")
		d.expect("in the middle, when the next bar is unknown", 48, "G -")
		d.loop(3, 1, 2, 1, "Am")
		d.expect("in the middle", 48, "G Am")
		d.loop(2, 2, 2, 0, "F")
		d.expect("after a correction", 48, "F Am")
		d.send(LoopBar{Bar: 2}.Message()...)
		d.send(LoopBar{Bar: 3}.Message()...)
		d.expect("after the loop went away", 48, "- -")
		d.leave()
		<-d.done
	})
}

// A loop that a sender said before it stopped, or before it was killed, says
// nothing about the bars of its next start.
func TestALoopEndsWithItsClock(t *testing.T) {
	for name, end := range map[string]func(d *desk){
		"Stop":         func(d *desk) { d.send(0xFC) },
		"a Bar Marker": func(d *desk) { d.bar(NotRunning) },
		// The race detector needs a byte between what the test read and what a timer
		// of the follower writes. This one is Active Sensing.
		"a sender that is gone": func(d *desk) { d.send(0xFE); time.Sleep(time.Second); synctest.Wait() },
	} {
		t.Run(name, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				d := newDesk(t)
				d.loop(1, 1, 1, 0, "Am")
				d.bar(1)
				d.ticks(1)
				d.expect("in the loop", 0, "Am -")
				end(d)
				d.bar(1)
				d.ticks(1)
				d.expect("after the next start", 0, "- -")
				d.leave()
				<-d.done
			})
		})
	}
}

// A tick can come between the bytes of a message, and the part gets each of them.
func TestATickInTheMiddleOfAMessage(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		d := newDesk(t)
		d.bar(1)
		d.ticks(1)
		message := examples(t)[0].message(t)
		message[5] = 1
		d.send(message[:9]...)
		d.ticks(1)
		d.send(message[9:]...)
		d.expect("after it", 1, "Am -")
		d.send(0xC4, 7, 8) // The kernel leaves out the status byte that repeats.
		d.close("0 bar 1 of 4/4", "10 wake at 1", "40 program 8", "40 program 9", "40 stop")
	})
}

func TestTheBarOfAPattern(t *testing.T) {
	cases := []struct {
		name                 string
		length, bars, rounds int
		want                 string
	}{
		{"as long as the pattern", 4, 4, 2, "1234 1234"},
		{"one bar", 1, 4, 8, "1 2 3 4 1 2 3 4"},
		{"half as long", 2, 4, 4, "12 34 12 34"},
		{"three bars", 3, 4, 4, "121 234 121 234"},
		{"five bars", 5, 4, 2, "11234 11234"},
		{"seven bars", 7, 4, 1, "1231234"},
		{"twelve bars", 12, 4, 1, "123412341234"},
		{"three bars and a pattern of eight", 3, 8, 4, "123 412 345 678"},
		{"a pattern of one bar", 3, 1, 1, "111"},
		{"a pattern of two bars", 3, 2, 2, "112 112"},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			var got []string
			for round := range c.rounds {
				bars := ""
				for place := range c.length {
					bars += fmt.Sprint(LoopBar{Place: place + 1, Length: c.length, Round: round}.PatternBar(c.bars) + 1)
				}
				got = append(got, bars)
			}
			if strings.Join(got, " ") != c.want {
				t.Errorf("the bars of the pattern are %q, want %q", strings.Join(got, " "), c.want)
			}
		})
	}
}

// The last bar of a loop leads back, whatever the lengths are, and never the first
// one of a loop that is longer than the pattern. The rounds go on after 127 with 0.
func TestThePatternEndsWithTheLoop(t *testing.T) {
	for length := 1; length <= 32; length++ {
		for bars := 1; bars <= 16; bars++ {
			var played []int
			for bar := range 256 * length {
				played = append(played, LoopBar{Place: bar%length + 1, Length: length, Round: bar / length % 128}.PatternBar(bars))
			}
			for i, bar := range played[1:] {
				last := played[i]
				if bar != last+1 && bar != 0 {
					t.Fatalf("a loop of %d and a pattern of %d: the bar %d of the pattern comes after %d", length, bars, bar, last)
				}
				if last == bars-1 && bar != 0 {
					t.Fatalf("a loop of %d and a pattern of %d: after its last bar comes %d", length, bars, bar)
				}
				if place := (i + 1) % length; last == bars-1 && length%bars == 0 && (i+1)%bars != 0 {
					t.Fatalf("a loop of %d and a pattern of %d: the last bar is at the place %d", length, bars, place)
				}
			}
			if length >= bars && played[length-1] != bars-1 {
				t.Errorf("a loop of %d and a pattern of %d ends with %d", length, bars, played[length-1])
			}
		}
	}
}

func TestThePatternWithoutALoopFollowsTheNumberOfTheBar(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		d := newDesk(t)
		d.bar(7)
		d.ticks(1)
		if got := d.diary.PatternBar(4); got != 2 {
			t.Errorf("bar 7 plays the bar %d of a pattern of 4, want 2", got)
		}
		d.loop(7, 1, 4, 0, "Am")
		if got := d.diary.PatternBar(4); got != 0 {
			t.Errorf("the first bar of the loop plays the bar %d, want 0", got)
		}
		d.leave()
		<-d.done
	})
}
