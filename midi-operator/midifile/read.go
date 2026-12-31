package midifile

import (
	"cmp"
	"encoding/binary"
	"errors"
	"fmt"
	"slices"
)

// Read reads a file that is one pattern. Its tempo is the one at the start, and it
// has one meter.
func Read(data []byte) (File, error) {
	song, err := ReadSong(data)
	if err != nil {
		return File{}, err
	}
	f := File{TicksPerQuarterNote: song.TicksPerQuarterNote, QuarterNotesPerMinute: 120, Beats: 4, Unit: 4, Length: song.Length, Notes: song.Notes}
	for index := range f.Notes {
		f.Notes[index].Open = false
	}
	for _, tempo := range song.Tempos {
		if tempo.At == 0 {
			f.QuarterNotesPerMinute = tempo.QuarterNotesPerMinute
		}
	}
	for index, meter := range song.Meters {
		if first := song.Meters[0]; index > 0 && (meter.Beats != first.Beats || meter.Unit != first.Unit) {
			return File{}, errors.New("the file changes its meter, want one meter")
		}
		f.Beats, f.Unit = meter.Beats, meter.Unit
	}
	// A bar that isn't a whole number of ticks can't be counted.
	if f.Beats == 0 || f.TicksPerQuarterNote*4*f.Beats%f.Unit != 0 || f.BarLength() == 0 {
		return File{}, fmt.Errorf("the file has the meter %d/%d, which its %d ticks in a quarter note can't count", f.Beats, f.Unit, f.TicksPerQuarterNote)
	}
	return f, nil
}

// ReadSong reads a file of format 0 or 1, and joins its tracks. The file can be
// anybody's: reading takes time and memory in proportion to its size.
func ReadSong(data []byte) (Song, error) {
	kind, header, rest, err := chunk(data)
	if err != nil || kind != headerChunk || len(header) < 6 {
		return Song{}, errors.New("this isn't a Standard MIDI File")
	}
	if format := binary.BigEndian.Uint16(header); format > 1 {
		return Song{}, fmt.Errorf("the file has format %d, want 0 or 1", format)
	}
	division := binary.BigEndian.Uint16(header[4:])
	if division == 0 || division >= 0x8000 {
		return Song{}, errors.New("the file counts its time in seconds, want ticks in a quarter note")
	}
	s := Song{TicksPerQuarterNote: int(division)}
	for missing := int(binary.BigEndian.Uint16(header[2:])); len(rest) > 0; {
		var body []byte
		if kind, body, rest, err = chunk(rest); err != nil {
			if missing <= 0 {
				break // Some programs leave a few bytes behind the last track.
			}
			return Song{}, err
		}
		if kind != trackChunk { // The standard says to skip a chunk that we don't know.
			continue
		}
		missing--
		t := track{song: &s, data: body}
		if err := t.read(); err != nil {
			return Song{}, err
		}
	}
	slices.SortStableFunc(s.Notes, func(a, b Note) int { return cmp.Compare(a.Start, b.Start) })
	slices.SortStableFunc(s.Tempos, func(a, b Tempo) int { return cmp.Compare(a.At, b.At) })
	slices.SortStableFunc(s.Meters, func(a, b Meter) int { return cmp.Compare(a.At, b.At) })
	slices.SortStableFunc(s.Pedals, func(a, b Pedal) int { return cmp.Compare(a.At, b.At) })
	return s, nil
}

var errShort = errors.New("the file is cut off in the middle, export or copy it again")

func chunk(data []byte) (kind string, body, rest []byte, err error) {
	if len(data) < 8 {
		return "", nil, nil, errShort
	}
	length := uint64(binary.BigEndian.Uint32(data[4:]))
	if uint64(len(data)-8) < length {
		return "", nil, nil, errShort
	}
	return string(data[:4]), data[8 : 8+length], data[8+length:], nil
}

type track struct {
	song   *Song
	data   []byte
	at     int
	status byte
	// sounding has the index of each note that hasn't ended, by channel and key.
	sounding map[[2]byte]int
}

