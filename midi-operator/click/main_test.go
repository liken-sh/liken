package main

import (
	"bytes"
	"context"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"syscall"
	"testing"
	"testing/synctest"
	"time"

	"golang.org/x/sys/unix"
	"sigs.k8s.io/yaml"
)

// A room is a click on a clock that the test sends, in a synctest bubble. A
// tick takes 10 ms.
type room struct {
	t       *testing.T
	sender  net.Conn
	started time.Time
	leave   context.CancelFunc
	done    chan error
	heard   []string
	refuses error // what a write to the output returns
}

func newRoom(t *testing.T) *room {
	sender, clock := net.Pipe()
	ctx, leave := context.WithCancel(t.Context())
	r := &room{t: t, sender: sender, started: time.Now(), leave: leave, done: make(chan error, 1)}
	go func() { r.done <- play(ctx, clock, &click{out: r, channel: 9, ticksPerBeat: 24}) }()
	return r
}

// Write notes the time in milliseconds, and the message.
func (r *room) Write(message []byte) (int, error) {
	r.heard = append(r.heard, fmt.Sprintf("%d %X", time.Since(r.started).Milliseconds(), message))
	return len(message), r.refuses
}

func (r *room) SetWriteDeadline(time.Time) error { return nil }

func (r *room) send(data ...byte) {
	r.t.Helper()
	if _, err := r.sender.Write(data); err != nil {
		r.t.Fatalf("the click doesn't read the clock: %v", err)
	}
	synctest.Wait()
}

func (r *room) ticks(count int) {
	r.t.Helper()
	for range count {
		r.send(0xF8)
		time.Sleep(10 * time.Millisecond)
	}
}

// bar sends the meter, the unit as a power of 2, and the number of the bar.
func (r *room) bar(number int, beats, unit byte) {
	r.t.Helper()
	r.send(0xF0, 0x7F, 0x7F, 3, 2, 4, beats, unit, 24, 8, 0xF7)
	r.send(0xF0, 0x7F, 0x7F, 3, 1, byte(number&0x7F), byte(number>>7&0x7F), 0xF7)
}

// want ends the click, and compares all that it sent.
func (r *room) want(want ...string) {
	r.t.Helper()
	r.leave()
	if err := <-r.done; err != nil {
		r.t.Errorf("the click ended with %v", err)
	}
	if !slices.Equal(r.heard, want) {
		r.t.Errorf("the synthesizer got\n%q\nwant\n%q", r.heard, want)
	}
}

func TestTheClickPlaysOnlyInACountIn(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		r := newRoom(t)
		r.bar(-1, 2, 2)
		r.ticks(48)
		r.bar(0, 2, 2)
		r.ticks(48)
		r.bar(1, 2, 2)
		r.send(0xFA)
		r.ticks(48)
		r.want("0 994C70", "120 894C00", "240 994D58", "360 894D00", "480 994C70", "600 894C00", "720 994D58", "840 894D00")
	})
}

func TestTheClickPlaysOnEveryBeatFromTheNextBar(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		r := newRoom(t)
		r.ticks(5) // the end of a bar that the click came late for
		r.bar(7, 3, 2)
		r.ticks(30)
		r.send(0xC9, 1)
		r.send(5) // It has no such pattern.
		r.ticks(42)
		r.bar(8, 3, 2)
		r.ticks(72)
		r.want("770 994C70", "890 894C00", "1010 994D58", "1130 894D00", "1250 994D58", "1370 894D00")
	})
}

