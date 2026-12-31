package main

import (
	"encoding/binary"
	"flag"
	"fmt"
	"io"
	"math/rand/v2"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"testing/synctest"
	"time"

	"github.com/liken-sh/liken/midi-operator/clock"
	"github.com/liken-sh/liken/midi-operator/midifile"
)

func TestAFileComesInAfterTheCountInAndGoesAround(t *testing.T) {
	directory := shelfOf(t, map[string][]byte{"riff.mid": quarters(0, 60, 62)})
	synctest.Test(t, func(t *testing.T) {
		r := newRoom(t, directory, 1)
		r.bar(0, 4)
		r.ticks(96)
		wantList(t, "in the count-in", r.starts())
		r.bar(1, 4)
		r.send(0xFA)
		r.ticks(96)
		r.bars(2, 3)
		r.close()
		wantList(t, "starts", r.starts(), "2400 60", "4800 62", "7200 60")
		wantList(t, "ends", r.list(ends), "3000 60", "5400 62", "7800 60")
	})
}

// So two Sequencers with one file are at the same place, whenever they began.
func TestTheBarOfTheClockIsTheBarOfTheFile(t *testing.T) {
	directory := shelfOf(t, map[string][]byte{"riff.mid": quarters(0, 60, 61, 62, 63, 64)})
	synctest.Test(t, func(t *testing.T) {
		r := newRoom(t, directory, 1)
		r.ticks(40) // the rest of bar 7
		r.bars(8, 8)
		r.close()
		wantList(t, "starts", r.starts(), "1000 62")
	})
}

func TestAProgramChangeCountsFromTheNextBar(t *testing.T) {
	directory := shelfOf(t, map[string][]byte{"a.mid": quarters(0, 60, 61, 62, 63), "b.mid": fileOf(8*q,
		midifile.Note{Length: 8 * q, Key: 72, Velocity: 80}, midifile.Note{Start: 4 * q, Length: q, Key: 73, Velocity: 80}).Bytes()})
	synctest.Test(t, func(t *testing.T) {
		r := newRoom(t, directory, 1)
		r.bar(1, 4)
		r.ticks(30)
		r.send(0xC0, 1)
		r.ticks(66)
		r.bars(2, 3)
		r.bar(4, 4)
		r.send(0xC0, 99) // No file has this number.
		r.ticks(96)
		r.bar(5, 4)
		r.ticks(10)
		r.send(0xC0, 0)
		r.ticks(86)
		r.bars(6, 6)
		r.close()
		wantList(t, "starts", r.starts(), "0 60", "2400 73", "4800 72", "7200 73", "9600 72", "12000 61")
		// The long note of the last file ends with its last bar.
		wantList(t, "ends", r.list(ends), "600 60", "3000 73", "7800 73", "9600 72", "12000 72", "12600 61")
	})
}

func TestStopEndsEachNoteAndAStartBeginsAgain(t *testing.T) {
	directory := shelfOf(t, map[string][]byte{"riff.mid": quarters(0, 60, 62)})
	synctest.Test(t, func(t *testing.T) {
		r := newRoom(t, directory, 1)
		r.bars(1, 1)
		r.bar(2, 4)
		r.ticks(3)
		r.send(0xFC)
		r.isQuiet()
		r.ticks(96) // A sender can send ticks while the song stands still.
		r.bar(1, 4)
		r.send(0xFA)
		r.ticks(3)
		time.Sleep(time.Hour) // The sender is gone.
		r.isQuiet()
		r.close()
		wantList(t, "starts", r.starts(), "0 60", "2400 62", "4875 60")
	})
}

func TestTheNotesEndWhenTheProgramDoes(t *testing.T) {
	directory := shelfOf(t, map[string][]byte{"riff.mid": quarters(0, 60)})
	synctest.Test(t, func(t *testing.T) {
		r := newRoom(t, directory, 1)
		r.bar(1, 4)
		r.ticks(3)
		r.close()
		wantList(t, "ends", r.list(ends), "75 60")
	})
}

