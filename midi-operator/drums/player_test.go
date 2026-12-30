package main

import (
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"strings"
	"sync"
	"testing"
	"testing/synctest"
	"time"

	"github.com/liken-sh/liken/midi-operator/clock"
)

func TestTheDrumsComeInAfterTheCountInAndRepeat(t *testing.T) {
	patterns := library(t, map[string]string{"rock/001-quarters": quarters})
	synctest.Test(t, func(t *testing.T) {
		r := newRoom(t, patterns)
		r.bar(0, 4, 4)
		r.ticks(96)
		wantList(t, "in the count-in", r.starts())
		r.bar(1, 4, 4)
		r.send(0xFA)
		r.ticks(96)
		r.bar(2, 4, 4)
		r.ticks(96)
		r.bar(3, 4, 4)
		r.ticks(24)
		r.close()
		wantList(t, "starts", r.starts(),
			"2400 36", "3000 36", "3600 36", "4200 36",
			"4800 38", "5400 38", "6000 38", "6600 38", "7200 36")
	})
}

func TestALateProgramJoinsAtTheNextBarInItsPlace(t *testing.T) {
	patterns := library(t, map[string]string{"rock/001-quarters": quarters})
	synctest.Test(t, func(t *testing.T) {
		r := newRoom(t, patterns)
		r.ticks(40) // the rest of bar 5
		r.bar(6, 4, 4)
		r.ticks(30)
		r.close()
		wantList(t, "starts", r.starts(), "1000 38", "1600 38")
	})
}

func TestTheDrumsFollowATempoThatChangesInABar(t *testing.T) {
	patterns := library(t, map[string]string{"rock/001-quarters": quarters})
	synctest.Test(t, func(t *testing.T) {
		r := newRoom(t, patterns)
		r.bar(1, 4, 4)
		r.ticks(36)
		r.interval = 10 * time.Millisecond
		r.ticks(60)
		r.close()
		wantList(t, "starts", r.starts(), "0 36", "600 36", "1020 36", "1260 36")
	})
}

func TestANoteBetweenTwoTicksKeepsItsPlace(t *testing.T) {
	// At 100 quarter notes a minute, 10 ms are 0.4 of a tick.
	patterns := library(t, map[string]string{"rock/001-late": "tempo 100\nlate snare 10\nbar 1\nsnare 88..\n"})
	synctest.Test(t, func(t *testing.T) {
		r := newRoom(t, patterns)
		r.bar(1, 4, 4)
		r.ticks(24)
		r.interval = 5 * time.Millisecond
		r.send(0xF8)
		time.Sleep(5 * time.Millisecond)
		r.send(0xF8) // The next tick is here before the late note was due.
		r.close()
		wantList(t, "starts", r.starts(), "10 38", "605 38")
	})
}

func TestAPatternInAnotherMeterIsSilent(t *testing.T) {
	patterns := library(t, map[string]string{
		"rock/001-quarters": quarters,
		"rock/002-waltz":    "tempo 100\nmeter 3/4\nbar 1\nrim 8..\n",
	})
	synctest.Test(t, func(t *testing.T) {
		r := newRoom(t, patterns)
		r.bar(1, 3, 4)
		r.ticks(60)
		r.send(0xC0, 1)
		r.ticks(12)
		wantList(t, "4/4 on a clock in 3/4", r.starts())
		r.bar(2, 3, 4)
		r.ticks(72)
		r.bar(3, 3, 4)
		r.ticks(72)
		r.bar(4, 4, 4)
		r.ticks(96)
		r.close()
		wantList(t, "starts", r.starts(), "1800 37", "3600 37")
	})
}

func TestAProgramChangeCountsFromTheNextBar(t *testing.T) {
	patterns := library(t, map[string]string{
		"rock/001-quarters":   quarters,
		"funk/025-rim":        "tempo 100\nbar 1\nrim 8...\n",
		"latin/128-last-clap": "tempo 100\nbar 1\nclap 8...\n",
	})
	synctest.Test(t, func(t *testing.T) {
		r := newRoom(t, patterns)
		r.bar(1, 4, 4)
		r.ticks(30)
		r.send(0xC9, 24)
		r.ticks(66)
		r.bar(2, 4, 4)
		r.ticks(90)
		r.send(0xC9, 24)
		r.ticks(3)
		r.send(127) // The kernel leaves out the status byte that repeats.
		r.ticks(3)
		r.bar(3, 4, 4)
		r.ticks(10)
		r.send(0xC9, 60) // No pattern has this number.
		r.ticks(86)
		r.bar(4, 4, 4)
		r.ticks(96)
		r.close()
		wantList(t, "starts", r.starts(), "0 36", "600 36", "1200 36", "1800 36", "2400 37", "4800 39", "7200 39")
	})
}

