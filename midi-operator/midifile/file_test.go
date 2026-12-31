package midifile

import (
	"encoding/binary"
	"reflect"
	"strings"
	"testing"
)

func TestAFileReadsBackAsItWasWritten(t *testing.T) {
	want := File{
		TicksPerQuarterNote: 480, QuarterNotesPerMinute: 96, Beats: 6, Unit: 8, Length: 5760,
		Notes: []Note{
			{Start: 0, Length: 100, Channel: 9, Key: 36, Velocity: 112},
			{Start: 0, Length: 940, Channel: 9, Key: 49, Velocity: 90},
			// The next stroke begins where this one ends.
			{Start: 240, Length: 240, Channel: 9, Key: 38, Velocity: 30},
			{Start: 480, Length: 100, Channel: 9, Key: 38, Velocity: 112},
			// This wait needs a number of three bytes.
			{Start: 5000, Length: 100, Channel: 9, Key: 36, Velocity: 1},
		},
	}
	got, err := Read(want.Bytes())
	if err != nil || !reflect.DeepEqual(got, want) {
		t.Errorf("read\n%+v, %v\nwant\n%+v", got, err, want)
	}
	if got.Bars() != 4 {
		t.Errorf("the file has %d bars, want 4", got.Bars())
	}
	long := File{TicksPerQuarterNote: 480, QuarterNotesPerMinute: 96, Beats: 4, Unit: 4, Length: 1920 * 1200}
	if got, err := Read(long.Bytes()); err != nil || got.Bars() != 1200 {
		t.Errorf("read %d bars, %v, want 1200", got.Bars(), err)
	}
}

// chunks makes a file of format 1 from the bytes of its tracks.
func chunks(division uint16, tracks ...string) []byte {
	file := []byte("MThd\x00\x00\x00\x06\x00\x01\x00")
	file = append(file, byte(len(tracks)))
	file = binary.BigEndian.AppendUint16(file, division)
	for _, track := range tracks {
		file = append(file, "MTrk"...)
		file = binary.BigEndian.AppendUint32(file, uint32(len(track)))
		file = append(file, track...)
	}
	return file
}

func TestAFileOfAnotherProgram(t *testing.T) {
	file := chunks(96,
		// A name, the tempo, 3/4, and a later tempo.
		"\x00\xFF\x03\x02Hi\x00\xFF\x51\x03\x07\xA1\x20\x00\xFF\x58\x04\x03\x02\x18\x08\x10\xFF\x51\x03\x0F\x42\x40\x00\xFF\x2F\x00",
		// A bank, a program, a private message, a note that ends with velocity 0
		// and no status byte, and one that never ends.
		"\x00\xB9\x00\x00\x00\xC9\x08\x00\xF0\x02\x41\xF7\x00\x99\x24\x64\x0C\x24\x00\x0C\x26\x50\x00\xFF\x01\x01x\x24\x2A\x40\x00\x2A\x00\x82\x00\xFF\x2F\x00",
	)
	file = append(file, "XYZW\x00\x00\x00\x01!"...) // A chunk that nobody knows.
	got, err := Read(file)
	want := File{
		TicksPerQuarterNote: 96, QuarterNotesPerMinute: 120, Beats: 3, Unit: 4, Length: 316,
		Notes: []Note{
			{Start: 0, Length: 12, Channel: 9, Key: 36, Velocity: 100},
			{Start: 24, Length: 292, Channel: 9, Key: 38, Velocity: 80},
			{Start: 60, Length: 0, Channel: 9, Key: 42, Velocity: 64},
		},
	}
	if err != nil || !reflect.DeepEqual(got, want) {
		t.Errorf("read\n%+v, %v\nwant\n%+v", got, err, want)
	}
}

func TestASongKeepsItsChangesAndItsPedal(t *testing.T) {
	file := chunks(96,
		"\x00\xFF\x51\x03\x07\xA1\x20\x00\xFF\x58\x04\x01\x02\x18\x08\x60\xFF\x58\x04\x04\x02\x18\x08\x60\xFF\x51\x03\x0F\x42\x40\x00\xFF\x2F\x00",
		// The pedal goes down, and half up, which counts as up.
		"\x00\xB0\x40\x7F\x00\x90\x3C\x50\x30\x80\x3C\x00\x30\xB0\x40\x20\x00\x90\x40\x50\x10\xFF\x2F\x00",
	)
	file = append(file, 0x1A, 0, 0) // Some programs leave a few bytes behind the last track.
	got, err := ReadSong(file)
	want := Song{
		TicksPerQuarterNote: 96, Length: 192,
		Notes:  []Note{{Start: 0, Length: 48, Key: 60, Velocity: 80}, {Start: 96, Length: 16, Key: 64, Velocity: 80, Open: true}},
		Tempos: []Tempo{{0, 120}, {192, 60}},
		Meters: []Meter{{0, 1, 4}, {96, 4, 4}},
		Pedals: []Pedal{{At: 0, Down: true}, {At: 96}},
	}
	if err != nil || !reflect.DeepEqual(got, want) {
		t.Errorf("read\n%+v, %v\nwant\n%+v", got, err, want)
	}
}