// The page of the clock's messages promises that a program can leave out the chords.
func TestTheClickLeavesOutTheChordsOfALoop(t *testing.T) {
	list, err := os.ReadFile("../clock/testdata/loop-messages.jsonl")
	if err != nil {
		t.Fatal(err)
	}
	synctest.Test(t, func(t *testing.T) {
		r := newRoom(t)
		r.bar(0, 2, 2)
		for line := range bytes.Lines(list) {
			var example struct{ Bytes string }
			if err := json.Unmarshal(line, &example); err != nil {
				t.Fatal(err)
			}
			message, err := hex.DecodeString(strings.ReplaceAll(example.Bytes, " ", ""))
			if err != nil {
				t.Fatal(err)
			}
			r.ticks(1)
			r.send(message[:9]...)
			r.ticks(1) // A tick can come in the middle of a message.
			r.send(message[9:]...)
		}
		r.ticks(32)
		r.want("0 994C70", "120 894C00", "240 994D58", "360 894D00")
	})
}

func TestTheClickFollowsTheMeter(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		r := newRoom(t)
		r.bar(0, 6, 3)
		r.ticks(36)
		r.want("0 994C70", "60 894C00", "120 994D58", "180 894D00", "240 994D58", "300 894D00")
	})
}

func TestADelayedMeterCountsFromTheNextBar(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		r := newRoom(t)
		r.bar(-1, 2, 2)
		r.ticks(12)
		r.send(0xF0, 0x7F, 0x7F, 3, 0x42, 4, 2, 3, 24, 8, 0xF7)
		r.ticks(36)
		r.send(0xF0, 0x7F, 0x7F, 3, 1, 0, 0, 0xF7)
		r.ticks(24)
		r.want("0 994C70", "120 894C00", "240 994D58", "360 894D00",
			"480 994C70", "540 894C00", "600 994D58", "660 894D00")
	})
}

func TestAMessageThatIsCutShortIsDropped(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		r := newRoom(t)
		r.send(0xC9, 5, 0xF7)
		r.send(1) // After the F7, this belongs to no message.
		r.bar(1, 4, 2)
		r.ticks(24)
		r.want()
	})
}

// A frozenClock is a file whose reader the machine froze for a while. The
// deadline is over then, and the ticks wait. After its last answer it waits
// for the end of the test.
type frozenClock struct {
	answers [][]byte // nil is a read that ended with the deadline
	end     context.Context
}

func (c *frozenClock) SetReadDeadline(time.Time) error { return nil }

func (c *frozenClock) Read(data []byte) (int, error) {
	if len(c.answers) == 0 {
		<-c.end.Done()
		return 0, os.ErrDeadlineExceeded
	}
	answer := c.answers[0]
	c.answers = c.answers[1:]
	if answer == nil {
		return 0, os.ErrDeadlineExceeded
	}
	return copy(data, answer), nil
}

func TestTicksThatWaitedThroughAStallStillCount(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		ctx, leave := context.WithCancel(t.Context())
		r := &room{t: t, started: time.Now(), leave: leave, done: make(chan error, 1)}
		clock := &frozenClock{end: ctx, answers: [][]byte{
			{0xF0, 0x7F, 0x7F, 3, 1, 0, 0, 0xF7, 0xF8},
			nil,
			bytes.Repeat([]byte{0xF8}, 24),
		}}
		go func() { r.done <- play(ctx, clock, &click{out: r, channel: 9, ticksPerBeat: 24}) }()
		synctest.Wait()
		r.want("0 994C70", "0 894C00", "0 994D58", "0 894D00")
	})
}

func TestTheNoteEnds(t *testing.T) {
	cases := []struct {
		name string
		do   func(*room)
		end  string
	}{
		{"on Stop", func(r *room) { r.send(0xFC); r.ticks(96) }, "20 894C00"},
		{"when the song stands still", func(r *room) { r.bar(-0x2000, 4, 2); r.ticks(96) }, "20 894C00"},
		{"when the ticks end", func(r *room) { time.Sleep(time.Hour); r.ticks(96) }, "620 894C00"},
		{"when the program ends", func(r *room) {}, "20 894C00"},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				r := newRoom(t)
				r.bar(0, 4, 2)
				r.ticks(2)
				c.do(r)
				r.want("0 994C70", c.end)
			})
		})
	}
}

