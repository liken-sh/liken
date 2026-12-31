package main

import (
	"encoding/binary"
	"fmt"
	"math/rand/v2"
	"slices"
	"strings"
	"testing"

	"github.com/liken-sh/liken/midi-operator/midifile"
)

// songOf is a file with a note on the first tick of each bar, whose key is the
// number of the bar.
func songOf(meters []midifile.Meter, bars ...int) midifile.Song {
	s := midifile.Song{TicksPerQuarterNote: q, Meters: meters}
	for _, start := range bars {
		s.Notes = append(s.Notes, midifile.Note{Start: start, Length: q, Key: byte(len(s.Notes) + 1), Velocity: 80})
	}
	s.Length = bars[len(bars)-1] + q
	return s
}

// places lists the notes as "bar.tick key".
func places(s *song) string {
	var list []string
	for number := range s.bars() {
		for _, n := range s.bar(number) {
			list = append(list, fmt.Sprintf("%d.%d %d", number+1, n.tick, n.key))
		}
	}
	return strings.Join(list, ", ")
}

// Each bar of a file begins with a bar of the clock.
func TestTheBarsOfAFileOnAClock(t *testing.T) {
	const bar = 4 * q
	ten := func(first, odd int) []int {
		starts := []int{0}
		for at := first; len(starts) < 5; at += bar {
			starts = append(starts, at)
		}
		starts = append(starts, starts[4]+odd)
		for len(starts) < 10 {
			starts = append(starts, starts[len(starts)-1]+bar)
		}
		return starts
	}
	march := []midifile.Meter{{At: 0, Beats: 2, Unit: 4}}
	cases := []struct {
		name string
		song midifile.Song
		want string
		bars int
	}{
		{"no meter is 4/4", songOf(nil, 0, bar), "1.0 1, 2.0 2", 2},
		{"3/4", songOf([]midifile.Meter{{At: 0, Beats: 3, Unit: 4}}, 0, 3*q), "1.0 1, 2.0 2", 2},
		{"a meter that is said again, also in a bar", songOf([]midifile.Meter{{At: 0, Beats: 4, Unit: 4}, {At: q, Beats: 4, Unit: 4}}, 0, bar), "1.0 1, 2.0 2", 2},
		{"a pickup of a quarter note is on beat 4", songOf([]midifile.Meter{{At: 0, Beats: 1, Unit: 4}, {At: q, Beats: 4, Unit: 4}}, 0, q, q+bar), "1.72 1, 2.0 2, 3.0 3", 3},
		{"a bar of 2/4 has rests at its end", songOf([]midifile.Meter{{At: 0, Beats: 4, Unit: 4}, {At: 4 * bar, Beats: 2, Unit: 4}, {At: 4*bar + 2*q, Beats: 4, Unit: 4}}, ten(bar, 2*q)...),
			"1.0 1, 2.0 2, 3.0 3, 4.0 4, 5.0 5, 6.0 6, 7.0 7, 8.0 8, 9.0 9, 10.0 10", 10},
		{"a bar of 6/4 takes two", songOf([]midifile.Meter{{At: 0, Beats: 4, Unit: 4}, {At: 4 * bar, Beats: 6, Unit: 4}, {At: 4*bar + 6*q, Beats: 4, Unit: 4}}, ten(bar, 6*q)...),
			"1.0 1, 2.0 2, 3.0 3, 4.0 4, 5.0 5, 7.0 6, 8.0 7, 9.0 8, 10.0 9, 11.0 10", 11},
		{"a last bar of 3/4", songOf([]midifile.Meter{{At: 0, Beats: 4, Unit: 4}, {At: 2 * bar, Beats: 3, Unit: 4}}, 0, bar, 2*bar), "1.0 1, 2.0 2, 3.0 3", 3},
		{"empty bars at the beginning, as many files have", songOf([]midifile.Meter{{At: 0, Beats: 1, Unit: 4}, {At: q, Beats: 4, Unit: 4}}, q+bar, q+2*bar), "1.0 1, 2.0 2", 2},
		{"a rest at the beginning of a bar stays", songOf(nil, bar+q, 2*bar), "1.24 1, 2.0 2", 2},
		// Marches and ragtime are in 2/4, and people play them on a clock in 4/4.
		{"two bars of 2/4 make one", songOf(march, 0, 2*q, 4*q), "1.0 1, 1.48 2, 2.0 3", 2},
		{"a pickup before 2/4", songOf([]midifile.Meter{{At: 0, Beats: 1, Unit: 8}, {At: q / 2, Beats: 2, Unit: 4}}, 0, q/2, q/2+2*q, q/2+4*q), "1.84 1, 2.0 2, 2.48 3, 3.0 4", 3},
		{"4/4 between 2/4", songOf([]midifile.Meter{{At: 0, Beats: 2, Unit: 4}, {At: 4 * q, Beats: 4, Unit: 4}, {At: 8 * q, Beats: 2, Unit: 4}}, 0, 2*q, 4*q, 8*q, 10*q, 12*q), "1.0 1, 1.48 2, 2.0 3, 3.0 4, 3.48 5, 4.0 6", 4},
		{"a change after the last note", songOf([]midifile.Meter{{At: 0, Beats: 4, Unit: 4}, {At: bar + q, Beats: 3, Unit: 4}}, 0, bar), "1.0 1, 2.0 2", 2},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			s, err := arrange(c.song, 1, false)
			must(t, err)
			if got := places(s); got != c.want || s.bars() != c.bars {
				t.Errorf("the notes are at %s in %d bars, want %s in %d", got, s.bars(), c.want, c.bars)
			}
		})
	}
	for _, half := range []midifile.Meter{{Beats: 2, Unit: 2}, {Beats: 2, Unit: 4}} {
		if s, err := arrange(songOf([]midifile.Meter{half}, 0), 1, false); err != nil || s.beats != 4 || s.unit != 4 {
			t.Errorf("%+v became %+v, %v, want 4/4", half, s, err)
		}
	}
}