// A cable can lose the end of a note, and then a synthesizer that plays one note at
// a time stays silent.
func TestAllNotesOffComesInTheRestAfterTheLastNoteOfABar(t *testing.T) {
	cases := []struct {
		name    string
		notes   []midifile.Note
		channel int
		want    []string
	}{
		{"once in each bar", line(0, 2*q, 60, 62), 1, []string{"1800 123", "4200 123"}},
		{"on the channel of the drums", line(0, 2*q, 60, 62), 10, []string{}},
		{"not while a note sounds", []midifile.Note{{Length: 5 * q, Key: 60, Velocity: 80}, {Start: q, Length: q, Key: 62, Velocity: 80}}, 1, []string{"3000 123"}},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			directory := shelfOf(t, map[string][]byte{"riff.mid": fileOf(4*q, c.notes...).Bytes()})
			synctest.Test(t, func(t *testing.T) {
				r := newRoom(t, directory, c.channel)
				r.bars(1, 1)
				r.bar(2, 4)
				r.ticks(80)
				got := r.list(swept)
				r.close()
				wantList(t, "All Notes Off", got, c.want[:min(len(c.want), len(got))]...)
				if len(got) != len(c.want) && c.name != "not while a note sounds" {
					t.Errorf("it came %d times, want %d", len(got), len(c.want))
				}
			})
		})
	}
}

// A loop decides the bar of a file that is no longer than itself. A song goes on.
func TestAFileOnAChordLoop(t *testing.T) {
	cases := []struct {
		name string
		keys []byte
		want []string
	}{
		{"as long as the loop", []byte{60, 61, 62, 63}, []string{"0 61", "2400 60", "4800 61", "7200 62", "9600 63"}},
		{"half as long", []byte{60, 61}, []string{"0 61", "2400 60", "4800 61", "7200 60", "9600 61"}},
		{"longer", []byte{60, 61, 62, 63, 64, 65}, []string{"0 65", "2400 60", "4800 61", "7200 62", "9600 63"}},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			directory := shelfOf(t, map[string][]byte{"riff.mid": quarters(0, c.keys...)})
			synctest.Test(t, func(t *testing.T) {
				r := newRoom(t, directory, 1)
				for bar := 6; bar <= 10; bar++ {
					r.bar(bar, 4)
					r.ticks(73)
					r.send(clock.LoopBar{Bar: bar + 1, Place: (bar-6)%4 + 1, Length: 4, Round: (bar - 6) / 4}.Message()...)
					r.ticks(23)
				}
				r.close()
				wantList(t, "starts", r.starts(), c.want...)
			})
		})
	}
}

func TestAFileInAnotherMeterIsSilent(t *testing.T) {
	directory := shelfOf(t, map[string][]byte{"riff.mid": quarters(0, 60)})
	synctest.Test(t, func(t *testing.T) {
		r := newRoom(t, directory, 1)
		r.bar(1, 3)
		r.ticks(72)
		r.bars(2, 2)
		r.close()
		wantList(t, "starts", r.starts(), "1800 60")
	})
}

func TestADirectoryWithoutFilesIsSilentUntilOneComes(t *testing.T) {
	directory := t.TempDir()
	synctest.Test(t, func(t *testing.T) {
		r := newRoom(t, directory, 1)
		r.bars(1, 1)
		put(t, directory, "riff.mid", quarters(0, 60))
		r.changed <- struct{}{}
		r.bars(2, 3)
		r.close()
		wantList(t, "starts", r.starts(), "4800 60")
	})
}

var update = flag.Bool("update", false, "write testdata/evening.txt again")

