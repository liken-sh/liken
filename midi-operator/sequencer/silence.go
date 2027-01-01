package sequencer

import (
	"cmp"
	"context"
	"errors"
	"fmt"
	"io"
	"slices"
)

const (
	channels = 16

	controllerSustain     = 64
	controllerAllNotesOff = 123
)

// Silence sends "sustain off" and "all notes off" on the given channels of
// a destination, from 1 to 16, or on all of them when none is given. It
// also ends the notes of anyone else who plays on these channels.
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
func (s *Sequencer) Silence(ctx context.Context, destination Address, of ...int) error {
	if err := s.deliver(ctx, destination, silence(s.own, destination, of)); err != nil {
		return fmt.Errorf("silencing MIDI port %s: %w", destination, err)
	}
	return nil
}

// Send sends one System Real-Time message, Program Change, or Control Change
// to a destination. It opens and closes the port as Silence does.
func (s *Sequencer) Send(ctx context.Context, destination Address, message []byte) error {
	e, known := shortMessage(s.own, destination, message)
	if !known {
		return fmt.Errorf("sending %x to MIDI port %s: want a System Real-Time message, a Program Change, or a Control Change", message, destination)
	}
	if err := s.deliver(ctx, destination, e.append(nil)); err != nil {
		return fmt.Errorf("sending %x to MIDI port %s: %w", message, destination, err)
	}
	return nil
}

// deliver sends events to a port that nothing else may have opened.
func (s *Sequencer) deliver(ctx context.Context, destination Address, events []byte) error {
	s.silencing.Lock()
	defer s.silencing.Unlock()
	if err := ctx.Err(); err != nil {
		return err
	}
	if err := s.subscribe(s.own, destination); err != nil {
		return fmt.Errorf("opening it: %w", err)
	}
	sent := s.send(events)
	return errors.Join(sent, s.unsubscribe(s.own, destination))
}

// silence turns the sustain pedal off first, because an instrument keeps
// a note that ends while the pedal is down.
func silence(from, to Address, of []int) []byte {
	var events []byte
	for channel := range uint8(channels) {
		if len(of) > 0 && !slices.Contains(of, int(channel)+1) {
			continue
		}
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
