package sequencer

import "time"

// ClockPort is the private port that hears clocks. Connect the source of
// a clock to it. Notes don't arrive there, because the client's filter
// leaves them out.
func (s *Sequencer) ClockPort() Address { return s.clock }

// Tick is one message of a clock, as MIDI bytes. At is when this program
// read it.
type Tick struct {
	From Address
	Data []byte
	At   time.Time
}

// Ticks delivers what the connected clocks send, in arrival order: each
// System Real-Time message and each complete SysEx message.
//
// It closes with Changes and shares its Err. A receiver that falls 2,000
// messages behind loses the ones after them, so the kernel's queue never
// fills up and holds up the clock.
func (s *Sequencer) Ticks() <-chan Tick { return s.ticks }

// Only listen writes here.
func (s *Sequencer) tick(from Address, message []byte) {
	select {
	case s.ticks <- Tick{from, message, time.Now()}:
	default:
	}
}

// longestBar is more than any SysEx message of a clock. The longest is a
// Time Signature, and one with several parts in a bar still fits.
const longestBar = 64

// barFragment joins the events of one SysEx message. A message that is
// too long or broken is left out, because the next bar repeats it.
func (s *Sequencer) barFragment(partial map[Address][]byte, from Address, data []byte) {
	message := partial[from]
	delete(partial, from)
	for _, b := range data {
		switch {
		case b == 0xf0:
			message = []byte{b}
		case message == nil:
		case b == 0xf7:
			s.tick(from, append(message, b))
			message = nil
		case b >= 0x80 || len(message) == longestBar:
			message = nil
		default:
			message = append(message, b)
		}
	}
	if message != nil && len(partial) < maxSources {
		partial[from] = message
	}
}
