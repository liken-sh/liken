// Package clock plays a part on a MIDI clock. It reads the clock, knows the
// bar and the tick, and sends the notes. What to play is up to the part, such
// as the drums or the bass.
package clock

import (
	"context"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"os"
	"sync"
	"time"
)

const (
	// TicksPerQuarterNote is the rate of a MIDI clock.
	TicksPerQuarterNote = 24

	// silence is how late the next tick can be before the clock is taken for
	// gone. A sender that stood still for less sends its late ticks. The
	// slowest tempo that a part follows is 5 quarter notes a minute.
	silence = 500 * time.Millisecond

	// longestTick limits how long the next tick is expected to take, so that
	// a note doesn't sound on for much longer after a slow clock is gone.
	longestTick = 100 * time.Millisecond

	// grace is how long the follower looks for ticks that came in a stall,
	// after the silence is over. A read whose deadline passed gives no bytes,
	// also when some wait.
	grace = 10 * time.Millisecond

	// farewell is how long a write may wait once the program has to end.
	farewell = 500 * time.Millisecond
)

// An Input is an open MIDI device. A read waits until a byte comes or the
// deadline passes.
type Input interface {
	io.Reader
	SetReadDeadline(time.Time) error
}

// A Part is what plays on the clock. The follower calls all of it in one
// goroutine.
type Part interface {
	// Overdue plays what was due before the tick that just came. The tempo
	// rose, and the tick was there first.
	Overdue()
	// Bar begins a bar. Its number and its meter are in the follower.
	Bar()
	// Tick plays what is due at the tick in Position.
	Tick()
	// Due is when something is due before the next tick, or zero.
	Due() time.Time
	// Wake plays what is due by now.
	Wake()
	// Stop ends every note.
	Stop()
	// Program selects a pattern, by a number from 1 to 128.
	Program(number int)
	// QuarterNotesPerMinute is the tempo to expect until two ticks came.
	QuarterNotesPerMinute() int
}

// A Follower knows where the song is. A part reads its fields, and changes
// none.
type Follower struct {
	Notes
	part   Part
	reader reader

	Beats, Unit int // the clock's meter

	Running   bool // Ticks count, from a bar's first until Stop.
	begins    bool // The next tick begins a bar.
	BarNumber int  // of that bar, or of the one that plays
	Position  int  // the next tick in the bar
	barTicks  int
	loops     loops

	Now      time.Time     // when the bytes came that are read now
	lastTick time.Time     // when the last tick came
	interval time.Duration // between the last two ticks
	doubted  bool          // The silence is over, and the last look for ticks isn't.
	Ticks    uint64        // all ticks so far

	others []other
	lock   sync.Mutex // of arrived and broken
	// arrived has the bytes of the other inputs that nobody has read yet, and
	// broken the end of one.
	arrived []arrival
	broken  error
}

// Follow makes the follower of a part, whose notes go to out.
func Follow(part Part, out Output, channel int) *Follower {
	return &Follower{
		Notes: Notes{out: out, channel: byte(channel - 1), buffer: make([]byte, 0, writeSize)},
		part:  part, Beats: 4, Unit: 4,
	}
}

// Play follows the clock until ctx ends, and leaves no note on.
func (f *Follower) Play(ctx context.Context, from Input) (err error) {
	defer f.listen(from)()
	// The end of ctx wakes a read that waits, and soon a write.
	defer context.AfterFunc(ctx, func() {
		f.out.SetWriteDeadline(time.Now().Add(farewell))
		from.SetReadDeadline(time.Now())
	})()
	defer func() {
		if left := f.leave(); err == nil {
			err = left
		}
	}()
	input := make([]byte, 256)
	for {
		if err := from.SetReadDeadline(f.deadline()); err != nil {
			return fmt.Errorf("waiting for the clock: %w", err)
		}
		if ctx.Err() != nil {
			return nil
		}
		// Whoever brings something from another input moves the deadline to
		// now after that. So nothing that comes after this look waits.
		if heard, err := f.hear(); err != nil {
			return err
		} else if heard {
			continue
		}
		n, err := from.Read(input)
		f.Now = time.Now()
		for _, b := range input[:n] {
			f.reader.receive(b, f)
		}
		if errors.Is(err, os.ErrDeadlineExceeded) {
			if heard, err := f.hear(); err != nil {
				return err
			} else if !heard {
				f.wake()
			}
		} else if err != nil {
			return fmt.Errorf("reading the clock: %w", err)
		}
		if f.err != nil && ctx.Err() == nil {
			return f.err
		}
	}
}

