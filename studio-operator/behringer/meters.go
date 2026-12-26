package behringer

// The levels of the mixer's signals, for a program that shows them. The
// mixer measures its own signals and sends numbers, so nobody can hear
// the room through this.
//
// The request for levels has an argument, and a message with an argument
// is also how a person changes a setting of this mixer. So the one
// request is a constant here, and encode still can't write an argument.

import (
	"context"
	"encoding/binary"
	"fmt"
	"net"
	"slices"
	"time"
)

// levelBank is the bank of levels that a subscription asks for, and also
// the address of the packets that the mixer answers with. Behringer's
// document lists it as 16 mono inputs, 5 stereo effect returns and Aux, 6
// buses, 4 effect sends, the main mix, and the monitor. All but the last
// two are before the fader.
const (
	levelBank = "/meters/1"
	bankSize  = 40
)

// levelRequest subscribes a connection to levelBank for 10 seconds, or
// for 5 with some requests of this kind, as others have measured. The
// mixer then sends the bank about 20 times a second.
var levelRequest = slices.Concat(padded("/meters"), padded(",s"), padded(levelBank))

// levelSilence is how long the mixer can send no levels before
// FollowLevels reports a failure. One renewal happens in that time, so
// one lost request doesn't cause a failure.
const levelSilence = 5 * time.Second

// MeterPlace returns the index of a USB signal in the levels that
// FollowLevels delivers. The signal is one of Capture.Signal in the
// studio package, such as Ch07, AuxL, or Bus1. It returns false for a
// signal that has no level.
func MeterPlace(signal string) (int, bool) {
	// The bank has the signals in the order of the USB routing. The
	// levels of the monitor follow, and no USB channel carries it.
	at := slices.Index(signals, signal)
	return at, at >= 0
}

// FollowLevels delivers the levels of a mixer until ctx ends, on a
// connection of its own to address, which has the form of a Mixer's
// spec.behringer.address. dial opens the connection, and nil uses the
// network's UDP.
//
// Each call of deliver has 40 levels in dBFS, and MeterPlace finds the
// one of a signal. When the levels stop, deliver gets nil and the reason
// once. FollowLevels then tries again at least once a minute, and the
// next levels show that the mixer is back. deliver runs on the goroutine
// of FollowLevels and must not block.
func FollowLevels(ctx context.Context, dial func(ctx context.Context, network, address string) (net.Conn, error), address string, deliver func(levels []float64, err error)) {
	if dial == nil {
		dial = (&net.Dialer{}).DialContext
	}
	address = Endpoint(address)
	wait, reported := minBackoff, false
	for {
		err := followOnce(ctx, dial, address, func(levels []float64) {
			wait, reported = minBackoff, false
			deliver(levels, nil)
		})
		if ctx.Err() != nil {
			return
		}
		if !reported {
			deliver(nil, err)
			reported = true
		}
		select {
		case <-ctx.Done():
			return
		case <-time.After(wait):
		}
		wait = min(wait*2, maxBackoff)
	}
}

// followOnce delivers levels from one connection. The error says why
// they stopped.
func followOnce(ctx context.Context, dial func(ctx context.Context, network, address string) (net.Conn, error), address string, deliver func([]float64)) error {
	conn, err := open(ctx, dial, address)
	if err != nil {
		return err
	}
	incoming := receive(conn)
	defer incoming.stop()

	renew := time.NewTicker(renewInterval)
	defer renew.Stop()
	silence := time.NewTimer(levelSilence)
	defer silence.Stop()
	for {
		if _, err := conn.Write(levelRequest); err != nil {
			return fmt.Errorf("asking %s for its levels: %w", address, cause(err))
		}
		for renewed := false; !renewed; {
			select {
			case <-ctx.Done():
				return ctx.Err()
			case packet := <-incoming.packets:
				if levels, isBank := parseLevels(packet); isBank {
					silence.Reset(levelSilence)
					deliver(levels)
				}
			case err := <-incoming.failed:
				return fmt.Errorf("reading from %s: %w", address, cause(err))
			case <-silence.C:
				return fmt.Errorf("%s sent no levels for %s", address, levelSilence)
			case <-renew.C:
				renewed = true
			}
		}
	}
}

// parseLevels returns the levels of a packet in dBFS, and false for a
// packet that isn't levelBank. The packet has one blob: a count, and then
// that many levels in steps of 1/256 dB. Unlike every other number of the
// protocol, these are little-endian.
func parseLevels(packet []byte) ([]float64, bool) {
	m, err := decode(packet)
	if err != nil || m.address != levelBank || len(m.arguments) != 1 {
		return nil, false
	}
	bank, isBlob := m.arguments[0].([]byte)
	if !isBlob || len(bank) != 4+2*bankSize || binary.LittleEndian.Uint32(bank) != bankSize {
		return nil, false
	}
	levels := make([]float64, bankSize)
	for place := range levels {
		levels[place] = float64(int16(binary.LittleEndian.Uint16(bank[4+2*place:]))) / 256
	}
	return levels, true
}
