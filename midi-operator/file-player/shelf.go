package main

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"log/slog"
	"os"
	"path/filepath"
	"slices"
	"sync/atomic"
	"time"
)

const (
	// quiet is how long no file may change before all are read again. Somebody who
	// copies ten files makes one new list. A copy that never ends is read anyway
	// after longestCopy.
	quiet       = time.Second
	longestCopy = 10 * time.Second

	// numbersFile is beside the list, for a program that starts again in its pod.
	numbersFile = "numbers.json"
)

// A shelf has the files, and gets the one that plays. It reads in a goroutine of its
// own, because a disk can be slow and the clock doesn't wait.
type shelf struct {
	directory string // of the files
	list      string // the directory for the list, or "" when nobody reads one
	channel   int

	wanted atomic.Int32 // the number of the last Program Change, or 0
	asked  chan struct{}
	ready  atomic.Pointer[loaded] // what plays from the next bar on

	library library
	known   map[string]int
	used    [mostSongs + 1]bool
	written string
	missing int32 // the number that the log said is missing
}

// loaded is what the player can play at once.
type loaded struct {
	chosen *song // nil until somebody chooses
	// first has the first file of the list in each meter. Without a choice, the one in
	// the clock's meter plays, and nobody knows the meter before the first bar begins.
	first []*song
}

// mostMeters is how many meters first can have, because each song takes memory.
const mostMeters = 8

func (l *loaded) all() []*song {
	if l.chosen != nil {
		return append([]*song{l.chosen}, l.first...)
	}
	return l.first
}

func newShelf(directory, list string, channel int) *shelf {
	s := &shelf{directory: directory, list: list, channel: channel, asked: make(chan struct{}, 1), known: map[string]int{}}
	if list == "" {
		return s
	}
	data, err := os.ReadFile(filepath.Join(list, numbersFile))
	if err == nil {
		err = json.Unmarshal(data, &s.known)
	}
	if err != nil && !errors.Is(err, fs.ErrNotExist) {
		slog.Warn("Can't read the numbers that the files had, so they get new ones", "error", err)
	}
	for _, number := range s.known {
		if number < 1 || number > mostSongs {
			s.known = map[string]int{}
			break
		}
	}
	return s
}

// choose asks for a file by its number. The follower calls it, so it waits for nothing.
func (s *shelf) choose(number int) {
	if s.wanted.Swap(int32(number)) == int32(number) {
		return
	}
	select {
	case s.asked <- struct{}{}:
	default:
	}
}

// song returns what plays in a meter of the clock. It can be in another meter, and then
// the player is silent and says why. The follower calls it in each bar.
func (s *shelf) song(beats, unit int) *song {
	now := s.ready.Load()
	switch {
	case now == nil:
		return nil
	case now.chosen != nil:
		return now.chosen
	}
	for _, each := range now.first {
		if each.beats == beats && each.unit == unit {
			return each
		}
	}
	if len(now.first) > 0 {
		return now.first[0]
	}
	return nil
}

// tend reads the files again when they change, and loads the one that is asked for,
// until ctx ends. watch is called with each directory before it's read.
func (s *shelf) tend(ctx context.Context, changed <-chan struct{}, watch func(directory string)) {
	s.read(watch)
	s.load(true)
	var settled <-chan time.Time
	var began time.Time
	for {
		select {
		case <-ctx.Done():
			return
		case <-s.asked:
			s.load(false)
		case <-changed:
			if settled == nil {
				began = time.Now()
			}
			settled = time.After(min(quiet, max(longestCopy-time.Since(began), 0)))
		case <-settled:
			settled = nil
			s.read(watch)
			s.load(true)
		}
	}
}

// read reads every file, and writes the list when it changed.
func (s *shelf) read(watch func(directory string)) {
	s.library = readLibrary(s.directory, s.channel, s.known, &s.used, watch)
	numbers := s.library.numbers()
	for _, each := range s.library.refused {
		// A file that somebody copies is broken for a moment, and keeps its number.
		if number := s.known[each.file]; number != 0 {
			numbers[each.file] = number
		}
	}
	s.known = numbers
	s.keepFirst()
	list := describe(s.library)
	if list == s.written {
		return
	}
	for _, each := range s.library.refused {
		slog.Warn("A file can't play", "file", each.file, "error", each.why)
	}
	slog.Info("Read the MIDI files", "directory", s.directory, "playable", len(s.library.entries), "refused", len(s.library.refused))
	if err := s.write(list); err != nil {
		slog.Error("Writing the list of the files failed, so a Sequencer can't show or select them", "error", err)
		return
	}
	s.written = list
}