func TestWhichChannelsOfAFileASequencerPlays(t *testing.T) {
	const noDrums, onlyDrums = "no drums on channel 10", "has only drums"
	cases := []struct {
		name    string
		file    []int
		named   bool // Its name says that it's drums.
		channel int
		want    []int
		remark  string
	}{
		{"all but the drums", []int{1, 2, 10}, false, 5, []int{1, 2}, ""},
		// The number of a channel in the file says nothing about the room.
		{"all but the drums, on a channel that the file has", []int{1, 2, 10}, false, 2, []int{1, 2}, ""},
		{"the drums", []int{1, 2, 10}, false, 10, []int{10}, ""},
		{"no drums in a file with several parts", []int{1, 2}, false, 10, nil, noDrums},
		{"a file with one part", []int{3}, false, 5, []int{3}, ""},
		{"a piano on the drums", []int{1}, false, 10, nil, noDrums},
		{"a file of drums", []int{10}, false, 10, []int{10}, ""},
		{"a file of drums on a piano", []int{10}, false, 5, nil, onlyDrums},
		{"drums that were written on channel 1", []int{1}, true, 10, []int{1}, ""},
		{"those on a piano", []int{1}, true, 5, nil, onlyDrums},
		{"a song with drums in its name", []int{1, 2, 10}, true, 5, []int{1, 2}, ""},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			file := midifile.Song{TicksPerQuarterNote: q, Length: 4 * q}
			for _, channel := range c.file {
				file.Notes = append(file.Notes, midifile.Note{Length: q, Channel: byte(channel - 1), Key: byte(channel), Velocity: 80})
			}
			s, err := arrange(file, c.channel, c.named)
			must(t, err)
			if fmt.Sprint(s.channels) != fmt.Sprint(c.want) || len(s.notes) != len(c.want) {
				t.Errorf("a Sequencer on channel %d plays %d notes of the channels %v, want %v", c.channel, len(s.notes), s.channels, c.want)
			}
			if !strings.Contains(s.remark, c.remark) || c.remark == "" && s.remark != "" {
				t.Errorf("the remark is %q, want %q", s.remark, c.remark)
			}
		})
	}
}

