package clock

// NotRunning is the Bar Marker of a song that stands still, and BarUnknown
// the one of a song that runs without numbers.
const (
	NotRunning = -0x2000
	BarUnknown = 0x1FFF
)

// A listener gets what the clock says, in the order of its bytes.
type listener interface {
	tick()
	start()
	stop()
	// barMarker gives the number of the bar that begins at the next tick.
	// The bars of a count-in end with 0.
	barMarker(bar int)
	meter(beats, unit int)
	loop(bar LoopBar)
	program(number int) // from 1 to 128, as people count
}

// A reader finds the messages in the bytes of a clock. A timing message
// can come between the bytes of another one.
type reader struct {
	message [loopMessageSize]byte
	length  int
}

func (r *reader) receive(b byte, to listener) {
	switch {
	case b == 0xF8:
		to.tick()
	case b == 0xFA:
		to.start()
	case b == 0xFC:
		to.stop()
	case b > 0xF8:
	case b >= 0x80 && b != 0xF7:
		r.message[0], r.length = b, 1
	case b == 0xF7 && r.message[0] != 0xF0:
		r.length = 0 // It ends only a SysEx, and cuts any other message short.
	case r.length == 0 || r.length == len(r.message):
		// A longer message is none of ours.
	default:
		r.message[r.length] = b
		r.length++
		r.complete(to)
	}
}

func (r *reader) complete(to listener) {
	m := r.message[:r.length]
	if m[0]&0xF0 == 0xC0 {
		to.program(int(m[1]) + 1)
		r.length = 1 // The kernel leaves out a status byte that repeats.
		return
	}
	if m[0] != 0xF0 || m[len(m)-1] != 0xF7 {
		return
	}
	r.length = 0
	if bar, ok := ReadLoopBar(m); ok {
		to.loop(bar)
		return
	}
	// Universal Real Time, for any device, with Notation Information.
	if len(m) < 8 || m[1] != 0x7F || m[3] != 0x03 {
		return
	}
	switch m[4] {
	case 0x01: // Bar Marker, with a number of 14 bits that can be negative
		bar := int(m[5]) | int(m[6])<<7
		if bar >= 0x2000 {
			bar -= 0x4000
		}
		to.barMarker(bar)
	case 0x02, 0x42: // Time Signature, now or from the next bar on
		// More than one pair of numbers is a bar of several meters, and no
		// pattern has one.
		if len(m) == 11 && m[7] <= 6 {
			to.meter(int(m[6]), 1<<m[7])
		} else {
			to.meter(0, 0)
		}
	}
}
