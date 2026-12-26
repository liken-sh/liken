package sequencer

import (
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
	defer close(s.stopped)
	buffer := make([]byte, 64*eventSize)
	for {
		n, err := s.device.read(buffer)
		switch {
		case errors.Is(err, unix.ENOSPC):
			// The kernel ran out of room for events and dropped some. It
			// empties the queue and reports this once (snd_seq_read), and
			// then goes on.
			s.changed()
		case err != nil:
			if !errors.Is(err, os.ErrClosed) {
				s.failure = err
			}
			return
		case s.announced(buffer[:n]):
			s.changed()
		}
	}
}

func (s *Sequencer) changed() {
	select {
	case s.changes <- struct{}{}:
	default:
	}
}

// announced reports whether events has an announcement about others.
// Silence connects this client's own port for a moment. If that counted,
// a caller that silences after a change would wake itself again.
func (s *Sequencer) announced(events []byte) bool {
	for ; len(events) >= eventSize; events = events[eventSize:] {
		e := decodeEvent(events)
		if !e.isAnnouncement() {
			continue
		}
		if e.kind == eventPortSubscribed || e.kind == eventPortUnsubscribed {
			c := e.connection()
			if c.From.Client == s.own.Client || c.To.Client == s.own.Client {
				continue
			}
		}
		return true
	}
	return false
}