func TestMessagesOfOthersChangeNothing(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		r := newRoom(t)
		r.bar(0, 4, 2)
		r.send(0xFE)                                                       // Active Sensing
		r.send(0x99, 38, 100)                                              // a note
		r.send(0xF0, 0x7F, 0x7F, 4, 1, 0, 0x7F, 0xF7)                      // Master Volume
		r.send(append(append([]byte{0xF0}, make([]byte, 99)...), 0xF7)...) // a long one
		r.send(0xF8)
		r.want("0 994C70", "0 894C00")
	})
}

func TestTheClickEndsWithItsDevices(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		r := newRoom(t)
		synctest.Wait()
		r.sender.Close()
		if err := <-r.done; !errors.Is(err, io.EOF) {
			t.Errorf("without a clock, the click ended with %v", err)
		}
		r = newRoom(t)
		r.refuses = errors.New("no such device")
		r.bar(0, 4, 2)
		r.send(0xF8)
		if err := <-r.done; !errors.Is(err, r.refuses) {
			t.Errorf("without an output, the click ended with %v", err)
		}
	})
}

func pipe(t *testing.T) string {
	t.Helper()
	path := filepath.Join(t.TempDir(), "midi")
	if err := syscall.Mkfifo(path, 0o600); err != nil {
		t.Fatal(err)
	}
	return path
}

func environment(clock, out, channel string) func(string) string {
	return func(name string) string {
		return map[string]string{"MIDI_DEVICE_CLOCK": clock, "MIDI_DEVICE_OUT": out, "MIDI_CHANNEL_OUT": channel}[name]
	}
}

func TestTheClickPlaysOnItsDevices(t *testing.T) {
	clock, out := pipe(t), pipe(t)
	ctx, leave := context.WithCancel(t.Context())
	done := make(chan error, 1)
	go func() { done <- run(ctx, environment(clock, out, "10")) }()
	sender, err := os.OpenFile(clock, os.O_WRONLY, 0)
	if err != nil {
		t.Fatal(err)
	}
	defer sender.Close()
	synthesizer, err := os.Open(out)
	if err != nil {
		t.Fatal(err)
	}
	defer synthesizer.Close()
	if _, err := sender.Write([]byte{0xF0, 0x7F, 0x7F, 3, 1, 0, 0, 0xF7, 0xF8}); err != nil {
		t.Fatal(err)
	}
	note := make([]byte, 3)
	if _, err := io.ReadFull(synthesizer, note); err != nil || string(note) != "\x99\x4C\x70" {
		t.Errorf("the synthesizer got % X, %v", note, err)
	}
	leave()
	if err := <-done; err != nil {
		t.Errorf("the click ended with %v", err)
	}
	if rest, err := io.ReadAll(synthesizer); err != nil || string(rest) != "\x89\x4C\x00" {
		t.Errorf("at the end, the synthesizer got % X, %v", rest, err)
	}
}

// fill writes to a pipe until no more fits, so that the next write waits.
func fill(t *testing.T, path string) (reader *os.File) {
	t.Helper()
	descriptor, err := syscall.Open(path, syscall.O_RDWR|syscall.O_NONBLOCK, 0)
	if err != nil {
		t.Fatal(err)
	}
	for err == nil {
		_, err = syscall.Write(descriptor, make([]byte, 1))
	}
	if !errors.Is(err, syscall.EAGAIN) {
		t.Fatal(err)
	}
	return os.NewFile(uintptr(descriptor), path)
}

// sendUntilRead returns after the program has read the message. The pipe has
// room for one page, and the message is at its end, so the byte after it fits
// only then.
func sendUntilRead(t *testing.T, sender *os.File, message []byte) {
	t.Helper()
	const page = 4096
	if _, err := unix.FcntlInt(sender.Fd(), unix.F_SETPIPE_SZ, page); err != nil {
		t.Fatal(err)
	}
	data := append(bytes.Repeat([]byte{0xFE}, page-len(message)), message...)
	if _, err := sender.Write(append(data, 0xFE)); err != nil {
		t.Fatal(err)
	}
}

