package main

import (
	"cmp"
	"errors"
	"fmt"
	"math"
	"slices"
	"sort"

	"github.com/liken-sh/liken/midi-operator/clock"
	"github.com/liken-sh/liken/midi-operator/midifile"
)

const (
	// drumChannel is channel 10, where General MIDI has the drums.
	drumChannel = 9

	// mostBars is how far the Bar Marker of a clock counts.
	mostBars = 8190

	// mostTogether is how many notes a part can begin in one tick of the clock. An
	// older synthesizer has 64 voices.
	mostTogether = 64

	// mostInASecond is how many notes a part can have in a second. A MIDI cable
	// carries 3,125 bytes, and a note with its end has 6. So half of the cable is left
	// for the clock and the other players.
	mostInASecond = 250
	// usualTempo is what the clock has at least, for that limit. The file can say
	// one that is much slower.
	usualTempo = 120
)

// A song is what one Sequencer plays of a file, in the bars of a clock.
type song struct {
	path                  string
	beats, unit           int
	quarterNotesPerMinute int

	notes []note
	// first has the index of the first note of each bar, and the end of the last one.
	first []int32

	channels []int  // of the file, from 1 to 16
	remark   string // what a person should know of how it plays, or ""
}

// A note begins at a tick of its bar, and at the part of the next tick after it, in
// 1/65536. Its length is in ticks.
type note struct {
	tick, after   uint16
	length        int32
	key, velocity byte
}

// isSilent reports whether the file has nothing for the channel of the Sequencer.
func (s *song) isSilent() bool { return len(s.channels) == 0 }

func (s *song) bars() int { return len(s.first) - 1 }

func (s *song) bar(number int) []note { return s.notes[s.first[number]:s.first[number+1]] }

// arrange returns what a Sequencer on a channel, from 1 to 16, plays of a file. named
// is whether the file's name says that it's drums.
func arrange(file midifile.Song, channel int, named bool) (*song, error) {
	if len(file.Notes) == 0 {
		return nil, errors.New("the file has no notes")
	}
	bars, main, err := barsOf(file)
	if err != nil {
		return nil, err
	}
	s := &song{beats: main.Beats, unit: main.Unit, quarterNotesPerMinute: min(int(math.Round(tempoOf(file))), 999)}
	for _, b := range bars {
		if b.length%lengthOf(file, main) != 0 {
			s.remark = "Bars of another meter get rests at their end, so that the next bar begins with the clock's"
		}
	}
	last := bars[len(bars)-1]
	s.first = make([]int32, last.number+last.takes+1)
	s.fill(file, bars, partOf(file, channel, named))
	switch {
	case isHalf(file, main):
		s.joinBars()
	case s.beats == s.unit: // 2/2 has the bars of 4/4, which is what a clock says.
		s.beats, s.unit = 4, 4
	}
	switch {
	case len(s.channels) > 0:
	case channel-1 == drumChannel:
		s.remark = fmt.Sprintf("Silent, because the file has no drums on channel %d. If all of it is drums, put the word drums into its name or its folder", drumChannel+1)
	default:
		s.remark = fmt.Sprintf("Silent, because the file has only drums. A Sequencer on channel %d plays them", drumChannel+1)
	}
	return s, s.limit()
}

// isHalf reports whether the bars of a meter are half a bar of 4/4, as in the 2/4 of a
// march. Clocks and drum patterns are in 4/4, so two of these bars become one.
func isHalf(file midifile.Song, m midifile.Meter) bool {
	return lengthOf(file, m) == 2*file.TicksPerQuarterNote
}

// joinBars makes one bar of 4/4 from each two.
func (s *song) joinBars() {
	const half = 2 * clock.TicksPerQuarterNote
	first := []int32{0}
	for number := range s.bars() {
		if number%2 == 0 {
			first = append(first, s.first[number+1])
			continue
		}
		for index := s.first[number]; index < s.first[number+1]; index++ {
			s.notes[index].tick += half
		}
		first[len(first)-1] = s.first[number+1]
	}
	s.first, s.beats, s.unit = first, 4, 4
}

// partOf returns the channels of the file that a Sequencer plays, from 0 to 15. On the
// channel of the drums, that's the drums, and on any other one everything else. So one
// Sequencer beside our drums plays a whole song, and nobody has to know which channels
// a file has. A file with one part can have its drums on another channel, as some DAWs
// write them, when its name says so. Otherwise a piano would play the drum kit.
func partOf(file midifile.Song, channel int, named bool) (part [16]bool) {
	count := 0
	for _, each := range file.Notes {
		if !part[each.Channel] {
			part[each.Channel] = true
			count++
		}
	}
	for each := range part {
		drums := each == drumChannel || named && count == 1
		part[each] = part[each] && drums == (channel-1 == drumChannel)
	}
	return part
}