func TestStopEndsANoteInItsMiddle(t *testing.T) {
	patterns := library(t, map[string]string{"rock/001-crash": "tempo 100\nbar 1\ncrash 8...\nkick 8888\n"})
	synctest.Test(t, func(t *testing.T) {
		r := newRoom(t, patterns)
		r.bar(1, 4, 4)
		r.ticks(3)
		r.send(0xFC)
		r.isQuiet()
		wantList(t, "ends", r.ends(), "75 36", "75 49")
		r.ticks(96) // A sender can send ticks while the song stands still.
		wantList(t, "after Stop", r.starts(), "0 36", "0 49")
		r.bar(1, 4, 4)
		r.send(0xFA)
		r.ticks(3)
		r.close()
		wantList(t, "after the next Start", r.starts()[2:], "2475 36", "2475 49")
	})
}

func TestTheNotesEndWhenTheTicksDo(t *testing.T) {
	patterns := library(t, map[string]string{"rock/001-crash": "tempo 100\nbar 1\ncrash 8...\n"})
	synctest.Test(t, func(t *testing.T) {
		r := newRoom(t, patterns)
		r.bar(1, 4, 4)
		r.ticks(3)
		time.Sleep(time.Hour)
		r.isQuiet()
		wantList(t, "ends", r.ends(), "560 49")
		r.ticks(96) // in the middle of a bar that nobody knows
		r.bar(5, 4, 4)
		r.ticks(1)
		r.close()
		wantList(t, "starts", r.starts(), "0 49", "3602475 49")
	})
}

func TestTheNotesEndWhenTheProgramDoes(t *testing.T) {
	patterns := library(t, map[string]string{"rock/001-crash": "tempo 100\nbar 1\ncrash 8...\n"})
	synctest.Test(t, func(t *testing.T) {
		r := newRoom(t, patterns)
		r.bar(1, 4, 4)
		r.ticks(3)
		r.close()
		wantList(t, "ends", r.ends(), "75 49")
	})
}

func TestTheNotesOfABeatAreOneWriteWithTheKickFirst(t *testing.T) {
	patterns := library(t, map[string]string{
		"rock/001-all": "tempo 100\nbar 1\ncrash 8...\nhat 8...\nfloor-tom 8...\nsnare 8...\nkick 8...\n",
	})
	synctest.Test(t, func(t *testing.T) {
		r := newRoom(t, patterns)
		r.bar(1, 4, 4)
		r.ticks(1)
		r.close()
		if got, want := fmt.Sprintf("%X", r.writes[0].data), "992470992670992970992A70993170"; got != want {
			t.Errorf("the first write is %s, want %s", got, want)
		}
	})
}

func TestASenderWithoutBarMarkers(t *testing.T) {
	patterns := library(t, map[string]string{"rock/001-quarters": quarters})
	synctest.Test(t, func(t *testing.T) {
		r := newRoom(t, patterns)
		r.ticks(10)
		r.send(0xFA)
		r.ticks(97)
		r.close()
		wantList(t, "starts", r.starts(), "250 36", "850 36", "1450 36", "2050 36", "2650 38")
	})
}

func TestBarMarkersWithoutANumber(t *testing.T) {
	patterns := library(t, map[string]string{"rock/001-quarters": quarters})
	synctest.Test(t, func(t *testing.T) {
		r := newRoom(t, patterns)
		r.bar(clock.BarUnknown, 4, 4)
		r.ticks(96)
		r.bar(clock.BarUnknown, 4, 4)
		r.ticks(1)
		r.bar(clock.NotRunning, 4, 4)
		r.isQuiet()
		r.ticks(96)
		r.close()
		wantList(t, "starts", r.starts(), "0 36", "600 36", "1200 36", "1800 36", "2400 38")
	})
}

func TestMessagesOfOthersChangeNothing(t *testing.T) {
	patterns := library(t, map[string]string{"rock/001-quarters": quarters})
	synctest.Test(t, func(t *testing.T) {
		r := newRoom(t, patterns)
		r.bar(1, 4, 4)
		r.send(0xFE)                                                       // Active Sensing
		r.send(0x99, 38, 100)                                              // a note
		r.send(0xF0, 0x7F, 0x7F, 4, 1, 0, 0x7F, 0xF7)                      // Master Volume
		r.send(0xF0, 0x41, 0x10, 0xF7)                                     // a synthesizer's own
		r.send(append(append([]byte{0xF0}, make([]byte, 99)...), 0xF7)...) // a long one
		r.send(0xF0, 0x7F, 0x7F, 3, 0xF8, 2, 4, 4, 2, 24, 8, 0xF7)         // a tick inside of one
		r.close()
		wantList(t, "starts", r.starts(), "0 36")
	})
}

func TestAMessageThatIsCutShortIsDropped(t *testing.T) {
	patterns := library(t, map[string]string{
		"rock/001-quarters": quarters,
		"rock/002-rim":      "tempo 100\nbar 1\nrim 8...\n",
	})
	synctest.Test(t, func(t *testing.T) {
		r := newRoom(t, patterns)
		r.send(0xC9, 5, 0xF7)
		r.send(1) // After the F7, this belongs to no message.
		r.send(0xC9, 0xF7)
		r.bar(1, 4, 4)
		r.ticks(1)
		r.close()
		wantList(t, "starts", r.starts(), "0 36")
	})
}