func TestTheClickEndsWhileItsOutputIsFull(t *testing.T) {
	clock, out := pipe(t), pipe(t)
	synthesizer := fill(t, out)
	defer synthesizer.Close()
	ctx, leave := context.WithCancel(t.Context())
	done := make(chan error, 1)
	go func() { done <- run(ctx, environment(clock, out, "10")) }()
	sender, err := os.OpenFile(clock, os.O_WRONLY, 0)
	if err != nil {
		t.Fatal(err)
	}
	defer sender.Close()
	sendUntilRead(t, sender, []byte{0xF0, 0x7F, 0x7F, 3, 1, 0, 0, 0xF7, 0xF8})
	leave()
	select {
	case <-done:
	case <-time.After(10 * time.Second):
		t.Fatal("the click still waits for its output")
	}
}

func TestOneDeviceForBothDirections(t *testing.T) {
	path := pipe(t)
	ctx, leave := context.WithCancel(t.Context())
	leave()
	// Only a program that opens the pipe once, to read and to write, doesn't
	// wait for another one here.
	if err := run(ctx, environment(path, path, "10")); err != nil {
		t.Errorf("the click ended with %v", err)
	}
}

func TestTheClickRefusesToStart(t *testing.T) {
	missing := filepath.Join(t.TempDir(), "missing")
	cases := []struct {
		name, want string
		env        func(string) string
	}{
		{"no channel", `MIDI_CHANNEL_OUT is "", want a MIDI channel from 1 to 16`, environment(missing, missing, "")},
		{"channel 0", `MIDI_CHANNEL_OUT is "0", want a MIDI channel from 1 to 16`, environment(missing, missing, "0")},
		{"no clock", "opening the clock in MIDI_DEVICE_CLOCK: open " + missing, environment(missing, missing, "10")},
		{"no output", "opening the output in MIDI_DEVICE_OUT: open " + missing, environment("/dev/null", missing, "10")},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			if err := run(t.Context(), c.env); err == nil || !strings.Contains(err.Error(), c.want) {
				t.Errorf("the error is %v, want %s", err, c.want)
			}
		})
	}
}

func TestTheListHasBothPatterns(t *testing.T) {
	data, err := os.ReadFile("sequencer.yaml")
	if err != nil {
		t.Fatal(err)
	}
	var list struct {
		Patterns []struct {
			Name    string
			Program int
		}
	}
	if err := yaml.UnmarshalStrict(data, &list); err != nil {
		t.Fatal(err)
	}
	if got, want := fmt.Sprint(list.Patterns), "[{count-in 1} {every-beat 2}]"; got != want {
		t.Errorf("the list has %s, want %s", got, want)
	}
}

// The guide builds the click step by step, so its code is this code.
func TestTheGuideShowsThisProgram(t *testing.T) {
	read := func(path string) string {
		text, err := os.ReadFile(path)
		if err != nil {
			t.Fatal(err)
		}
		return string(text)
	}
	guide, program := read("../docs/content/docs/guides/write-a-sequencer.md"), read("main.go")
	snippets := strings.Split(guide, "```go\n")[1:]
	if len(snippets) == 0 {
		t.Fatal("the guide shows no code")
	}
	for _, snippet := range snippets {
		code, _, _ := strings.Cut(snippet, "```")
		if !strings.Contains(program, code) {
			t.Errorf("main.go doesn't have this code of the guide:\n%s", code)
		}
	}
	list, _, _ := strings.Cut(strings.SplitN(guide, "```yaml\n", 2)[1], "```")
	if !strings.Contains(read("sequencer.yaml"), list) {
		t.Errorf("sequencer.yaml doesn't have this list of the guide:\n%s", list)
	}
}