// A bar is one of the file, in its ticks.
type bar struct {
	start, length int
	meter         midifile.Meter
	// number is the bar of the clock that it begins in, from 0. takes is how many it
	// fills, and shift how much later its notes are, for a pickup.
	number, takes, shift int
}

func lengthOf(file midifile.Song, m midifile.Meter) int {
	return file.TicksPerQuarterNote * 4 * m.Beats / m.Unit
}

// barsOf returns the bars of the file, and the meter that most of them have. A clock
// has one meter, so each bar of the file begins with one of the clock. A shorter one
// gets rests at its end, or before it when it's a pickup.
func barsOf(file midifile.Song) ([]bar, midifile.Meter, error) {
	bars, err := cut(file)
	if err != nil {
		return nil, midifile.Meter{}, err
	}
	// Many files begin with a bar that only selects sounds. The music begins with the
	// clock, for all parts of the file alike.
	for len(bars) > 1 && bars[1].start <= file.Notes[0].Start {
		bars = bars[1:]
	}
	count := map[int]int{}
	for _, b := range bars {
		if b.length == lengthOf(file, b.meter) {
			count[b.length]++
		}
	}
	main, most := bars[0].meter, 0
	for _, b := range bars {
		if count[b.length] > most && b.length == lengthOf(file, b.meter) {
			main, most = b.meter, count[b.length]
		}
	}
	if main.Beats > 127 || 4*clock.TicksPerQuarterNote*main.Beats%main.Unit != 0 {
		return nil, main, fmt.Errorf("a MIDI clock can't count a bar of %d/%d", main.Beats, main.Unit)
	}

	length, number, others := lengthOf(file, main), 0, 0
	if isHalf(file, main) && bars[0].length < length {
		number = 1 // The pickup is the end of the first two bars.
	}
	other := main
	for index := range bars {
		b := &bars[index]
		b.number, b.takes = number, (b.length+length-1)/length
		if number += b.takes; number > mostBars {
			return nil, main, errLong
		}
		switch pickup := index == 0 && b.length < length; {
		case b.length%length == 0:
		case pickup:
			b.shift = length - b.length
		case index < len(bars)-1 || b.length > length:
			others++
			other = b.meter
		}
	}
	if 8*others > len(bars) {
		if lengthOf(file, other) == length {
			return nil, main, errors.New("the file has bars of several lengths, and a clock has one meter")
		}
		return nil, main, fmt.Errorf("%d of the %d bars aren't in %d/%d, such as the ones in %d/%d, and a clock has one meter",
			others, len(bars), main.Beats, main.Unit, other.Beats, other.Unit)
	}
	return bars, main, nil
}

var errLong = fmt.Errorf("the file has more than the %d bars that a MIDI clock can count", mostBars)

// cut returns the bars as the file has them, without the clock.
func cut(file midifile.Song) ([]bar, error) {
	meters := []midifile.Meter{{Beats: 4, Unit: 4}}
	for _, next := range file.Meters {
		switch last := &meters[len(meters)-1]; {
		case next.At == last.At:
			*last = next
		case next.Beats != last.Beats || next.Unit != last.Unit:
			meters = append(meters, next)
		}
	}
	var bars []bar
	last := file.Notes[len(file.Notes)-1].Start
	for index, m := range meters {
		length := lengthOf(file, m)
		if m.Beats == 0 || length == 0 || file.TicksPerQuarterNote*4*m.Beats%m.Unit != 0 {
			return nil, fmt.Errorf("the file has the meter %d/%d, which its %d ticks in a quarter note can't count", m.Beats, m.Unit, file.TicksPerQuarterNote)
		}
		end := last + 1
		if index+1 < len(meters) {
			end = meters[index+1].At
		} else {
			// A program can put the end of the last note a little after the last bar,
			// so the end of the file counts only when it's at the end of a bar.
			if (file.Length-m.At)%length == 0 {
				end = max(end, file.Length)
			}
			if end <= m.At {
				break // Nothing comes after this change.
			}
			end += (length - (end-m.At)%length) % length
		}
		if (end-m.At)/length > mostBars {
			return nil, errLong
		}
		for at := m.At; at < end; at += length {
			bars = append(bars, bar{start: at, length: min(length, end-at), meter: m})
		}
		if len(bars) > mostBars {
			return nil, errLong
		}
	}
	return bars, nil
}

