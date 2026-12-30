package midifile

import (
	"cmp"
	"encoding/binary"
	"math"
	"math/bits"
	"slices"
)

// Bytes returns the file with one track.
func (f File) Bytes() []byte {
	type event struct {
		at      int
		message []byte
	}
	var events []event
	for _, note := range f.Notes {
		events = append(events,
			event{note.Start, []byte{0x90 | note.Channel, note.Key, note.Velocity}},
			event{note.Start + max(note.Length, 1), []byte{0x80 | note.Channel, note.Key, 0}})
	}
	// At one time, the end of a note comes before the start of the next. The
	// status of an end, 0x80, is the lower one.
	slices.SortStableFunc(events, func(a, b event) int {
		return cmp.Or(cmp.Compare(a.at, b.at), cmp.Compare(a.message[0]&0xF0, b.message[0]&0xF0))
	})

	tempo := uint32(math.Round(microsecondsPerMinute / f.QuarterNotesPerMinute))
	track := []byte{0, metaEvent, metaTempo, 3, byte(tempo >> 16), byte(tempo >> 8), byte(tempo)}
	track = append(track, 0, metaEvent, metaTimeSignature, 4,
		byte(f.Beats), byte(bits.TrailingZeros(uint(f.Unit))), byte(96/f.Unit), 8)
	at := 0
	for _, event := range events {
		track = appendNumber(track, event.at-at)
		track = append(track, event.message...)
		at = event.at
	}
	track = appendNumber(track, max(f.Length-at, 0))
	track = append(track, metaEvent, metaEndOfTrack, 0)

	file := append([]byte(headerChunk), 0, 0, 0, 6, 0, 0, 0, 1)
	file = binary.BigEndian.AppendUint16(file, uint16(f.TicksPerQuarterNote))
	file = append(file, trackChunk...)
	file = binary.BigEndian.AppendUint32(file, uint32(len(track)))
	return append(file, track...)
}

// appendNumber writes a number of variable length: seven bits in a byte, the
// highest first, with the top bit set in all but the last.
func appendNumber(to []byte, number int) []byte {
	if number >= 0x80 {
		to = appendContinued(to, number>>7)
	}
	return append(to, byte(number&0x7F))
}

func appendContinued(to []byte, number int) []byte {
	if number >= 0x80 {
		to = appendContinued(to, number>>7)
	}
	return append(to, byte(number&0x7F)|0x80)
}