func TestWhichNamesAreOfDrums(t *testing.T) {
	for file, want := range map[string]bool{
		"drums/shuffle.mid": true, "Rock/Drum Loop 3.mid": true, "my_drumbeat.mid": true, "The Drummer of the Regiment.mid": false, "piano/humdrum.mid": false,
	} {
		if got := saysDrums(file); got != want {
			t.Errorf("%s is of drums: %t, want %t", file, got, want)
		}
	}
}

func TestHowLongANoteIs(t *testing.T) {
	down, up := midifile.Pedal{At: 10, Down: true}, midifile.Pedal{At: 3 * q}
	note := func(start, length int) midifile.Note {
		return midifile.Note{Start: start, Length: length, Key: 60, Velocity: 80}
	}
	open := note(q, 7*q)
	open.Open = true
	cases := []struct {
		name   string
		note   midifile.Note
		pedals []midifile.Pedal
		want   int32
	}{
		{"a quarter note", note(0, q), nil, 24},
		{"no length", note(0, 0), nil, 1},
		{"an end between two ticks", note(0, 6), nil, 2},
		// It begins half a tick after tick 1.
		{"a short one between two ticks", note(6, 1), nil, 2},
		{"the pedal holds it", note(0, q), []midifile.Pedal{down, up}, 72},
		{"the pedal goes down twice", note(0, q), []midifile.Pedal{down, {At: 20, Down: true}, up}, 72},
		{"it ends after the pedal", note(0, 3*q+4), []midifile.Pedal{down, up}, 73},
		{"it ends before the pedal", note(0, 4), []midifile.Pedal{down, up}, 1},
		{"the pedal goes down when the key goes up", note(0, 10), []midifile.Pedal{down, up}, 3},
		{"the pedal and the key go up together", note(0, 3*q), []midifile.Pedal{down, up, {At: 3*q + 1, Down: true}}, 72},
		{"the pedal of another channel", note(0, q), []midifile.Pedal{{At: 10, Channel: 3, Down: true}}, 24},
		{"the pedal stays down", note(0, q), []midifile.Pedal{down}, 192},
		{"nothing ends it, so it ends with its bar", open, nil, 72},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			s, err := arrange(midifile.Song{TicksPerQuarterNote: q, Length: 8 * q, Notes: []midifile.Note{c.note}, Pedals: c.pedals}, 1, false)
			must(t, err)
			if got := s.notes[0].length; got != c.want {
				t.Errorf("it is %d ticks long, want %d", got, c.want)
			}
		})
	}
}

func TestTheNotesOfOneMoment(t *testing.T) {
	file := midifile.Song{TicksPerQuarterNote: q, Length: 4 * q, Notes: []midifile.Note{
		{Length: q, Key: 64, Velocity: 80}, {Length: q, Key: 48, Velocity: 80}, {Length: q, Channel: 1, Key: 64, Velocity: 100},
	}}
	s, err := arrange(file, 5, false)
	must(t, err)
	if got := places(s); got != "1.0 48, 1.0 64" || s.notes[1].velocity != 100 {
		t.Errorf("the chord is %s, want the low note first and the louder one of two", got)
	}
}

func TestTheTempoOfAFile(t *testing.T) {
	cases := []struct {
		name   string
		tempos []midifile.Tempo
		want   int
	}{
		{"none", nil, 120},
		{"one", []midifile.Tempo{{QuarterNotesPerMinute: 95.6}}, 96},
		{"slower at the end", []midifile.Tempo{{QuarterNotesPerMinute: 95.6}, {At: 3 * q, QuarterNotesPerMinute: 60}}, 96},
		{"one after a beat", []midifile.Tempo{{At: q, QuarterNotesPerMinute: 80}}, 80},
		{"no tempo at all", []midifile.Tempo{{QuarterNotesPerMinute: 6e7}}, 999},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			file := songOf(nil, 0)
			file.Length, file.Tempos = 4*q, c.tempos
			s, err := arrange(file, 1, false)
			if err != nil || s.quarterNotesPerMinute != c.want {
				t.Errorf("the tempo is %+v, %v, want %d", s, err, c.want)
			}
		})
	}
}

