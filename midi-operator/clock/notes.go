package clock

import (
	"fmt"
	"io"
	"time"
)

// writeSize holds more notes than a beat ever has, so that no write allocates
// memory while the music plays.
const writeSize = 1024

// An Output is an open MIDI device. A write waits while the device is full.
type Output interface {
	io.Writer
	SetWriteDeadline(time.Time) error
}

// Notes collects the messages of one moment, and sends them in one write.
type Notes struct {
	out     Output
	channel byte // from 0 to 15, as in the messages
	buffer  []byte
	err     error
}

// Begin starts a note.
func (n *Notes) Begin(key, velocity byte) {
	n.buffer = append(n.buffer, 0x90|n.channel, key, velocity)
}

// End ends a note.
func (n *Notes) End(key byte) { n.buffer = append(n.buffer, 0x80|n.channel, key, 0) }

// EndAll ends every note on the channel, also one whose end the cable lost
// (All Notes Off, controller 123).
func (n *Notes) EndAll() { n.buffer = append(n.buffer, 0xB0|n.channel, 123, 0) }

// Send writes what was collected. The follower returns the first error.
func (n *Notes) Send() {
	if len(n.buffer) == 0 {
		return
	}
	if _, err := n.out.Write(n.buffer); err != nil && n.err == nil {
		n.err = fmt.Errorf("sending notes to the output: %w", err)
	}
	n.buffer = n.buffer[:0]
}
