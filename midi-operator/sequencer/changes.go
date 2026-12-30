package sequencer

import (
	"encoding/binary"
	"errors"
	"os"

	"golang.org/x/sys/unix"
)

// Changes receives a value after a client, a port, or a connection came,
// went, or changed. Several changes can arrive as one value, and it
// doesn't say what changed, so the receiver lists again. All callers
// share one channel, so only one goroutine should receive from it.
//
// The channel closes when the router can no longer be read, or after
// Close. Err then says why.
func (s *Sequencer) Changes() <-chan struct{} { return s.changes }

// Err returns the error that ended Changes. It's nil while the channel
// is open, and after Close.
func (s *Sequencer) Err() error {
	select {
	case <-s.stopped:
		return s.failure
	default:
		return nil
	}
}

func (s *Sequencer) listen() {
	// Err must know the reason by the time that Changes closes.
	defer close(s.changes)
	defer close(s.messages)
	defer close(s.ticks)
	defer close(s.stopped)
	// A read must fit an entire event or the kernel puts it back.
	// SNDRV_SEQ_MAX_EVENTS bounds the number of 28-byte cells in the FIFO.
	buffer := make([]byte, 2000*eventSize)
	partial := make(map[Address][]byte)
	bars := make(map[Address][]byte)
	for {
		n, err := s.device.read(buffer)
		switch {
		case errors.Is(err, unix.ENOSPC):
			// The kernel ran out of room for events and dropped some. It
			// empties the queue and reports this once (snd_seq_read), and
			// then goes on.
			s.lost(partial)
			clear(bars)
		case err != nil:
			if !errors.Is(err, os.ErrClosed) {
				s.failure = err
			}
			return
		default:
			s.receive(buffer[:n], partial, bars)
		}
	}
}

func (s *Sequencer) changed() {
	select {
	case s.changes <- struct{}{}:
	default:
	}
}

// lost signals a gap on both streams. Even an announcement can have
// gone missing, so the caller needs to list the ports again.
func (s *Sequencer) lost(partial map[Address][]byte) {
	clear(partial)
	s.publish(Message{})
	s.changed()
}

// receive visits every event. An announcement and a reply can arrive
// in either order in the same read.
//
// partial has the SysEx messages that aren't complete yet, and bars the
// ones of the clocks.
func (s *Sequencer) receive(events []byte, partial, bars map[Address][]byte) {
	for len(events) >= eventSize {
		e := decodeEvent(events)
		events = events[eventSize:]
		if e.flags&lengthMask == lengthVariable {
			// snd_seq_read pads each payload to a whole number of events.
			size := int(binary.NativeEndian.Uint32(e.data[:]))
			padded := (size + eventSize - 1) / eventSize * eventSize
			if padded > len(events) {
				s.lost(partial)
				return
			}
			if e.kind == eventSysEx && e.destination == s.sysex {
				s.fragment(partial, e.source, events[:size])
			}
			if e.kind == eventSysEx && e.destination == s.clock {
				s.barFragment(bars, e.source, events[:size])
			}
			events = events[padded:]
			continue
		}
		if status, ticks := realTime[e.kind]; ticks && e.destination == s.clock {
			s.tick(e.source, status)
			continue
		}
		if !e.isAnnouncement() {
			continue
		}
		switch e.kind {
		case eventClientExit:
			for from := range partial {
				if from.Client == e.data[0] {
					delete(partial, from)
				}
			}
		case eventPortExit:
			delete(partial, Address{e.data[0], e.data[1]})
		case eventPortSubscribed, eventPortUnsubscribed:
			c := e.connection()
			if c.To == s.sysex && e.kind == eventPortUnsubscribed {
				delete(partial, c.From)
			}
			// Neither Silence nor a SysEx subscription should wake its caller.
			if c.From.Client == s.own.Client || c.To.Client == s.own.Client {
				continue
			}
		}
		s.changed()
	}
}