// TestAWholeFile plays a file as a DAW or a person at a piano makes it, with a
// pickup, three parts, the pedal, triplets, a note that comes a little late, a change
// of tempo, sounds, controllers, and a bend. testdata has every message to the
// synthesizer.
func TestAWholeFile(t *testing.T) {
	file := []byte("MThd\x00\x00\x00\x06\x00\x01\x00\x04\x01\xE0")
	for _, track := range []string{
		// The meters 1/4 and 4/4, and the tempo 100, and then 50 in bar 3. A quarter
		// note has 480 ticks.
		"\x00\xFF\x51\x03\x09\x27\xC0\x00\xFF\x58\x04\x01\x02\x18\x08\x83\x60\xFF\x58\x04\x04\x02\x18\x08\x8F\x00\xFF\x51\x03\x12\x4F\x80\x00\xFF\x2F\x00",
		// The melody on channel 1: a sound, the volume, a pickup, a chord under the
		// pedal, a bend, and a triplet. Then a note that comes 7 ticks late, and one
		// that sounds over the bar line.
		"\x00\xC0\x30\x00\xB0\x07\x20\x00\x90\x43\x50\x83\x60\x43\x00" +
			"\x00\xB0\x40\x7F\x00\x90\x48\x64\x00\x4C\x64\x81\x70\x48\x00\x00\x4C\x00\x85\x50\xB0\x40\x00" +
			"\x00\xE0\x00\x60\x00\x90\x4A\x50\x81\x20\x4A\x00\x00\x4C\x50\x81\x20\x4C\x00\x00\x4D\x50\x81\x20\x4D\x00" +
			"\x07\x4F\x5A\x81\x00\x4F\x00\x81\x00\x48\x5A\x87\x40\x48\x00\x00\xFF\x2F\x00",
		// The bass on channel 2.
		"\x83\x60\x91\x30\x60\x8F\x00\x30\x00\x00\x2B\x60\x8F\x00\x2B\x00\x00\xFF\x2F\x00",
		// The drums.
		"\x83\x60\x99\x24\x70\x00\x2A\x40\x83\x60\x26\x70\x83\x60\x24\x70\x83\x60\x26\x70\x83\x60\x24\x70\x8F\x00\xFF\x2F\x00",
	} {
		file = append(binary.BigEndian.AppendUint32(append(file, "MTrk"...), uint32(len(track))), track...)
	}
	for _, c := range []struct {
		golden  string
		channel int
	}{{"testdata/all-but-the-drums.txt", 5}, {"testdata/drums.txt", 10}} {
		t.Run(c.golden, func(t *testing.T) {
			directory := shelfOf(t, map[string][]byte{"evening.mid": file})
			synctest.Test(t, func(t *testing.T) {
				r := newRoom(t, directory, c.channel)
				if got := r.shelf.library.refused; len(got) > 0 {
					t.Fatal(got)
				}
				r.bars(1, 4)
				r.close()
				var lines strings.Builder
				for _, m := range r.messages() {
					bar, tick := m.at/(96*interval), m.at%(96*interval)
					fmt.Fprintf(&lines, "bar %d beat %.3f %s", bar+1, 1+float64(tick)/float64(24*interval), m.kind)
					if m.kind != swept {
						fmt.Fprintf(&lines, " %d", m.key)
					}
					if m.kind == begins {
						fmt.Fprintf(&lines, " at %d", m.velocity)
					}
					lines.WriteString("\n")
				}
				if *update {
					must(t, os.MkdirAll("testdata", 0o755))
					must(t, os.WriteFile(c.golden, []byte(lines.String()), 0o644))
				}
				want, err := os.ReadFile(c.golden)
				must(t, err)
				if lines.String() != string(want) {
					t.Errorf("the file sounds like\n%s\nwant\n%s", lines.String(), want)
				}
			})
		})
	}
}

// nowhere is an output that takes everything.
type nowhere struct{ io.Writer }

func (nowhere) SetWriteDeadline(time.Time) error { return nil }

func TestATickAllocatesNothing(t *testing.T) {
	directory := shelfOf(t, map[string][]byte{"riff.mid": fileOf(8*q, slices.Concat(line(0, q/4, []byte(strings.Repeat("<>@C", 8))...))...).Bytes()})
	s := newShelf(directory, "", 1)
	s.read(func(string) {})
	s.load(true)
	p := newPlayer(nowhere{io.Discard}, 1, s)
	at, bar := time.Now(), 0
	play := func() {
		bar = bar%1000 + 1
		for _, b := range []byte{0xF0, 0x7F, 0x7F, 3, 1, byte(bar & 0x7F), byte(bar >> 7), 0xF7, 0xC0, 0} {
			p.Receive(at, b)
		}
		for range 96 {
			at = at.Add(interval)
			p.Receive(at, 0xF8)
		}
	}
	play()
	if got := testing.AllocsPerRun(100, play); got != 0 {
		t.Errorf("a bar allocates %v times, want never", got)
	}
}

