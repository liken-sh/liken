package clock

import (
	"context"
	"errors"
	"fmt"
	"io"
	"net"
	"path/filepath"
	"slices"
	"strings"
	"syscall"
	"testing"
	"testing/synctest"
	"time"
)

const interval = 20 * time.Millisecond

// A diary is a part that writes down what the follower tells it. It plays a
// short note on each beat, half a tick late.
type diary struct {
	*Follower
	started time.Time
	pages   []string
	late    bool // The note of this beat is still to come.
	key     byte // the one that sounds, or 0
}

func (d *diary) note(format string, values ...any) {
	d.pages = append(d.pages, fmt.Sprintf("%d ", time.Since(d.started).Milliseconds())+fmt.Sprintf(format, values...))
}

func (d *diary) QuarterNotesPerMinute() int { return 125 }
func (d *diary) Program(number int)         { d.note("program %d", number) }
func (d *diary) Bar()                       { d.note("bar %d of %d/%d", d.BarNumber, d.Beats, d.Unit) }

func (d *diary) Overdue() {
	if d.late {
		d.note("overdue")
		d.late = false
	}
}

func (d *diary) Tick() { d.late = d.Position%TicksPerQuarterNote == 0 }

func (d *diary) Due() time.Time {
	if !d.late {
		return time.Time{}
	}
	return d.At(1 << 15)
}

func (d *diary) Wake() {
	if d.late && !d.Due().After(d.Now) {
		d.note("wake at %d", d.Position)
		d.late, d.key = false, 60
		d.Begin(d.key, 90)
		d.Send()
	}
}

func (d *diary) Stop() {
	d.late = false
	if d.key != 0 {
		d.End(d.key)
		d.Send()
		d.key = 0
	}
	if d.Running {
		d.note("stop")
	}
}

// A desk is a follower with its clock and one more input, in a synctest bubble.
type desk struct {
	t             *testing.T
	diary         *diary
	clock, others net.Conn
	sent          []byte
	refuses       error
	leave         context.CancelFunc
	done          chan error
}

func (d *desk) Write(data []byte) (int, error) {
	d.sent = append(d.sent, data...)
	return len(data), d.refuses
}

func (d *desk) SetWriteDeadline(time.Time) error { return nil }

func newDesk(t *testing.T) *desk {
	t.Helper()
	sender, clock := net.Pipe()
	hands, keyboard := net.Pipe()
	ctx, leave := context.WithCancel(t.Context())
	d := &desk{t: t, clock: sender, others: hands, leave: leave, done: make(chan error, 1), diary: &diary{started: time.Now()}}
	d.diary.Follower = Follow(d.diary, d, 3)
	d.diary.Listen("keys", keyboard, func(at time.Time, b byte) {
		d.diary.note("key %d from %d", b, at.Sub(d.diary.started).Milliseconds())
	})
	go func() { d.done <- d.diary.Play(ctx, clock) }()
	synctest.Wait()
	return d
}

func (d *desk) send(data ...byte) {
	d.t.Helper()
	if _, err := d.clock.Write(data); err != nil {
		d.t.Fatal(err)
	}
	synctest.Wait()
}

func (d *desk) ticks(count int) {
	d.t.Helper()
	for range count {
		d.send(0xF8)
		time.Sleep(interval)
	}
}

func (d *desk) bar(number int) {
	d.t.Helper()
	d.send(0xF0, 0x7F, 0x7F, 3, 1, byte(number&0x7F), byte(number>>7&0x7F), 0xF7)
}

// close ends the follower, and compares the diary.
func (d *desk) close(want ...string) {
	d.t.Helper()
	d.leave()
	if err := <-d.done; err != nil {
		d.t.Errorf("the follower ended with %v", err)
	}
	if !slices.Equal(d.diary.pages, want) {
		d.t.Errorf("the part got\n%q, want\n%q", d.diary.pages, want)
	}
}

func TestAPartOnTheClock(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		d := newDesk(t)
		d.send(0xF0, 0x7F, 0x7F, 3, 2, 4, 1, 2, 24, 8, 0xF7) // a meter of 1/4
		d.bar(0)
		d.ticks(24)
		d.send(0xC4, 7)
		d.ticks(25) // Without a Bar Marker, the bars go on.
		d.send(0xFC)
		d.ticks(1)
		d.close("0 bar 0 of 1/4", "10 wake at 1", "480 program 8", "480 bar 1 of 1/4", "490 wake at 1", "960 bar 2 of 1/4", "970 wake at 1", "980 stop")
		if want := "\x92\x3C\x5A\x92\x3C\x5A\x92\x3C\x5A\x82\x3C\x00"; string(d.sent) != want {
			t.Errorf("the output got % X, want % X", d.sent, want)
		}
	})
}

// The tempo rises, and the next tick is there before the note.
func TestATickBeforeWhatWasDue(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		d := newDesk(t)
		d.bar(1)
		d.send(0xF8)
		time.Sleep(interval / 4)
		d.send(0xF8)
		d.close("0 bar 1 of 4/4", "5 overdue", "5 stop")
	})
}

