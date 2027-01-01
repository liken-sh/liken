package sequencer

import (
	"encoding/hex"
	"slices"
	"testing"
	"testing/synctest"
	"time"
)

func short(kind uint8, from, to Address) []byte {
	return event{kind: kind, source: from, destination: to}.append(nil)
}

// heard returns the messages that arrived until now, in hexadecimal.
func heard(s *Sequencer) []string {
	synctest.Wait()
	var all []string
	for len(s.ticks) > 0 {
		m := <-s.ticks
		all = append(all, m.From.String()+" "+hex.EncodeToString(m.Data))
	}
	return all
}

// The kernel can split a SysEx message, and can deliver the parts of two
// cables in turn.
func TestAClockArrivesWhole(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		r := studioRouter()
		s := r.join(t)
		at := time.Now()
		clock := s.ClockPort()
		raw := slices.Concat(
			received(keyboard, clock, []byte{0xf0, 0x7f, 0x7f}), short(eventClock, synthesizer, clock),
			received(keyboard, clock, []byte{3, 1, 5, 0, 0xf7}),
			short(eventStart, keyboard, clock), short(eventContinue, keyboard, clock), short(eventStop, keyboard, clock),
		)
		r.reads <- read{raw: raw}
		if got, want := heard(s), []string{"28:0 f8", "24:0 f07f7f03010500f7", "24:0 fa", "24:0 fb", "24:0 fc"}; !slices.Equal(got, want) {
			t.Errorf("heard %q, want %q", got, want)
		}
		r.reads <- read{raw: short(eventClock, keyboard, clock)}
		synctest.Wait()
		if m := <-s.Ticks(); !m.At.Equal(at) {
			t.Errorf("the tick is from %s, want %s", m.At, at)
		}
	})
}

// What isn't of a clock goes nowhere, and a broken message is left out.
func TestAClockPortHearsNothingElse(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		r := studioRouter()
		s := r.join(t)
		long := make([]byte, longestBar+9)
		long[0] = 0xf0
		r.reads <- read{raw: slices.Concat(
			short(eventClock, keyboard, s.SysExPort()),
			received(keyboard, s.ClockPort(), []byte{1, 2, 0xf7}),
			received(keyboard, s.ClockPort(), []byte{0xf0, 1, 0x90, 2, 0xf7}),
			received(keyboard, s.ClockPort(), append(long, 0xf7)),
		)}
		if got := heard(s); len(got) != 0 {
			t.Errorf("heard %q, want nothing", got)
		}
		if len(s.messages) != 0 {
			t.Error("a message of a clock arrived as an answer of an instrument")
		}
	})
}

// A receiver that stands still loses messages and holds up nobody.
func TestAClockNeverWaitsForItsReader(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		r := studioRouter()
		s := r.join(t)
		if r.pool.client != ownClient || r.pool.inputPool != 2000 {
			t.Errorf("the queue is %+v, want 2000 events for this client", r.pool)
		}
		for range longestQueue + 10 {
			r.reads <- read{raw: short(eventClock, keyboard, s.ClockPort())}
		}
		if got := len(heard(s)); got != longestQueue {
			t.Errorf("%d ticks are waiting, want %d", got, longestQueue)
		}
	})
}

func TestSilenceEndsOnlyTheNotesOfTheGivenChannels(t *testing.T) {
	r := studioRouter()
	if err := r.join(t).Silence(t.Context(), synthesizer, 10); err != nil {
		t.Fatal(err)
	}
	if got, want := controls(r.sent), []control{{9, 64, 0}, {9, 123, 0}}; !slices.Equal(got, want) {
		t.Errorf("got %v, want %v", got, want)
	}
}

func TestSendDeliversOneShortMessage(t *testing.T) {
	cases := []struct {
		name    string
		message []byte
		kind    uint8
		data    [12]byte
		refused bool
	}{
		{name: "Stop", message: []byte{0xfc}, kind: 32},
		{name: "Program Change", message: []byte{0xc9, 5}, kind: 11, data: [12]byte{0: 9, 8: 5}},
		{name: "a note", message: []byte{0x90, 60, 100}, refused: true},
		{name: "a program over 127", message: []byte{0xc9, 0x80}, refused: true},
		{name: "Control Change", message: []byte{0xb9, 3, 127}, kind: 10, data: [12]byte{0: 9, 4: 3, 8: 127}},
		{name: "a controller over 127", message: []byte{0xb9, 0x80, 1}, refused: true},
		{name: "a value over 127", message: []byte{0xb9, 3, 0x80}, refused: true},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			r := studioRouter()
			err := r.join(t).Send(t.Context(), synthesizer, c.message)
			if (err != nil) != c.refused {
				t.Fatalf("got %v", err)
			}
			if !c.refused && (len(r.sent) != 1 || r.sent[0].kind != c.kind || r.sent[0].data != c.data || r.sent[0].destination != synthesizer) {
				t.Errorf("sent %+v", r.sent)
			}
		})
	}
	if err := studioRouter().join(t).Send(t.Context(), Address{99, 0}, []byte{0xfc}); err == nil {
		t.Error("sent to a port that is gone")
	}
}