// Receive takes one byte of the clock that came at a time.
func (f *Follower) Receive(at time.Time, b byte) {
	f.Now = at
	f.reader.receive(b, f)
}

// leave ends every note, also after a write that failed.
func (f *Follower) leave() error {
	f.err = nil
	f.out.SetWriteDeadline(time.Now().Add(farewell))
	f.stop()
	return f.err
}

// deadline is when something has to happen without a byte from the clock. A
// clock that stands still has none.
func (f *Follower) deadline() time.Time {
	if !f.Running {
		return time.Time{}
	}
	if f.doubted {
		return time.Now().Add(grace)
	}
	over := f.over()
	if due := f.part.Due(); !due.IsZero() && due.Before(over) {
		return due
	}
	return over
}

// over is when the next tick is too late.
func (f *Follower) over() time.Time {
	return f.lastTick.Add(min(f.interval, longestTick) + silence)
}

// At is the time after the last tick, by a part of a tick in 1/65536, if the
// next tick takes as long to come as the last one did.
func (f *Follower) At(after int64) time.Time {
	return f.lastTick.Add(f.interval * time.Duration(after) >> 16)
}

func (f *Follower) wake() {
	f.part.Wake()
	if !f.Running || f.Now.Before(f.over()) {
		return
	}
	if f.doubted {
		slog.Warn("The clock stopped without a Stop")
		f.stop()
		return
	}
	f.doubted = true
}

func (f *Follower) tick() {
	f.interval = f.Now.Sub(f.lastTick)
	if f.interval >= silence { // The clock stood still.
		f.interval = time.Minute / time.Duration(TicksPerQuarterNote*f.part.QuarterNotesPerMinute())
	}
	f.lastTick, f.doubted = f.Now, false
	f.Ticks++
	f.part.Overdue()
	// A sender that sends no Bar Markers still counts its bars from Start on.
	if f.begins || f.Running && f.Position == f.barTicks {
		f.beginBar()
	}
	if f.Running {
		f.part.Tick()
		f.Position++
	}
}

func (f *Follower) beginBar() {
	if !f.begins {
		f.BarNumber++
	}
	f.Running, f.begins, f.Position = true, false, 0
	f.barTicks = 0
	if f.Unit > 0 {
		f.barTicks = 4 * TicksPerQuarterNote * f.Beats / f.Unit
	}
	f.part.Bar()
}

// stop waits for the next Bar Marker or Start.
func (f *Follower) stop() {
	f.part.Stop()
	f.Running, f.begins, f.doubted = false, false, false
	f.loops = loops{} // The next start has other bars with these numbers.
}

func (f *Follower) start() { f.begins, f.BarNumber = true, 1 }

func (f *Follower) barMarker(bar int) {
	switch {
	case bar == NotRunning:
		f.stop()
		return
	case bar != BarUnknown:
		f.BarNumber = bar
	case !f.Running:
		f.BarNumber = 1
	default:
		f.BarNumber++
	}
	f.begins = true
}

func (f *Follower) loop(bar LoopBar) { f.loops.add(bar) }

func (f *Follower) meter(beats, unit int) { f.Beats, f.Unit = beats, unit }

func (f *Follower) program(number int) { f.part.Program(number) }