// tempoOf returns the tempo that the file has for the longest time.
func tempoOf(file midifile.Song) float64 {
	lasts := map[float64]int{}
	best, at, now := 120.0, 0, 120.0
	count := func(until int) {
		if lasts[now] += until - at; lasts[now] > lasts[best] {
			best = now
		}
		at = until
	}
	for _, each := range file.Tempos {
		count(each.At)
		now = each.QuarterNotesPerMinute
	}
	count(file.Length)
	if lasts[best] == 0 {
		return now
	}
	return best
}

// fill puts the notes of the part into their bars.
func (s *song) fill(file midifile.Song, bars []bar, part [16]bool) {
	const ticks = clock.TicksPerQuarterNote
	type placed struct {
		bar int
		note
	}
	var pedals [16][]midifile.Pedal
	for _, each := range file.Pedals {
		// Only the moves count, so that a search finds the next one up.
		if moves := pedals[each.Channel]; each.Down != (len(moves) > 0 && moves[len(moves)-1].Down) {
			pedals[each.Channel] = append(moves, each)
		}
	}
	var all []placed
	var heard [16]bool
	division, here := file.TicksPerQuarterNote, 0
	longest := s.bars() * 4 * ticks * s.beats / s.unit
	for _, each := range file.Notes {
		if !part[each.Channel] {
			continue
		}
		heard[each.Channel] = true
		for here+1 < len(bars) && bars[here+1].start <= each.Start {
			here++
		}
		b := bars[here]
		end := each.Start + each.Length
		if each.Open { // Only a mistake leaves a note on, so it ends with its bar.
			end = min(end, b.start+b.length)
		}
		end = held(pedals[each.Channel], end, file.Length)
		length := lengthOf(file, midifile.Meter{Beats: s.beats, Unit: s.unit})
		from := each.Start - b.start + b.shift
		begins := from % length * ticks
		n := note{
			tick: uint16(begins / division), after: uint16(begins % division << 16 / division),
			key: each.Key, velocity: each.Velocity,
		}
		// It ends with the first tick after its end, and sounds for a tick or more.
		stops := (begins + (end-each.Start)*ticks + division - 1) / division
		least := int(n.tick) + 1
		if n.after > 0 {
			least++
		}
		n.length = int32(min(max(stops, least)-int(n.tick), longest))
		all = append(all, placed{b.number + from/length, n})
	}
	// On a MIDI cable, each note of a chord takes a millisecond. The low ones go
	// first: they are the bass of a chord, and the kick and the snare of the drums.
	slices.SortStableFunc(all, func(a, b placed) int {
		return cmp.Or(cmp.Compare(a.bar, b.bar), cmp.Compare(a.tick, b.tick), cmp.Compare(a.after, b.after),
			cmp.Compare(a.key, b.key), cmp.Compare(b.velocity, a.velocity))
	})
	// Two channels of one part can have the same note.
	all = slices.CompactFunc(all, func(a, b placed) bool {
		return a.bar == b.bar && a.tick == b.tick && a.after == b.after && a.key == b.key
	})
	s.notes = make([]note, len(all))
	for index, each := range all {
		s.notes[index] = each.note
		s.first[each.bar+1]++
	}
	for number := range s.bars() {
		s.first[number+1] += s.first[number]
	}
	for channel, has := range heard {
		if has {
			s.channels = append(s.channels, channel+1)
		}
	}
}

// held returns when a note ends whose key goes up at a time. While the sustain pedal
// is down, that's when the pedal goes up. The moves of the pedal alternate. One that
// goes down when the key goes up is for the next notes.
func held(moves []midifile.Pedal, up, end int) int {
	next := sort.Search(len(moves), func(i int) bool { return moves[i].At >= up })
	switch {
	case next == 0 || !moves[next-1].Down:
		return up
	case next < len(moves):
		return moves[next].At
	}
	return max(up, end)
}

// limit returns why the notes are too many, or nil.
func (s *song) limit() error {
	tempo := max(s.quarterNotesPerMinute, usualTempo)
	most := mostInASecond * 60 * 4 * s.beats / s.unit / tempo
	together := 0
	for number := range s.bars() {
		notes := s.bar(number)
		if len(notes) > max(most, 1) {
			return fmt.Errorf("bar %d has %d notes, and a MIDI cable can't carry more than %d beside the clock", number+1, len(notes), most)
		}
		for index, each := range notes {
			if index == 0 || each.tick != notes[index-1].tick {
				together = 0
			}
			if together++; together > mostTogether {
				return fmt.Errorf("bar %d has more than %d notes in one tick of the clock, which no synthesizer can play", number+1, mostTogether)
			}
		}
	}
	return nil
}
