package sequencer

import (
	"cmp"
	"context"
	"errors"
	"fmt"
	"io"
)

const (
	channels = 16

	controllerSustain     = 64
	controllerAllNotesOff = 123
)

// Silence sends "sustain off" and "all notes off" on every channel of a
// destination, which also ends the notes of anyone else who plays it.
//
// A hardware port sends nothing until a subscription opens its raw MIDI,
// so Silence subscribes this client's port, sends, and unsubscribes.
// This is what the kernel does with the events:
//
//   - They go past the queues (SNDRV_SEQ_QUEUE_DIRECT), so write hands
//     each one to the port before it returns, and none waits in this
//     client's output pool (snd_seq_client_enqueue_event). There's no
//     pool to size or to drain.
//   - A hardware port puts them in its raw MIDI buffer, 4096 bytes unless
//     a module parameter says otherwise. These 32 messages are at most 96
//     bytes, about 30 ms on a DIN cable. If another source has filled the
//     buffer, the kernel drops a message and tells only its log
//     (dump_midi in seq_midi.c).
//   - The end of the port's last subscription waits until the buffer is
//     empty, for up to 10 seconds, and then for the driver
//     (snd_rawmidi_drain_output in sound/core/rawmidi.c). When another
//     source stays subscribed, nothing waits, but the port stays open
//     and the bytes still go out.
//
// The kernel can't tell whether the instrument heard them. ctx counts
// only before the start, because stopping halfway would leave the port
// open.
func (s *Sequencer) Silence(ctx context.Context, destination Address) error {
	s.silencing.Lock()
	defer s.silencing.Unlock()
	if err := ctx.Err(); err != nil {
		return fmt.Errorf("silencing MIDI port %s: %w", destination, err)
	}
	if err := s.subscribe(s.own, destination); err != nil {
		return fmt.Errorf("opening MIDI port %s to silence it: %w", destination, err)
	}
	sent := s.send(silence(s.own, destination))
	released := s.unsubscribe(s.own, destination)
	if err := errors.Join(sent, released); err != nil {
		return fmt.Errorf("silencing MIDI port %s: %w", destination, err)
	}
	return nil
}

// silence turns the sustain pedal off first, because an instrument keeps
// a note that ends while the pedal is down.
func silence(from, to Address) []byte {
	var events []byte
	for channel := range uint8(channels) {
		events = controlChange(from, to, channel, controllerSustain, 0).append(events)
		events = controlChange(from, to, channel, controllerAllNotesOff, 0).append(events)
	}
	return events
}

// send writes every event and returns the first error. The kernel stops
// at an event that fails and returns the size of those before it, so the
// next write gets the reason. One failure doesn't stop the rest, because
// it can be further on: Midi Through returns what the ports behind it
// answered, after it has passed the event on.
func (s *Sequencer) send(events []byte) error {
	var first error
	for len(events) > 0 {
		n, err := s.device.write(events)
		if err == nil && n == 0 {
			return io.ErrShortWrite
		}
		if err != nil {
			first = cmp.Or(first, deliverError(err))
			n = eventSize
		}
		events = events[n:]
	}
	return first
}