// flood has 640 notes in a bar, ten in each of 64 places.
func flood(tempo float64) midifile.Song {
	s := midifile.Song{TicksPerQuarterNote: q, Length: 4 * q, Tempos: []midifile.Tempo{{QuarterNotesPerMinute: tempo}}}
	for index := range 640 {
		s.Notes = append(s.Notes, midifile.Note{Start: index / 10 * 6, Length: 3, Key: byte(40 + index%10), Velocity: 80})
	}
	return s
}

func TestAFileThatAClockCannotPlay(t *testing.T) {
	crowd := midifile.Song{TicksPerQuarterNote: q}
	for index := range 101 {
		crowd.Notes = append(crowd.Notes, midifile.Note{Start: index % 4, Length: q, Key: byte(index), Velocity: 80})
	}
	changes := []midifile.Meter{{At: 0, Beats: 4, Unit: 4}, {At: 4 * q, Beats: 3, Unit: 4}, {At: 13 * q, Beats: 4, Unit: 4}}
	cases := []struct {
		name string
		song midifile.Song
		want string
	}{
		{"no notes", midifile.Song{TicksPerQuarterNote: q}, "the file has no notes"},
		{"two meters", songOf(changes, 0, 4*q, 13*q, 17*q, 21*q, 25*q), "3 of the 8 bars aren't in 4/4, such as the ones in 3/4, and a clock has one meter"},
		{"changes in the middle of bars", songOf([]midifile.Meter{{At: 0, Beats: 4, Unit: 4}, {At: 5 * q, Beats: 8, Unit: 8}, {At: 10 * q, Beats: 4, Unit: 4}}, 0, 20*q),
			"the file has bars of several lengths, and a clock has one meter"},
		{"a meter that nothing counts", songOf([]midifile.Meter{{At: 0, Beats: 0, Unit: 4}}, 0), "the file has the meter 0/4, which its 96 ticks in a quarter note can't count"},
		{"a meter that a clock can't count", songOf([]midifile.Meter{{At: 0, Beats: 3, Unit: 64}}, 0), "a MIDI clock can't count a bar of 3/64"},
		{"a bar that is too long", songOf([]midifile.Meter{{At: 0, Beats: 200, Unit: 4}}, 0), "a MIDI clock can't count a bar of 200/4"},
		{"a note after a year", songOf(nil, 0, 1<<40), "the file has more than the 8190 bars"},
		{"a change after a year", songOf([]midifile.Meter{{At: 1 << 40, Beats: 3, Unit: 4}}, 0, 1<<40), "the file has more than the 8190 bars"},
		{"many long bars", songOf([]midifile.Meter{{At: 0, Beats: 1, Unit: 4}, {At: 300 * q, Beats: 255, Unit: 4}}, 0, 300*q+255*40*q), "the file has more than the 8190 bars"},
		{"a crowd", crowd, "bar 1 has more than 64 notes in one tick of the clock"},
		{"a flood", flood(120), "bar 1 has 640 notes, and a MIDI cable can't carry more than 500 beside the clock"},
		// The clock can be faster than the file says.
		{"a slow flood", flood(1), "a MIDI cable can't carry more than 500"},
		{"a fast flood", flood(240), "a MIDI cable can't carry more than 250"},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			if _, err := arrange(c.song, 1, false); err == nil || !strings.Contains(err.Error(), c.want) {
				t.Errorf("the error is %v, want %s", err, c.want)
			}
		})
	}
}

