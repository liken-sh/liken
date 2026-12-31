package main

import (
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"syscall"
	"testing"
	"testing/synctest"
	"time"

	"github.com/liken-sh/liken/midi-operator/midifile"
)

// found lists the files of a library as "number style/name path".
func found(l library) []string {
	list := []string{}
	for _, e := range l.entries {
		list = append(list, fmt.Sprintf("%d %s/%s %s", e.program, e.style, e.name, e.path))
	}
	return list
}

func refusals(l library) []string {
	list := []string{}
	for _, each := range l.refused {
		list = append(list, each.file+": "+each.why)
	}
	return list
}

func read(directory string, known map[string]int) library {
	return readLibrary(directory, 1, known, new([mostSongs + 1]bool), func(string) {})
}

func TestTheNamesOfFiles(t *testing.T) {
	tune := quarters(0, 60)
	directory := shelfOf(t, map[string][]byte{
		"riff.mid":                       tune,
		"Für Elise (v2).MIDI":            tune,
		"Classical/Ode_to Joy.mid":       tune,
		"Classical/ode-to-joy.midi":      tune,
		"Films/70s/Can't Count!.mid":     tune,
		"!!!.mid":                        tune,
		strings.Repeat("a", 70) + ".mid": tune,
		".hidden.mid":                    tune,
		".git/x.mid":                     tune,
		"readme.txt":                     tune,
	})
	wantList(t, "the files", found(read(directory, nil)),
		"1 /song !!!.mid",
		"2 /für-elise-v2 Für Elise (v2).MIDI",
		"3 /"+strings.Repeat("a", 63)+" "+strings.Repeat("a", 70)+".mid",
		"4 /riff riff.mid",
		"5 classical/ode-to-joy Classical/Ode_to Joy.mid",
		"6 classical/ode-to-joy-2 Classical/ode-to-joy.midi",
		"7 70s/cant-count Films/70s/Can't Count!.mid",
	)
}

// Two Sequencers with the same files, and the next pod of one, have the same names,
// whenever a file came. So a name never moves to another song.
func TestTwoSongsWithOneNameHaveTheirFolderInIt(t *testing.T) {
	tune := quarters(0, 60)
	directory := shelfOf(t, map[string][]byte{"rock/x.mid": tune})
	first := read(directory, nil)
	wantList(t, "one file", found(first), "1 rock/x rock/x.mid")
	put(t, directory, "blues/x.mid", tune)
	put(t, directory, "blues/X!.mid", []byte("half of a co"))
	wantList(t, "in the same pod", found(read(directory, first.numbers())), "2 blues/blues-x-2 blues/x.mid", "1 rock/rock-x rock/x.mid")
	wantList(t, "in the next one", found(read(directory, nil)), "1 blues/blues-x-2 blues/x.mid", "2 rock/rock-x rock/x.mid")
}

// A copy that takes a while is a broken file for a moment.
func TestAFileKeepsItsNumberWhileItIsCopied(t *testing.T) {
	directory := shelfOf(t, map[string][]byte{"a.mid": quarters(0, 60), "b.mid": quarters(0, 61)})
	s := newShelf(directory, "", 1)
	s.read(func(string) {})
	before := describe(s.library)
	put(t, directory, "a.mid", quarters(0, 60, 62)[:40])
	s.read(func(string) {})
	put(t, directory, "a.mid", quarters(0, 60, 62))
	s.read(func(string) {})
	if after := describe(s.library); after != before {
		t.Errorf("the list was\n%s\nand is\n%s", before, after)
	}
}

// The operator refuses a list over 64 KiB.
func TestTheListIsNeverTooLong(t *testing.T) {
	for _, letter := range []string{"&", "\"", "ü"} {
		files := map[string][]byte{}
		long := strings.Repeat(letter, 200/len(letter))
		for n := range 128 {
			files[fmt.Sprintf("%s/%s%03d.mid", long, long, n)] = quarters(0, 60)
			files[fmt.Sprintf("%s/z%s%03d.mid", long, long, n)] = []byte("x")
		}
		if list := describe(read(shelfOf(t, files), nil)); len(list) > 1<<16 || strings.Count(list, "program") != 128 {
			t.Errorf("with %s in the names, the list has %d bytes and %d patterns", letter, len(list), strings.Count(list, "program"))
		}
	}
}