// Anybody can put a file into the directory of a player.
func FuzzReadSong(f *testing.F) {
	f.Add(File{TicksPerQuarterNote: 480, QuarterNotesPerMinute: 96, Beats: 6, Unit: 8, Length: 5760, Notes: []Note{{Length: 100, Channel: 9, Key: 36, Velocity: 112}}}.Bytes())
	f.Add(chunks(96, "\x00\xB0\x40\x7F\x00\x90\x3C\x50\x30\x3C\x00\x30\xB0\x40\x00", "\x00\xF0\x02\x41\xF7\x00\xFF\x58\x04\x03\x02\x18\x08\x00\xFF\x2F\x00"))
	f.Fuzz(func(t *testing.T, data []byte) {
		s, err := ReadSong(data)
		if err != nil {
			return
		}
		// Each event of the file has at least two bytes.
		if events := len(s.Notes) + len(s.Tempos) + len(s.Meters) + len(s.Pedals); events > len(data)/2 {
			t.Errorf("%d bytes became %d events", len(data), events)
		}
		for _, note := range s.Notes {
			if note.Key > 127 || note.Velocity == 0 || note.Velocity > 127 || note.Start < 0 || note.Length < 0 || note.Start+note.Length > s.Length {
				t.Errorf("the note %+v isn't one, in a file of %d ticks", note, s.Length)
			}
		}
	})
}

func TestAFileThatCannotBeRead(t *testing.T) {
	good := chunks(96, "\x00\x99\x24\x64\x0C\x99\x24\x00\x00\xFF\x2F\x00")
	sequences := append([]byte(nil), good...)
	sequences[9] = 2
	more := append(append([]byte(nil), good...), "MTr"...)
	more[11] = 2 // The header says that there is one more track.
	cases := []struct {
		name string
		file []byte
		want string
	}{
		{"nothing", nil, "this isn't a Standard MIDI File"},
		{"something else", []byte("RIFF\x00\x00\x00\x06WAVEfm"), "this isn't a Standard MIDI File"},
		{"format 2", sequences, "the file has format 2, want 0 or 1"},
		{"seconds", chunks(0xE728, ""), "the file counts its time in seconds, want ticks in a quarter note"},
		{"half a track", good[:len(good)-3], "the file is cut off in the middle, export or copy it again"},
		{"half a chunk", more, "the file is cut off in the middle, export or copy it again"},
		{"half a note", chunks(96, "\x00\x99\x24"), "the file is cut off in the middle, export or copy it again"},
		{"a wait and no event", chunks(96, "\x00"), "the file is cut off in the middle, export or copy it again"},
		{"half a wait", chunks(96, "\x81"), "the file is cut off in the middle, export or copy it again"},
		{"half a meta event", chunks(96, "\x00\xFF"), "the file is cut off in the middle, export or copy it again"},
		{"no length", chunks(96, "\x00\xFF\x51"), "the file is cut off in the middle, export or copy it again"},
		{"half a tempo", chunks(96, "\x00\xFF\x51\x03\x07"), "the file is cut off in the middle, export or copy it again"},
		{"half a private message", chunks(96, "\x00\xF0"), "the file is cut off in the middle, export or copy it again"},
		{"a long number", chunks(96, "\x81\x81\x81\x81\x01"), "the file has a number of more than 4 bytes"},
		{"a key over 127", chunks(96, "\x00\x99\xC8\x64\x00\xFF\x2F\x00"), "the file has a byte over 127 in a note or a controller"},
		{"no status", chunks(96, "\x00\x24\x64"), "the file has something else where an event should begin"},
		{"two meters", chunks(96, "\x00\xFF\x58\x04\x03\x02\x18\x08\x00\xFF\x58\x04\x04\x02\x18\x08\x00\xFF\x2F\x00"), "the file changes its meter, want one meter"},
		{"a strange unit", chunks(96, "\x00\xFF\x58\x04\x03\x09\x18\x08"), "the file has a meter with the unit 2^9, want 64 or less"},
		{"no beats", chunks(96, "\x00\xFF\x58\x04\x00\x02\x18\x08\x00\xFF\x2F\x00"), "the file has the meter 0/4, which its 96 ticks in a quarter note can't count"},
		{"a unit that is too short", chunks(8, "\x00\xFF\x58\x04\x03\x06\x18\x08\x00\xFF\x2F\x00"), "the file has the meter 3/64, which its 8 ticks in a quarter note can't count"},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			if _, err := Read(c.file); err == nil || !strings.Contains(err.Error(), c.want) {
				t.Errorf("the error is %v, want %s", err, c.want)
			}
		})
	}
}