// Random songs: each note of the part is at its place, for its time, in the bars of the clock.
func TestRandomSongs(t *testing.T) {
	divisions := []int{24, 96, 120, 192, 384, 480, 960, 25, 1000}
	meters := [][2]int{{4, 4}, {3, 4}, {6, 8}, {5, 4}, {12, 8}, {2, 2}, {7, 8}}
	for seed := range uint64(3000) {
		r := rand.New(rand.NewPCG(seed, 7))
		d := divisions[r.IntN(len(divisions))]
		m := meters[r.IntN(len(meters))]
		if d*4*m[0]%m[1] != 0 {
			continue
		}
		bar := d * 4 * m[0] / m[1]
		empty, count := r.IntN(3), 1+r.IntN(12)
		song := midifile.Song{TicksPerQuarterNote: d, Meters: []midifile.Meter{{At: 0, Beats: m[0], Unit: m[1]}}}
		for n := range count {
			for range 1 + r.IntN(6) {
				at := r.IntN(bar)
				song.Notes = append(song.Notes, midifile.Note{Start: (empty+n)*bar + at, Length: r.IntN(2 * bar), Key: byte(r.IntN(128)), Velocity: byte(1 + r.IntN(127))})
			}
		}
		slices.SortStableFunc(song.Notes, func(a, b midifile.Note) int { return a.Start - b.Start })
		for _, n := range song.Notes {
			song.Length = max(song.Length, n.Start+n.Length)
		}
		if r.IntN(2) == 0 {
			song.Length = (song.Length + bar - 1) / bar * bar
		}
		s, err := arrange(song, 1, false)
		if err != nil {
			t.Fatalf("seed %d: %v", seed, err)
		}
		type key struct{ at, key int }
		want := map[key]int{}
		for _, n := range song.Notes {
			want[key{n.Start - empty*bar, int(n.Key)}]++
		}
		ticks := 96 * m[0] / m[1]
		got := 0
		for b := range s.bars() {
			for _, n := range s.bar(b) {
				got++
				x := (float64(b*ticks+int(n.tick)) + float64(n.after)/65536) * float64(d) / 24
				if want[key{int(x + .5), int(n.key)}] == 0 {
					t.Fatalf("seed %d: a note at %f, key %d", seed, x, n.key)
				}
			}
		}
		if got != len(want) {
			t.Fatalf("seed %d: %d notes, want %d", seed, got, len(want))
		}
		wantBars := count
		if song.Length%bar == 0 {
			wantBars = max(count, song.Length/bar-empty)
		}
		if s.bars() != wantBars {
			t.Fatalf("seed %d: %d bars, want %d", seed, s.bars(), wantBars)
		}
	}
}

// Whatever is in a file, each note is in a bar of the clock and has an end.
func FuzzArrange(f *testing.F) {
	f.Add(quarters(0, 60, 62), 1)
	f.Add(fileOf(3*q, append(line(9, q, 36, 38), line(2, q/5, 60, 64, 67)...)...).Bytes(), 10)
	// 1/4, then 4/4, the pedal, and a note that never ends.
	track := "\x00\xFF\x58\x04\x01\x02\x18\x08\x60\xFF\x58\x04\x04\x02\x18\x08\x00\xB0\x40\x7F\x00\x90\x3C\x50\x30\x3C\x00\x30\xB0\x40\x00\x00\x91\x40\x50\x81\x00\xFF\x2F\x00"
	f.Add(append(append([]byte("MThd\x00\x00\x00\x06\x00\x00\x00\x01\x00\x60MTrk"), binary.BigEndian.AppendUint32(nil, uint32(len(track)))...), track...), 5)
	f.Fuzz(func(t *testing.T, data []byte, channel int) {
		if channel < 1 || channel > 16 {
			return
		}
		file, err := midifile.ReadSong(data)
		if err != nil {
			return
		}
		s, err := arrange(file, channel, false)
		if err != nil {
			return
		}
		count, barTicks := 0, 96*s.beats/s.unit
		if s.bars() < 1 || s.bars() > mostBars || s.quarterNotesPerMinute < 1 {
			t.Fatalf("the song has %d bars at %d", s.bars(), s.quarterNotesPerMinute)
		}
		for number := range s.bars() {
			last := 0
			for _, n := range s.bar(number) {
				at := int(n.tick)<<16 + int(n.after)
				if int(n.tick) >= barTicks || at < last || n.length < 1 || int(n.length) > s.bars()*barTicks || n.key > 127 {
					t.Fatalf("bar %d has %+v after %d", number+1, n, last)
				}
				last = at
				count++
			}
		}
		if count != len(s.notes) || count > len(file.Notes) {
			t.Fatalf("the bars have %d of %d notes, and the file has %d", count, len(s.notes), len(file.Notes))
		}
	})
}