func TestAFileKeepsItsNumber(t *testing.T) {
	directory := shelfOf(t, map[string][]byte{"b.mid": quarters(0, 60), "c.mid": quarters(0, 61)})
	var used [mostSongs + 1]bool
	first := readLibrary(directory, 1, nil, &used, func(string) {})
	put(t, directory, "a.mid", quarters(0, 62))
	put(t, directory, "rock/b.mid", quarters(0, 63))
	must(t, os.Remove(filepath.Join(directory, "c.mid")))
	wantList(t, "the files", found(readLibrary(directory, 1, first.numbers(), &used, func(string) {})), "3 /a a.mid", "1 /b b.mid", "4 rock/rock-b rock/b.mid")
}

func TestTheOthersPlayBesideAFileThatCannot(t *testing.T) {
	directory := shelfOf(t, map[string][]byte{
		"good.mid": quarters(0, 60), "empty.mid": nil, "song.mid": []byte("an MP3"),
		"large.mid": make([]byte, largestFile+1), "half.mid": quarters(0, 60)[:40],
	})
	must(t, syscall.Mkfifo(filepath.Join(directory, "pipe.mid"), 0o600))
	must(t, os.Symlink("/etc/hostname", filepath.Join(directory, "secret.mid")))
	must(t, os.Symlink("nothing", filepath.Join(directory, "gone.mid")))
	l := read(directory, nil)
	wantList(t, "the files", found(l), "1 /good good.mid")
	wantList(t, "the others", refusals(l),
		"gone.mid: no such file or directory",
		"secret.mid: path escapes from parent",
		"empty.mid: this isn't a Standard MIDI File",
		"half.mid: the file is cut off in the middle, export or copy it again",
		"large.mid: the file has more than 2 MiB, and no song is that large",
		"pipe.mid: this isn't a file",
		"song.mid: this isn't a Standard MIDI File",
	)
	want := "refused:\n  - { file: \"gone.mid\", why: \"no such file or directory\" }\n"
	if list := describe(l); !strings.Contains(list, want) {
		t.Errorf("the list is\n%s\nwant it to have\n%s", list, want)
	}
}

func TestMoreFilesThanNumbers(t *testing.T) {
	directory := t.TempDir()
	for number := range 130 {
		put(t, directory, fmt.Sprintf("%03d.mid", number), quarters(0, 60))
	}
	l := read(directory, nil)
	if len(l.entries) != 128 || l.entries[127].program != 128 {
		t.Errorf("%d files play, want 128", len(l.entries))
	}
	wantList(t, "the others", refusals(l), "128.mid: a Sequencer can have 128 patterns, and other files have them", "129.mid: a Sequencer can have 128 patterns, and other files have them")

	// A new file takes no number from one that has it.
	put(t, directory, "000a.mid", quarters(0, 60))
	if again := read(directory, l.numbers()); !slices.Equal(found(again), found(l)) {
		t.Errorf("the files became %q", found(again))
	}
}

// The kubelet makes these links for a ConfigMap, and replaces ..data.
func TestTheLinksOfAConfigMap(t *testing.T) {
	directory := shelfOf(t, map[string][]byte{"..2026_12_30/riff.mid": quarters(0, 60)})
	must(t, os.Symlink("..2026_12_30", filepath.Join(directory, "..data")))
	must(t, os.Symlink("..data/riff.mid", filepath.Join(directory, "riff.mid")))
	must(t, os.Symlink(".", filepath.Join(directory, "again"))) // And somebody else made this one.
	l := read(directory, nil)
	wantList(t, "the files", found(l), "1 /riff riff.mid")
	wantList(t, "the others", refusals(l))
}

