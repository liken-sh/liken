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

	"github.com/liken-sh/liken/midi-operator/drums/notation"
)

// interval is the time between two ticks, at 100 quarter notes a minute.
const interval = 25 * time.Millisecond

// A room is a player on a clock that the test sends, in a synctest bubble.
type room struct {
	t        *testing.T
	sender   net.Conn
	started  time.Time
	interval time.Duration
	leave    context.CancelFunc
	done     chan error
	writes   []write
	refuses  error // what a write to the output returns
}

// A write is what the drums sent at one time.
type write struct {
	at   time.Duration
	data []byte
}

func newRoom(t *testing.T, patterns []pattern) *room {
	t.Helper()
	sender, clock := net.Pipe()
	ctx, leave := context.WithCancel(t.Context())
	r := &room{t: t, sender: sender, started: time.Now(), interval: interval, leave: leave, done: make(chan error, 1)}
	go func() { r.done <- newPlayer(r, 10, patterns).play(ctx, clock) }()
	return r
}

func (r *room) Write(data []byte) (int, error) {
	r.writes = append(r.writes, write{time.Since(r.started), slices.Clone(data)})
	return len(data), r.refuses
}

func (r *room) SetWriteDeadline(time.Time) error { return nil }

func (r *room) send(data ...byte) {
	r.t.Helper()
	if _, err := r.sender.Write(data); err != nil {
		r.t.Fatalf("the drums don't read the clock: %v", err)
	}
	synctest.Wait()
}

// ticks sends ticks, and waits for the time after each of them.
func (r *room) ticks(count int) {
	r.t.Helper()
	for range count {
		r.send(0xF8)
		time.Sleep(r.interval)
	}
}

// bar sends what a sender repeats before each bar.
func (r *room) bar(number, beats int, unit byte) {
	r.t.Helper()
	exponent := map[byte]byte{2: 1, 4: 2, 8: 3}[unit]
	r.send(0xF0, 0x7F, 0x7F, 3, 2, 4, byte(beats), exponent, 24, 8, 0xF7)
	r.send(0xF0, 0x7F, 0x7F, 3, 1, byte(number&0x7F), byte(number>>7&0x7F), 0xF7)
}

// close ends the program, and checks that it left no note on.
func (r *room) close() {
	r.t.Helper()
	r.leave()
	if err := <-r.done; err != nil {
		r.t.Errorf("the drums ended with %v", err)
	}
	r.isQuiet()
}

func (r *room) isQuiet() {
	r.t.Helper()
	on := map[byte]bool{}
	for _, m := range r.messages() {
		on[m.note] = m.velocity > 0
	}
	for note, on := range on {
		if on {
			r.t.Errorf("note %d is still on", note)
		}
	}
}

// A message is one start or end of a note, and an end has no velocity.
type message struct {
	at             time.Duration
	note, velocity byte
}

func (r *room) messages() []message {
	r.t.Helper()
	synctest.Wait()
	var all []message
	for _, w := range r.writes {
		for m := range slices.Chunk(w.data, 3) {
			if len(m) != 3 || (m[0] != 0x99 && m[0] != 0x89) {
				r.t.Fatalf("the drums sent % X, want notes on channel 10", w.data)
			}
			velocity := m[2]
			if m[0] == 0x89 {
				velocity = 0
			}
			all = append(all, message{w.at, m[1], velocity})
		}
	}
	return all
}

// starts lists the notes that began, as "milliseconds note".
func (r *room) starts() []string { return r.list(true) }

// ends lists the notes that ended.
func (r *room) ends() []string { return r.list(false) }

func (r *room) list(on bool) []string {
	list := []string{}
	for _, m := range r.messages() {
		if (m.velocity > 0) == on {
			list = append(list, fmt.Sprintf("%d %d", m.at.Round(time.Millisecond).Milliseconds(), m.note))
		}
	}
	return list
}

// library loads patterns from their text, by the name of their file.
func library(t *testing.T, texts map[string]string) []pattern {
	t.Helper()
	directory := t.TempDir()
	for name, text := range texts {
		file, err := notation.Parse(text)
		if err != nil {
			t.Fatal(err)
		}
		writeFile(t, filepath.Join(directory, name+".mid"), file.Bytes())
	}
	patterns, err := loadPatterns(directory)
	if err != nil {
		t.Fatal(err)
	}
	return patterns
}

func writeFile(t *testing.T, path string, data []byte) {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, data, 0o644); err != nil {
		t.Fatal(err)
	}
}

// quarters has a kick on each beat of its first bar, and a snare on each beat
// of the second one.
const quarters = "tempo 100\nbar 1\nkick 8888\nbar 2\nsnare 8888\n"

func wantList(t *testing.T, what string, got []string, want ...string) {
	t.Helper()
	if !slices.Equal(got, want) {
		t.Errorf("%s:\n got %q\nwant %q", what, got, want)
	}
}