func TestAnotherInput(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		d := newDesk(t)
		d.others.Write([]byte{1})
		synctest.Wait() // The clock stands still.
		time.Sleep(time.Second)
		d.bar(1)
		d.send(0xF8)
		time.Sleep(5 * time.Millisecond)
		d.others.Write([]byte{2, 3})
		synctest.Wait()
		time.Sleep(time.Second)
		d.others.Write([]byte{4})
		synctest.Wait()
		// The clock said nothing for half a second, and then looked again.
		d.close("0 key 1 from 0", "1000 bar 1 of 4/4", "1005 key 2 from 1005", "1005 key 3 from 1005", "1010 wake at 1", "1530 stop", "2005 key 4 from 2005")
	})
}

// The sender stood still, and its next tick is almost half a second late.
func TestALateTickKeepsThePartInItsPlace(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		d := newDesk(t)
		d.bar(1)
		d.ticks(3) // It ends when the next tick is due.
		time.Sleep(silence - time.Millisecond)
		d.ticks(22)
		d.close("0 bar 1 of 4/4", "10 wake at 1", "989 wake at 25", "999 stop")
	})
}

// The sender was killed in the middle of a note. A slow clock doesn't keep the
// note much longer than a fast one.
func TestAPartEndsSoonAfterItsSender(t *testing.T) {
	cases := []struct {
		tick time.Duration
		want time.Duration // from the last tick to the end of every note
	}{{10 * time.Millisecond, 520 * time.Millisecond}, {25 * time.Millisecond, 535 * time.Millisecond}, {100 * time.Millisecond, 610 * time.Millisecond}, {400 * time.Millisecond, 610 * time.Millisecond}}
	for _, c := range cases {
		t.Run(c.tick.String(), func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				d := newDesk(t)
				d.bar(1)
				for range 3 {
					time.Sleep(c.tick)
					d.send(0xF8)
				}
				last := time.Since(d.diary.started)
				time.Sleep(time.Second)
				synctest.Wait()
				pages := d.diary.pages
				if want := fmt.Sprintf("%d stop", (last + c.want).Milliseconds()); pages[len(pages)-1] != want {
					t.Errorf("the part got %q, want %q at the end", pages, want)
				}
				d.close(pages...)
			})
		})
	}
}

func TestTheEndOfAnInput(t *testing.T) {
	refused := errors.New("no such device")
	cases := []struct {
		name string
		end  func(d *desk)
		want error
		word string
	}{
		{"the clock", func(d *desk) { d.clock.Close() }, io.EOF, "reading the clock"},
		{"another input", func(d *desk) { d.others.Close() }, io.EOF, "reading the keys"},
		{"the output", func(d *desk) { d.refuses = refused; d.bar(1); d.ticks(1) }, refused, "sending notes to the output"},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				d := newDesk(t)
				c.end(d)
				if err := <-d.done; !errors.Is(err, c.want) || !strings.Contains(err.Error(), c.word) {
					t.Errorf("the follower ended with %v, want %s", err, c.word)
				}
			})
		})
	}
}

// The messages of a clock that nobody expects. The drums' tests have more.
func TestMessagesThatSayNothing(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		d := newDesk(t)
		d.send(0xFE, 0xF7, 5, 0x90, 60, 100, 0xF0, 1, 0xF7, 0xC4, 0xF7, 7)
		d.send(append(append([]byte{0xF0}, make([]byte, 40)...), 0xF7)...)
		d.send(0xF0, 0x7F, 0x7F, 3, 2, 6, 4, 2, 24, 8, 3, 3, 0xF7) // several meters in one bar
		d.bar(BarUnknown)
		d.ticks(1)
		d.bar(BarUnknown)
		d.ticks(1)
		d.bar(NotRunning)
		d.close("0 bar 1 of 0/0", "10 wake at 1", "20 bar 2 of 0/0", "30 wake at 1", "40 stop")
	})
}

func TestOpen(t *testing.T) {
	directory := t.TempDir()
	cable := filepath.Join(directory, "cable")
	if err := syscall.Mkfifo(cable, 0o600); err != nil {
		t.Fatal(err)
	}
	missing := filepath.Join(directory, "missing")
	cases := []struct{ name, clock, out, channel, want string }{
		{"one cable", cable, cable, "16", ""}, // To open a pipe twice would wait here.
		{"two devices", "/dev/null", "/dev/zero", "1", ""},
		{"no channel", cable, cable, "", `MIDI_CHANNEL_OUT is "", want a MIDI channel from 1 to 16`},
		{"channel 0", cable, cable, "0", `MIDI_CHANNEL_OUT is "0"`},
		{"no clock", missing, cable, "1", "opening the clock in MIDI_DEVICE_CLOCK: open " + missing},
		{"no output", "/dev/null", missing, "1", "opening the output in MIDI_DEVICE_OUT: open " + missing},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			devices, err := Open(func(name string) string {
				return map[string]string{"MIDI_DEVICE_CLOCK": c.clock, "MIDI_DEVICE_OUT": c.out, "MIDI_CHANNEL_OUT": c.channel}[name]
			})
			if c.want != "" {
				if err == nil || !strings.Contains(err.Error(), c.want) {
					t.Errorf("the error is %v, want %s", err, c.want)
				}
				return
			}
			if err != nil {
				t.Fatal(err)
			}
			defer devices.Close()
			if (devices.Clock == devices.Out) != (c.clock == c.out) || fmt.Sprint(devices.Channel) != c.channel {
				t.Errorf("the devices are %+v", devices)
			}
		})
	}
}