func TestADirectoryThatIsNotThere(t *testing.T) {
	wantList(t, "the refusals", refusals(read("/none", nil)), "/none: no such file or directory")
}

// A person copies a file over the one that plays, adds one, and removes one.
func TestFilesThatChangeWhileOnePlays(t *testing.T) {
	directory := shelfOf(t, map[string][]byte{"riff.mid": quarters(0, 60)})
	synctest.Test(t, func(t *testing.T) {
		r := newRoom(t, directory, 1)
		change := func() {
			r.changed <- struct{}{}
			time.Sleep(quiet)
			synctest.Wait()
		}
		r.bars(1, 1)
		put(t, directory, "a.mid", quarters(0, 72))
		r.changed <- struct{}{}
		r.bars(2, 2)
		put(t, directory, "riff.mid", quarters(0, 62))
		r.changed <- struct{}{}
		r.bars(3, 4)
		put(t, directory, "riff.mid", []byte("half of a co"))
		r.changed <- struct{}{}
		r.bars(5, 6)
		r.send(0xFC)
		must(t, os.Remove(filepath.Join(directory, "riff.mid")))
		change()
		r.send(0xC0, 1) // a.mid has the second number.
		r.bars(1, 1)
		r.close()
		wantList(t, "starts", r.starts(), "0 60", "2400 60", "4800 60", "7200 62", "9600 62", "12000 62", "15400 72")
	})
}

// The pod's list survives the container, so the numbers do too.
func TestTheListBesideTheProgram(t *testing.T) {
	directory, list := shelfOf(t, map[string][]byte{"b.mid": quarters(0, 60)}), t.TempDir()
	nobody := func(string) {}
	newShelf(directory, list, 1).read(nobody)
	put(t, directory, "a.mid", quarters(0, 60))
	newShelf(directory, list, 1).read(nobody)
	got, err := os.ReadFile(filepath.Join(list, "sequencer.yaml"))
	want := "patterns:\n" +
		"  - { name: \"a\", style: \"\", program: 2, beats: 4, unit: 4, quarterNotesPerMinute: 100 }\n" +
		"  - { name: \"b\", style: \"\", program: 1, beats: 4, unit: 4, quarterNotesPerMinute: 100 }\n"
	if err != nil || string(got) != want {
		t.Errorf("the list is %q, %v\nwant %q", got, err, want)
	}
	for _, broken := range []string{"{", `{"b.mid":200}`} {
		put(t, list, numbersFile, []byte(broken))
		if s := newShelf(directory, list, 1); len(s.known) != 0 {
			t.Errorf("%s became %v", broken, s.known)
		}
	}
}

// Nobody has chosen a file yet, and the first one by name is a waltz.
func TestWithoutAChoiceTheFirstFileThatFitsTheClockPlays(t *testing.T) {
	waltz := fileOf(3*q, midifile.Note{Length: q, Key: 50, Velocity: 80})
	waltz.Beats = 3
	directory := shelfOf(t, map[string][]byte{"a-waltz.mid": waltz.Bytes(), "b.mid": quarters(0, 60), "c.mid": quarters(0, 70)})
	synctest.Test(t, func(t *testing.T) {
		r := newRoom(t, directory, 1)
		r.bar(0, 4)
		r.ticks(96)
		r.bars(1, 1)
		r.bar(2, 3)
		r.ticks(72)
		r.bar(3, 3)
		r.ticks(72)
		r.bars(4, 4) // The first beat has the notes, whatever the meter was before.
		// A choice stays, whether it fits or not.
		r.send(0xC0, 0)
		r.bars(5, 5)
		r.close()
		wantList(t, "starts", r.starts(), "2400 60", "4800 50", "6600 50", "8400 60")
	})
}

