package clock

import (
	"bytes"

	"github.com/liken-sh/liken/midi-operator/chord"
)

// A LoopBar is what the sender of a clock says about one bar of a chord loop. The
// page docs/content/docs/reference/clock-messages.md describes the message. One
// with a Length of 0 takes back what was said about the bar.
type LoopBar struct {
	Bar int // its number, as in the Bar Marker

	Place, Length int  // the place of the bar in the loop, from 1, and the bars of the loop
	Round         int  // how often the loop went around before, from 0 to 127 and then again
	Taught        bool // Somebody teaches the loop, and Chords has what was heard so far.

	Chords [2]LoopChord // The ones that aren't there have a Beat of 0, and are the last.
}

// A LoopChord begins at a beat of its bar, which counts from 1.
type LoopChord struct {
	Beat int
	chord.Chord
}

const loopMessageSize = 24

// loopMessage begins the message: a SysEx without a maker, two letters, and the
// version.
var loopMessage = []byte{0xF0, 0x7D, 'l', 'k', 1}

// Message returns the bytes that a sender writes.
func (b LoopBar) Message() []byte {
	message := make([]byte, 0, loopMessageSize)
	message = append(message, loopMessage...)
	taught := byte(0)
	if b.Taught {
		taught = 1
	}
	message = append(message, byte(b.Bar&0x7F), byte(b.Bar>>7&0x7F), byte(b.Place), byte(b.Length), byte(b.Round), taught)
	for _, c := range b.Chords {
		message = append(message, byte(c.Beat), byte(c.Root), byte(c.Bass), byte(c.Third), byte(c.Fifth), byte(c.Seventh))
	}
	return append(message, 0xF7)
}

// ReadLoopBar reads a whole SysEx message, and returns false for any other one.
func ReadLoopBar(message []byte) (LoopBar, bool) {
	if len(message) != loopMessageSize || !bytes.HasPrefix(message, loopMessage) {
		return LoopBar{}, false
	}
	m := message[len(loopMessage):]
	b := LoopBar{Bar: int(m[0]) | int(m[1])<<7, Place: int(m[2]), Length: int(m[3]), Round: int(m[4]), Taught: m[5] == 1}
	if b.Place > b.Length || b.Place == 0 && b.Length > 0 {
		return LoopBar{}, false
	}
	for i := range b.Chords {
		c := m[6+6*i:]
		if c[1] > 11 || c[2] > 11 {
			return LoopBar{}, false
		}
		b.Chords[i] = LoopChord{int(c[0]), chord.Chord{Root: int(c[1]), Bass: int(c[2]), Third: int(c[3]), Fifth: int(c[4]), Seventh: int(c[5])}}
	}
	return b, true
}

// PatternBar returns the bar of a pattern, from 0, that this bar of a loop plays.
// A pattern leads back to its first bar in its last one, so the loop ends with that,
// whatever its length is. What doesn't fit is at the beginning, and plays the first
// bars of the pattern. A loop that is shorter than the pattern goes around until it
// is as long, and that counts as one loop.
func (b LoopBar) PatternBar(bars int) int {
	// Only a power of 2 fits into the 128 rounds that the message can count.
	rounds := 1
	for rounds*b.Length < bars && rounds < 128 {
		rounds *= 2
	}
	bar, all := b.Round%rounds*b.Length+b.Place-1, rounds*b.Length
	if first := all % bars; bar >= first {
		return (bar - first) % bars
	}
	return bar
}

// loops has what the sender said about the bar that plays and the next ones, by
// the last bits of their numbers.
type loops [4]LoopBar

func (l *loops) add(b LoopBar) { l[b.Bar%len(l)] = b }

func (l *loops) at(bar int) (LoopBar, bool) {
	if bar < 1 || l[bar%len(l)].Bar != bar || l[bar%len(l)].Length == 0 {
		return LoopBar{}, false
	}
	return l[bar%len(l)], true
}

// Loop returns what the sender said about the bar in BarNumber, and false when that
// bar is in no loop. A correction can come at any time, also in the bar.
func (f *Follower) Loop() (LoopBar, bool) { return f.loops.at(f.BarNumber) }

// PatternBar returns which bar of a pattern plays in the bar in BarNumber, from 0.
// Without a loop, the number of the bar says it. So all parts play the end of their
// patterns together, also one that began late.
func (f *Follower) PatternBar(bars int) int {
	if loop, ok := f.Loop(); ok {
		return loop.PatternBar(bars)
	}
	return max(f.BarNumber-1, 0) % bars
}

// ChordAt returns the chord of the loop at a tick of the bar in BarNumber, and false
// when there is none or nobody knows it yet.
func (f *Follower) ChordAt(position int) (chord.Chord, bool) {
	loop, _ := f.Loop()
	var now LoopChord
	for _, each := range loop.Chords {
		if each.Beat != 0 && f.tickOf(each) <= position {
			now = each
		}
	}
	return now.Chord, now.Beat != 0
}

// ChordAfter returns the first chord that the loop says for after a tick of the bar
// in BarNumber, in this bar or in the next one. It can be the chord that plays
// already. It returns false when nobody knows one.
func (f *Follower) ChordAfter(position int) (chord.Chord, bool) {
	loop, _ := f.Loop()
	for _, each := range loop.Chords {
		if each.Beat != 0 && f.tickOf(each) > position {
			return each.Chord, true
		}
	}
	next, _ := f.loops.at(f.BarNumber + 1)
	return next.Chords[0].Chord, next.Chords[0].Beat != 0
}

func (f *Follower) tickOf(c LoopChord) int {
	if f.Unit == 0 {
		return 0
	}
	return (c.Beat - 1) * 4 * TicksPerQuarterNote / f.Unit
}