func (t *track) read() error {
	t.sounding = map[[2]byte]int{}
	for len(t.data) > 0 {
		wait, err := t.number()
		if err != nil {
			return err
		}
		t.at += wait
		ended, err := t.event()
		if err != nil {
			return err
		}
		if ended {
			break
		}
	}
	t.song.Length = max(t.song.Length, t.at)
	for _, index := range t.sounding {
		t.end(index)
		t.song.Notes[index].Open = true
	}
	return nil
}

func (t *track) event() (ended bool, err error) {
	if len(t.data) == 0 {
		return false, errShort
	}
	// Without a status byte, the one of the last channel message counts.
	status := t.status
	if t.data[0] >= 0x80 {
		status = t.data[0]
		t.data = t.data[1:]
	}
	switch {
	case status == metaEvent:
		return t.meta()
	case status == 0xF0 || status == 0xF7:
		length, err := t.number()
		if err != nil {
			return false, err
		}
		_, err = t.take(length)
		return false, err
	case status >= 0x80 && status < 0xF0:
		t.status = status
		return false, t.channelMessage()
	}
	return false, errors.New("the file has something else where an event should begin")
}

func (t *track) meta() (ended bool, err error) {
	kind, err := t.take(1)
	if err != nil {
		return false, err
	}
	length, err := t.number()
	if err != nil {
		return false, err
	}
	body, err := t.take(length)
	if err != nil {
		return false, err
	}
	switch {
	case kind[0] == metaEndOfTrack:
		return true, nil
	case kind[0] == metaTempo && length == 3:
		if tempo := int(body[0])<<16 | int(body[1])<<8 | int(body[2]); tempo > 0 {
			t.song.Tempos = append(t.song.Tempos, Tempo{t.at, float64(microsecondsPerMinute) / float64(tempo)})
		}
	case kind[0] == metaTimeSignature && length >= 2:
		if body[1] > 6 {
			return false, fmt.Errorf("the file has a meter with the unit 2^%d, want 64 or less", body[1])
		}
		t.song.Meters = append(t.song.Meters, Meter{t.at, int(body[0]), 1 << body[1]})
	}
	return false, nil
}

func (t *track) channelMessage() error {
	length := 2
	if kind := t.status & 0xF0; kind == 0xC0 || kind == 0xD0 {
		length = 1
	}
	body, err := t.take(length)
	if err != nil {
		return err
	}
	for _, b := range body {
		if b >= 0x80 {
			return errors.New("the file has a byte over 127 in a note or a controller, export or copy it again")
		}
	}
	kind, channel := t.status&0xF0, t.status&0x0F
	if kind == 0xB0 && body[0] == sustainPedal {
		t.song.Pedals = append(t.song.Pedals, Pedal{t.at, channel, body[1] >= 64})
	}
	if kind != 0x80 && kind != 0x90 {
		return nil
	}
	name := [2]byte{channel, body[0]}
	if index, ok := t.sounding[name]; ok {
		t.end(index)
		delete(t.sounding, name)
	}
	if kind == 0x90 && body[1] > 0 { // A start with velocity 0 is an end.
		t.sounding[name] = len(t.song.Notes)
		t.song.Notes = append(t.song.Notes, Note{Start: t.at, Channel: channel, Key: body[0], Velocity: body[1]})
	}
	return nil
}

func (t *track) end(index int) {
	note := &t.song.Notes[index]
	note.Length = t.at - note.Start
}

func (t *track) take(length int) ([]byte, error) {
	if length > len(t.data) {
		return nil, errShort
	}
	taken := t.data[:length]
	t.data = t.data[length:]
	return taken, nil
}

// number reads a number of variable length, of 4 bytes at most.
func (t *track) number() (int, error) {
	number := 0
	for range 4 {
		b, err := t.take(1)
		if err != nil {
			return 0, err
		}
		number = number<<7 | int(b[0]&0x7F)
		if b[0] < 0x80 {
			return number, nil
		}
	}
	return 0, errors.New("the file has a number of more than 4 bytes")
}
