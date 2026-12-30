package clock

import (
	"fmt"
	"os"
	"strconv"
)

// Devices are what the claim of a Sequencer gives its container.
type Devices struct {
	Clock, Out *os.File
	Channel    int // from 1 to 16
}

// Open opens the devices that the variables name.
func Open(env func(string) string) (*Devices, error) {
	channel, err := strconv.Atoi(env("MIDI_CHANNEL_OUT"))
	if err != nil || channel < 1 || channel > 16 {
		return nil, fmt.Errorf("MIDI_CHANNEL_OUT is %q, want a MIDI channel from 1 to 16", env("MIDI_CHANNEL_OUT"))
	}
	// The clock comes first, because the kernel drops what it sends to a
	// device that nobody has open. One virtual cable can carry both
	// directions, and the two names are then the same.
	from, to := env("MIDI_DEVICE_CLOCK"), env("MIDI_DEVICE_OUT")
	mode := os.O_RDONLY
	if from == to {
		mode = os.O_RDWR
	}
	clock, err := os.OpenFile(from, mode, 0)
	if err != nil {
		return nil, fmt.Errorf("opening the clock in MIDI_DEVICE_CLOCK: %w", err)
	}
	out := clock
	if from != to {
		if out, err = os.OpenFile(to, os.O_WRONLY, 0); err != nil {
			clock.Close()
			return nil, fmt.Errorf("opening the output in MIDI_DEVICE_OUT: %w", err)
		}
	}
	return &Devices{Clock: clock, Out: out, Channel: channel}, nil
}

// Close closes the devices.
func (d *Devices) Close() {
	d.Clock.Close()
	d.Out.Close() // The second close of one file does nothing.
}