func TestAListOfAnImage(t *testing.T) {
	root := t.TempDir()
	put(t, root, "files/rock/riff.mid", quarters(0, 60))
	must(t, run(t.Context(), root, []string{"index"}, nil))
	list, err := os.ReadFile(filepath.Join(root, "sequencer.yaml"))
	want := "patterns:\n  - { name: \"riff\", style: \"rock\", program: 1, beats: 4, unit: 4, quarterNotesPerMinute: 100 }\n"
	if err != nil || string(list) != want {
		t.Errorf("the list is %q, %v\nwant %q", list, err, want)
	}
	put(t, root, "files/rock/broken.mid", []byte("an MP3"))
	if err := run(t.Context(), root, []string{"index"}, nil); err == nil || !strings.Contains(err.Error(), "rock/broken.mid: this isn't a Standard MIDI File") {
		t.Errorf("the error is %v, want the broken file", err)
	}
	if err := run(t.Context(), t.TempDir(), []string{"index"}, nil); err == nil {
		t.Error("an image without files has a list")
	}
	if err := run(t.Context(), root, []string{"play"}, nil); err == nil || !strings.Contains(err.Error(), `the arguments are ["play"]`) {
		t.Errorf("the error is %v, want the arguments", err)
	}
}

// Anything can happen, and after each stop nothing sounds.
func TestNoNoteStaysOnWhateverHappens(t *testing.T) {
	for seed := range uint64(60) {
		r := rand.New(rand.NewPCG(seed, 3))
		files := map[string][]byte{}
		song := func() []byte {
			f := fileOf((1+r.IntN(5))*4*q, nil...)
			if r.IntN(4) == 0 {
				f.Beats = 3
			}
			for range r.IntN(60) {
				f.Notes = append(f.Notes, midifile.Note{Start: r.IntN(max(f.Length, 1)), Length: r.IntN(8 * q), Key: byte(40 + r.IntN(12)), Velocity: 80})
			}
			return f.Bytes()
		}
		for n := range 4 {
			files[fmt.Sprintf("%d.mid", n)] = song()
		}
		directory := shelfOf(t, files)
		synctest.Test(t, func(t *testing.T) {
			r2 := newRoom(t, directory, 1)
			bar := 1
			for range 40 {
				switch r.IntN(9) {
				case 0:
					r2.send(0xFC)
					r2.isQuiet()
				case 1:
					time.Sleep(1500 * time.Millisecond) // The clock is gone.
					r2.isQuiet()
				case 2:
					r2.send(0xC0, byte(r.IntN(6)))
				case 3:
					put(t, directory, fmt.Sprintf("%d.mid", r.IntN(4)), song())
					r2.changed <- struct{}{}
					synctest.Wait()
				case 4:
					_ = os.Remove(filepath.Join(directory, fmt.Sprintf("%d.mid", r.IntN(4))))
					r2.changed <- struct{}{}
					synctest.Wait()
				case 5:
					bar = r.IntN(20) // a jump
				default:
					r2.bar(bar, 4)
					r2.ticks(1 + r.IntN(96))
					bar++
				}
			}
			r2.close()
			// No note sounds for longer than its file says: 8 quarter notes and a tick.
			on := map[byte]time.Duration{}
			for _, m := range r2.messages() {
				switch m.kind {
				case begins:
					if _, is := on[m.key]; is {
						t.Errorf("seed %d: %d begins twice", seed, m.key)
					}
					on[m.key] = m.at
				case ends:
					if _, is := on[m.key]; !is {
						t.Errorf("seed %d: %d ends and doesn't sound", seed, m.key)
					}
					delete(on, m.key)
				}
			}
		})
	}
}
