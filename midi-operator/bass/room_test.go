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
)

// interval is the time between two ticks, at 100 quarter notes a minute. A
// beat is 600 ms.
const (
	interval = 25 * time.Millisecond
	beat     = 24 * interval
)

// A room is a bass on a clock, with a keyboard that somebody plays, in a
// synctest bubble. All times are from the start of the test.
type room struct {
	t               *testing.T
	clock, keyboard net.Conn
	started         time.Time
	interval        time.Duration
	leave           context.CancelFunc
	done            chan error
	heard           []message
	synth           solo
	refuses         error // what a write to the output returns
}

// A solo is a synthesizer that plays one note at a time, with legato. A note
// that begins while another one is on has no attack of its own, so nobody hears
// it once the first one has decayed.
type solo struct {
	on      map[byte]bool
	hangs   bool // The end of a note was lost. The same key may not end it.
	attacks []time.Duration
	cleared []time.Duration // when All Notes Off came
	ends    int             // the Note Offs so far
	loses   int             // the number of the one that never arrives
}

// A message is one start or end of a note, and an end has no velocity.
type message struct {
	at            time.Duration
	key, velocity byte
}

func newRoom(t *testing.T, patterns []pattern, channel int) *room {
	t.Helper()
	sender, clock := net.Pipe()
	hands, keyboard := net.Pipe()
	ctx, leave := context.WithCancel(t.Context())
	r := &room{t: t, clock: sender, keyboard: hands, started: time.Now(), interval: interval, leave: leave, done: make(chan error, 1)}
	go func() { r.done <- newPlayer(r, 2, patterns, keyboard, channel).play(ctx, clock) }()
	return r
}

// aloneRoom has no keyboard.
func aloneRoom(t *testing.T, patterns []pattern) *room {
	t.Helper()
	sender, clock := net.Pipe()
	ctx, leave := context.WithCancel(t.Context())
	r := &room{t: t, clock: sender, started: time.Now(), interval: interval, leave: leave, done: make(chan error, 1)}
	go func() { r.done <- newPlayer(r, 2, patterns, nil, 0).play(ctx, clock) }()
	return r
}

func (r *room) Write(data []byte) (int, error) {
	for m := range slices.Chunk(slices.Clone(data), 3) {
		switch {
		case len(m) == 3 && m[0] == 0x91:
			r.heard = append(r.heard, message{time.Since(r.started), m[1], m[2]})
			r.synth.begin(time.Since(r.started), m[1])
		case len(m) == 3 && m[0] == 0x81:
			r.heard = append(r.heard, message{time.Since(r.started), m[1], 0})
			r.synth.end(m[1])
		case slices.Equal(m, []byte{0xB1, 123, 0}):
			if last := len(r.heard) - 1; last < 0 || r.heard[last].velocity > 0 {
				r.t.Errorf("All Notes Off at %v, and no note ended before it", time.Since(r.started))
			}
			r.synth.clear(time.Since(r.started))
		default:
			r.t.Errorf("the bass sent % X, want notes on channel 2", data)
		}
	}
	return len(data), r.refuses
}

func (s *solo) begin(at time.Duration, key byte) {
	if len(s.on) == 0 {
		s.on = map[byte]bool{}
		if !s.hangs {
			s.attacks = append(s.attacks, at)
		}
	}
	s.on[key] = true
}

func (s *solo) end(key byte) {
	s.ends++
	s.hangs = s.hangs || s.ends == s.loses
	delete(s.on, key)
}

func (s *solo) clear(at time.Duration) {
	s.cleared, s.on, s.hangs = append(s.cleared, at), nil, false
}

func (r *room) SetWriteDeadline(time.Time) error { return nil }

func (r *room) send(data ...byte) {
	r.t.Helper()
	if _, err := r.clock.Write(data); err != nil {
		r.t.Fatalf("the bass doesn't read the clock: %v", err)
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

// bars sends whole bars, from the first number to the last. Bar 0 is a
// count-in.
func (r *room) bars(first, last, beats, unit int) {
	r.t.Helper()
	for bar := first; bar <= last; bar++ {
		r.mark(bar, beats, unit)
		r.ticks(96 * beats / unit)
	}
}

// mark says that the next tick begins a bar.
func (r *room) mark(bar, beats, unit int) {
	r.t.Helper()
	exponent := map[int]byte{2: 1, 4: 2, 8: 3}[unit]
	r.send(0xF0, 0x7F, 0x7F, 3, 2, 4, byte(beats), exponent, 24, 8, 0xF7)
	r.send(0xF0, 0x7F, 0x7F, 3, 1, byte(bar&0x7F), byte(bar>>7&0x7F), 0xF7)
}

// keys sends messages of the keyboard at a time, whatever the clock does then.
func (r *room) keys(at time.Duration, data ...byte) {
	go func() {
		time.Sleep(at - time.Since(r.started))
		r.keyboard.Write(data)
	}()
}

// press puts keys down on channel 1 at a time, and lift takes them up.
func (r *room) press(at time.Duration, keys ...byte) { r.keys(at, messages(0x90, 100, keys)...) }
func (r *room) lift(at time.Duration, keys ...byte)  { r.keys(at, messages(0x80, 0, keys)...) }

func messages(status, velocity byte, keys []byte) []byte {
	var data []byte
	for _, key := range keys {
		data = append(data, status, key, velocity)
	}
	return data
}

// close ends the program, and checks that it left no note on.
func (r *room) close() {
	r.t.Helper()
	r.leave()
	if err := <-r.done; err != nil {
		r.t.Errorf("the bass ended with %v", err)
	}
	r.isQuiet()
}

func (r *room) isQuiet() {
	r.t.Helper()
	synctest.Wait()
	sounds := 0
	for _, m := range r.heard {
		if m.velocity > 0 {
			sounds++
		} else {
			sounds--
		}
		if sounds < 0 || sounds > 1 {
			r.t.Fatalf("%d notes sound at %v", sounds, m.at)
		}
	}
	if sounds != 0 {
		r.t.Errorf("a note is still on")
	}
}

// line lists the notes as "start key length", in milliseconds.
func (r *room) line() []string {
	list := []string{}
	for i, m := range r.heard {
		if m.velocity > 0 && i+1 < len(r.heard) {
			list = append(list, fmt.Sprintf("%d %d %d", m.at.Milliseconds(), m.key, (r.heard[i+1].at-m.at).Milliseconds()))
		}
	}
	return list
}

func wantLine(t *testing.T, r *room, want ...string) {
	t.Helper()
	if got := r.line(); !slices.Equal(got, want) {
		t.Errorf("the bass played\n%q, want\n%q", got, want)
	}
}

// library loads patterns from their text, by the name of their file.
func library(t *testing.T, texts map[string]string) []pattern {
	t.Helper()
	directory := t.TempDir()
	for name, text := range texts {
		writeFile(t, filepath.Join(directory, name+".txt"), text)
	}
	patterns, err := loadPatterns(directory)
	if err != nil {
		t.Fatal(err)
	}
	return patterns
}

func writeFile(t *testing.T, path, text string) {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte(text), 0o644); err != nil {
		t.Fatal(err)
	}
}