// A slowOutput holds up its second write, as a cable does that nobody empties.
type slowOutput struct {
	*room
	count int
}

func (s *slowOutput) Write(data []byte) (int, error) {
	if s.count++; s.count == 2 {
		time.Sleep(600 * time.Millisecond)
	}
	return s.room.Write(data)
}

// A kernelClock keeps the bytes until somebody reads them. Like a file, it
// gives none of them once the deadline is over.
type kernelClock struct {
	lock     sync.Mutex
	waiting  []byte
	deadline time.Time
	changed  chan struct{}
}

func (c *kernelClock) send(data ...byte) {
	c.change(func() { c.waiting = append(c.waiting, data...) })
}

func (c *kernelClock) SetReadDeadline(deadline time.Time) error {
	c.change(func() { c.deadline = deadline })
	return nil
}

func (c *kernelClock) change(how func()) {
	c.lock.Lock()
	defer c.lock.Unlock()
	how()
	select {
	case c.changed <- struct{}{}:
	default:
	}
}

func (c *kernelClock) Read(data []byte) (int, error) {
	for {
		c.lock.Lock()
		if !c.deadline.IsZero() && !time.Now().Before(c.deadline) {
			c.lock.Unlock()
			return 0, os.ErrDeadlineExceeded
		}
		n := copy(data, c.waiting)
		c.waiting = c.waiting[n:]
		var over <-chan time.Time
		if !c.deadline.IsZero() {
			over = time.After(time.Until(c.deadline))
		}
		c.lock.Unlock()
		if n > 0 {
			return n, nil
		}
		select {
		case <-c.changed:
		case <-over:
		}
	}
}

func TestTicksThatWaitedThroughAStallStillCount(t *testing.T) {
	patterns := library(t, map[string]string{"rock/001-quarters": quarters})
	synctest.Test(t, func(t *testing.T) {
		ctx, leave := context.WithCancel(t.Context())
		r := &room{t: t, started: time.Now(), leave: leave, done: make(chan error, 1)}
		clock := &kernelClock{changed: make(chan struct{}, 1)}
		go func() { r.done <- newPlayer(&slowOutput{room: r}, 10, patterns).play(ctx, clock) }()
		clock.send(0xF0, 0x7F, 0x7F, 3, 1, 1, 0, 0xF7)
		for range 96 {
			synctest.Wait()
			clock.send(0xF8)
			time.Sleep(interval)
		}
		time.Sleep(time.Minute)
		// The second write is the end of the first kick, on tick 5.
		wantList(t, "starts", r.starts(), "0 36", "725 36", "1200 36", "1800 36")
		r.close()
	})
}

func TestABarOfSeveralMetersIsSilent(t *testing.T) {
	patterns := library(t, map[string]string{"rock/001-quarters": quarters})
	synctest.Test(t, func(t *testing.T) {
		r := newRoom(t, patterns)
		r.send(0xF0, 0x7F, 0x7F, 3, 2, 6, 4, 2, 24, 8, 3, 3, 0xF7)
		r.send(0xF0, 0x7F, 0x7F, 3, 1, 1, 0, 0xF7)
		r.ticks(120)
		r.close()
		wantList(t, "starts", r.starts())
	})
}

func TestTheDrumsEndWithTheirDevices(t *testing.T) {
	patterns := library(t, map[string]string{"rock/001-quarters": quarters})
	t.Run("the clock", func(t *testing.T) {
		synctest.Test(t, func(t *testing.T) {
			r := newRoom(t, patterns)
			r.bar(1, 4, 4)
			r.ticks(1)
			r.sender.Close()
			if err := <-r.done; !errors.Is(err, io.EOF) || !strings.Contains(err.Error(), "reading the clock") {
				t.Errorf("the drums ended with %v", err)
			}
			r.isQuiet()
		})
	})
	t.Run("the output", func(t *testing.T) {
		synctest.Test(t, func(t *testing.T) {
			r := newRoom(t, patterns)
			r.refuses = errors.New("no such device")
			r.bar(1, 4, 4)
			r.send(0xF8)
			if err := <-r.done; !errors.Is(err, r.refuses) || !strings.Contains(err.Error(), "sending notes to the output") {
				t.Errorf("the drums ended with %v", err)
			}
		})
	})
}

type discard struct{}

func (discard) Write(data []byte) (int, error)   { return len(data), nil }
func (discard) SetWriteDeadline(time.Time) error { return nil }

func TestPlayingAllocatesNothing(t *testing.T) {
	patterns := library(t, map[string]string{"rock/001-quarters": quarters})
	p := newPlayer(discard{}, 10, patterns)
	now := time.Now()
	bar := append([]byte{0xF0, 0x7F, 0x7F, 3, 1, 1, 0, 0xF7}, []byte(strings.Repeat("\xF8", 96))...)
	play := func() {
		for _, b := range bar {
			now = now.Add(interval)
			p.Receive(now, b)
		}
	}
	play() // The first bar writes to the log.
	if count := testing.AllocsPerRun(10, play); count != 0 {
		t.Errorf("one bar allocated %v times", count)
	}
}