// Somebody replaces the only song by another one, and has chosen nothing.
func TestTheOnlySongIsReplaced(t *testing.T) {
	directory := shelfOf(t, map[string][]byte{"ode.mid": quarters(0, 60)})
	synctest.Test(t, func(t *testing.T) {
		r := newRoom(t, directory, 1)
		r.bars(1, 1)
		must(t, os.Remove(filepath.Join(directory, "ode.mid")))
		put(t, directory, "blues.mid", quarters(0, 72))
		r.changed <- struct{}{}
		r.bars(2, 4)
		r.close()
		wantList(t, "starts", r.starts(), "0 60", "2400 60", "4800 72", "7200 72")
	})
}

// A file in 6/8 was exported as 3/4. The notes are the same.
func TestTheMeterOfAFileIsCorrected(t *testing.T) {
	f := fileOf(3*q, line(0, 3*q, 60)...)
	f.Beats = 3
	directory := shelfOf(t, map[string][]byte{"a.mid": f.Bytes()})
	s := newShelf(directory, "", 1)
	s.read(func(string) {})
	s.load(true)
	f.Beats, f.Unit, f.QuarterNotesPerMinute = 6, 8, 77
	put(t, directory, "a.mid", f.Bytes())
	s.read(func(string) {})
	s.load(true)
	if now := s.song(6, 8); now.beats != 6 || now.unit != 8 || now.quarterNotesPerMinute != 77 {
		t.Errorf("the player has %d/%d at %d, want 6/8 at 77", now.beats, now.unit, now.quarterNotesPerMinute)
	}
}

// The page names the first file of the list that fits, so that one has to play. A new
// file that comes before it by name doesn't interrupt a song.
func TestTheFirstFileOfTheListPlays(t *testing.T) {
	directory := shelfOf(t, map[string][]byte{"riff.mid": quarters(0, 60)})
	s := newShelf(directory, "", 1)
	s.read(func(string) {})
	s.load(true)
	put(t, directory, "a.mid", quarters(0, 72))
	s.read(func(string) {})
	s.load(true)
	wantList(t, "the list", found(s.library), "1 /riff riff.mid", "2 /a a.mid")
	if now := s.song(4, 4); now.path != "riff.mid" {
		t.Errorf("%s plays, want the one that played", now.path)
	}
}

// Somebody has chosen nothing, and the first file by name has nothing for this channel.
func TestAFileThatSoundsComesBeforeSilentOnes(t *testing.T) {
	drums, song := quarters(9, 36), fileOf(4*q, append(line(0, q, 60), line(9, q, 38)...)...).Bytes()
	files := map[string][]byte{"a-drums.mid": drums, "b-piano.mid": quarters(0, 60), "c-song.mid": song}
	for channel, want := range map[int][]string{
		3:  {"2 /b-piano b-piano.mid", "3 /c-song c-song.mid", "1 /a-drums a-drums.mid"},
		10: {"1 /a-drums a-drums.mid", "3 /c-song c-song.mid", "2 /b-piano b-piano.mid"},
	} {
		s := newShelf(shelfOf(t, files), "", channel)
		s.read(func(string) {})
		s.load(true)
		wantList(t, fmt.Sprintf("the list on channel %d", channel), found(s.library), want...)
		if now := s.song(4, 4); len(now.notes) == 0 {
			t.Errorf("on channel %d, the silent %s plays", channel, now.path)
		}
	}
}

func TestANewFileThatSoundsComesBeforeASilentOneThatPlays(t *testing.T) {
	directory := shelfOf(t, map[string][]byte{"a-drums.mid": quarters(9, 36)})
	s := newShelf(directory, "", 3)
	s.read(func(string) {})
	s.load(true)
	put(t, directory, "piano.mid", quarters(0, 60))
	s.read(func(string) {})
	s.load(true)
	wantList(t, "the list", found(s.library), "2 /piano piano.mid", "1 /a-drums a-drums.mid")
	if now := s.song(4, 4); now.path != "piano.mid" {
		t.Errorf("%s plays, want the one that sounds", now.path)
	}
}
