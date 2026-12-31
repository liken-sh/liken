package main

import (
	"context"
	"fmt"
	"net"
	"os"
	"path/filepath"
	"slices"
	"testing"
	"testing/synctest"
	"time"

	"github.com/liken-sh/liken/midi-operator/midifile"
)

// interval is the time between two ticks, at 100 quarter notes a minute.
const interval = 25 * time.Millisecond

// A room is a player on a clock that the test sends, in a synctest bubble.
type room struct {
	t       *testing.T
	sender  net.Conn
	started time.Time
	channel byte // from 0
	leave   context.CancelFunc
	done    chan error
	shelf   *shelf
	writes  []write
	changed chan struct{}
}

// A write is what the player sent at one time.
type write struct {
	at   time.Duration
	data []byte
}

// newRoom plays the files of a directory on a channel, from 1 to 16.
func newRoom(t *testing.T, directory string, channel int) *room {
	t.Helper()
	sender, clock := net.Pipe()
	ctx, leave := context.WithCancel(t.Context())
	r := &room{t: t, sender: sender, started: time.Now(), channel: byte(channel - 1), leave: leave,
		done: make(chan error, 1), shelf: newShelf(directory, "", channel), changed: make(chan struct{}, 1)}
	tended := make(chan struct{})
	go func() {
		defer close(tended)
		r.shelf.tend(ctx, r.changed, func(string) {})
	}()
	synctest.Wait()
	go func() {
		err := newPlayer(r, channel, r.shelf).Play(ctx, clock)
		<-tended
		r.done <- err
	}()
	return r
}

func (r *room) Write(data []byte) (int, error) {
	r.writes = append(r.writes, write{time.Since(r.started), slices.Clone(data)})
	return len(data), nil
}

func (r *room) SetWriteDeadline(time.Time) error { return nil }

func (r *room) send(data ...byte) {
	r.t.Helper()
	if _, err := r.sender.Write(data); err != nil {
		r.t.Fatalf("the player doesn't read the clock: %v", err)
	}
	synctest.Wait()
}

// ticks sends ticks, and waits for the time after each of them.
func (r *room) ticks(count int) {
	r.t.Helper()
	for range count {
		r.send(0xF8)
		time.Sleep(interval)
	}
}

// bar sends what a sender repeats before each bar.
func (r *room) bar(number, beats int) {
	r.t.Helper()
	r.send(0xF0, 0x7F, 0x7F, 3, 2, 4, byte(beats), 2, 24, 8, 0xF7)
	r.send(0xF0, 0x7F, 0x7F, 3, 1, byte(number&0x7F), byte(number>>7&0x7F), 0xF7)
}

// bars plays bars in 4/4.
func (r *room) bars(from, to int) {
	r.t.Helper()
	for number := from; number <= to; number++ {
		r.bar(number, 4)
		r.ticks(96)
	}
}

// close ends the program, and checks that it left no note on.
func (r *room) close() {
	r.t.Helper()
	r.leave()
	if err := <-r.done; err != nil {
		r.t.Errorf("the player ended with %v", err)
	}
	r.isQuiet()
}

func (r *room) isQuiet() {
	r.t.Helper()
	on := map[byte]bool{}
	for _, m := range r.messages() {
		on[m.key] = m.kind == begins
	}
	for key, on := range on {
		if on {
			r.t.Errorf("the note %d is still on", key)
		}
	}
}

const (
	begins = "on"
	ends   = "off"
	swept  = "all notes off"
)

type message struct {
	at            time.Duration
	kind          string
	key, velocity byte
}

func (r *room) messages() []message {
	r.t.Helper()
	synctest.Wait()
	kinds := map[byte]string{0x90: begins, 0x80: ends, 0xB0: swept}
	var all []message
	for _, w := range r.writes {
		for m := range slices.Chunk(w.data, 3) {
			if len(m) != 3 || kinds[m[0]&0xF0] == "" || m[0]&0x0F != r.channel || m[0]&0xF0 == 0xB0 && m[1] != 123 {
				r.t.Fatalf("the player sent % X, want notes on channel %d and nothing else", w.data, r.channel+1)
			}
			all = append(all, message{w.at, kinds[m[0]&0xF0], m[1], m[2]})
		}
	}
	return all
}

// starts lists the notes that began, as "milliseconds key".
func (r *room) starts() []string { return r.list(begins) }

func (r *room) list(kind string) []string {
	list := []string{}
	for _, m := range r.messages() {
		if m.kind == kind {
			list = append(list, fmt.Sprintf("%d %d", m.at.Round(time.Millisecond).Milliseconds(), m.key))
		}
	}
	return list
}

func wantList(t *testing.T, what string, got []string, want ...string) {
	t.Helper()
	if !slices.Equal(got, want) {
		t.Errorf("%s:\n got %q\nwant %q", what, got, want)
	}
}

func must(t *testing.T, err error) {
	t.Helper()
	if err != nil {
		t.Fatal(err)
	}
}

// shelfOf writes files to a directory of its own.
func shelfOf(t *testing.T, files map[string][]byte) string {
	t.Helper()
	directory := t.TempDir()
	for name, data := range files {
		put(t, directory, name, data)
	}
	return directory
}

func put(t *testing.T, directory, name string, data []byte) {
	t.Helper()
	at := filepath.Join(directory, name)
	must(t, os.MkdirAll(filepath.Dir(at), 0o755))
	must(t, os.WriteFile(at, data, 0o644))
}

// q is a quarter note in the files of the tests.
const q = 96

// quarters is a file in 4/4 with a note on beat 1 of each bar, for each key.
func quarters(channel byte, keys ...byte) []byte {
	return fileOf(len(keys)*4*q, line(channel, 4*q, keys...)...).Bytes()
}

// line has a quarter note for each key, some ticks apart.
func line(channel byte, step int, keys ...byte) []midifile.Note {
	var notes []midifile.Note
	for index, key := range keys {
		notes = append(notes, midifile.Note{Start: index * step, Length: q, Channel: channel, Key: key, Velocity: 80})
	}
	return notes
}

func fileOf(length int, notes ...midifile.Note) midifile.File {
	return midifile.File{TicksPerQuarterNote: q, QuarterNotesPerMinute: 100, Beats: 4, Unit: 4, Length: length, Notes: notes}
}
