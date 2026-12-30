package midifile

import (
	"cmp"
	"encoding/binary"
	"errors"
	"fmt"
	"slices"
)

// Read reads a file of format 0 or 1, and joins its tracks.
func Read(data []byte) (File, error) {
	f := File{QuarterNotesPerMinute: 120, Beats: 4, Unit: 4}
	kind, header, rest, err := chunk(data)
	if err != nil || kind != headerChunk || len(header) < 6 {
		return File{}, errors.New("this isn't a Standard MIDI File")
	}
	if format := binary.BigEndian.Uint16(header); format > 1 {
		return File{}, fmt.Errorf("the file has format %d, want 0 or 1", format)
	}
	division := binary.BigEndian.Uint16(header[4:])
	if division == 0 || division >= 0x8000 {
		return File{}, errors.New("the file counts its time in seconds, want ticks in a quarter note")
	}
	f.TicksPerQuarterNote = int(division)

	meters := map[[2]int]bool{}
	for len(rest) > 0 {
		var body []byte
		if kind, body, rest, err = chunk(rest); err != nil {
			return File{}, err
		}
		if kind != trackChunk { // The standard says to skip a chunk that we don't know.
			continue
		}
		t := track{file: &f, data: body, meters: meters}
		if err := t.read(); err != nil {
			return File{}, err
		}
	}
	if len(meters) > 1 {
		return File{}, errors.New("the file changes its meter, want one meter")
	}
	for meter := range meters {
		f.Beats, f.Unit = meter[0], meter[1]
	}
	// A bar that isn't a whole number of ticks can't be counted.
	if f.Beats == 0 || f.TicksPerQuarterNote*4*f.Beats%f.Unit != 0 || f.BarLength() == 0 {
		return File{}, fmt.Errorf("the file has the meter %d/%d, which its %d ticks in a quarter note can't count", f.Beats, f.Unit, f.TicksPerQuarterNote)
	}
	slices.SortStableFunc(f.Notes, func(a, b Note) int { return cmp.Compare(a.Start, b.Start) })
	return f, nil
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
	file   *File
	meters map[[2]int]bool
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
	t.file.Length = max(t.file.Length, t.at)
	for _, index := range t.sounding { // notes that the file never ends
		t.end(index)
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
	case kind[0] == metaTempo && length == 3 && t.at == 0:
		if tempo := int(body[0])<<16 | int(body[1])<<8 | int(body[2]); tempo > 0 {
			t.file.QuarterNotesPerMinute = float64(microsecondsPerMinute) / float64(tempo)
		}
	case kind[0] == metaTimeSignature && length >= 2:
		if body[1] > 6 {
			return false, fmt.Errorf("the file has a meter with the unit 2^%d, want 64 or less", body[1])
		}
		t.meters[[2]int{int(body[0]), 1 << body[1]}] = true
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
	kind, channel := t.status&0xF0, t.status&0x0F
	if kind != 0x80 && kind != 0x90 {
		return nil
	}
	name := [2]byte{channel, body[0]}
	if index, ok := t.sounding[name]; ok {
		t.end(index)
		delete(t.sounding, name)
	}
	if kind == 0x90 && body[1] > 0 { // A start with velocity 0 is an end.
		t.sounding[name] = len(t.file.Notes)
		t.file.Notes = append(t.file.Notes, Note{Start: t.at, Channel: channel, Key: body[0], Velocity: body[1]})
	}
	return nil
}

func (t *track) end(index int) {
	note := &t.file.Notes[index]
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