func (s *shelf) write(list string) error {
	if s.list == "" {
		return nil
	}
	numbers, err := json.Marshal(s.known)
	if err != nil {
		return err
	}
	// The numbers come first. A program that starts between the two keeps to them.
	if err := replaceFile(filepath.Join(s.list, numbersFile), numbers); err != nil {
		return err
	}
	return replaceFile(filepath.Join(s.list, listFile), []byte(list))
}

// replaceFile writes a file that no reader sees half written.
func replaceFile(name string, data []byte) error {
	next := name + ".next"
	if err := os.WriteFile(next, data, 0o644); err != nil {
		return err
	}
	return os.Rename(next, name)
}

// keepFirst leaves the songs that play without a choice at the first place of their
// meter in the list, when a new file would come before them. The first one is what the
// page of a recorder shows, and a new file shouldn't end a song. A silent file stays
// behind the ones that sound.
func (s *shelf) keepFirst() {
	now := s.ready.Load()
	if now == nil {
		return
	}
	entries := s.library.entries
	for _, first := range now.first {
		at := slices.IndexFunc(entries, func(e entry) bool { return e.path == first.path })
		if at < 0 {
			continue
		}
		kept := entries[at]
		before := slices.IndexFunc(entries, func(e entry) bool {
			return e.song.beats == kept.song.beats && e.song.unit == kept.song.unit && e.song.isSilent() == kept.song.isSilent()
		})
		if before < at {
			entries = slices.Insert(slices.Delete(entries, at, at+1), before, kept)
		}
	}
	s.library.entries = entries
}

// load gets ready what can play next. again reads the files again, also those that are
// loaded.
func (s *shelf) load(again bool) {
	before := s.ready.Load()
	if before == nil {
		before = &loaded{}
	}
	next := &loaded{chosen: s.chosen(before, again)}
	for _, old := range before.first {
		// It's broken, maybe because somebody copies it right now. Its old notes go on.
		if slices.ContainsFunc(s.library.refused, func(r refusal) bool { return r.file == old.path }) {
			next.first = append(next.first, old)
		}
	}
	for _, each := range s.library.entries {
		if len(next.first) == mostMeters {
			break
		}
		if slices.ContainsFunc(next.first, func(has *song) bool { return has.beats == each.song.beats && has.unit == each.song.unit }) {
			continue
		}
		if s := s.fetch(each.path, before, again); s != nil {
			next.first = append(next.first, s)
		}
	}
	s.ready.Store(next)
}

// chosen returns the file with the number of the last Program Change, or nil without
// one. A file that is gone, or that can't be read any more, plays on until somebody
// chooses another.
func (s *shelf) chosen(before *loaded, again bool) *song {
	number := s.wanted.Load()
	if number == 0 {
		return nil
	}
	at := slices.IndexFunc(s.library.entries, func(e entry) bool { return e.program == int(number) })
	if at < 0 {
		if s.missing != number {
			slog.Warn("No file has the number of the Program Change", "program", number)
			s.missing = number
		}
		return before.chosen
	}
	s.missing = 0
	if next := s.fetch(s.library.entries[at].path, before, again); next != nil {
		return next
	}
	return before.chosen
}

// fetch returns the song of a file. While it's the same as before, that's the same one,
// so that its notes sound on.
func (s *shelf) fetch(file string, before *loaded, again bool) *song {
	var old *song
	for _, each := range before.all() {
		if each.path == file {
			old = each
		}
	}
	if old != nil && !again {
		return old
	}
	next, err := s.open(file)
	if err != nil {
		slog.Warn("Reading a file again failed", "file", file, "error", err)
		return old
	}
	if old != nil && old.equals(next) {
		return old
	}
	return next
}

func (s *song) equals(other *song) bool {
	return s.beats == other.beats && s.unit == other.unit && s.quarterNotesPerMinute == other.quarterNotesPerMinute &&
		s.remark == other.remark && slices.Equal(s.notes, other.notes) && slices.Equal(s.first, other.first)
}

func (s *shelf) open(file string) (*song, error) {
	root, err := os.OpenRoot(s.directory)
	if err != nil {
		return nil, fmt.Errorf("opening the directory of the files: %w", err)
	}
	defer root.Close()
	return readSong(root, file, s.channel)
}
