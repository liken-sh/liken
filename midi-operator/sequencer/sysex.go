package sequencer

import (
	"encoding/binary"
	"fmt"
	"io"
)

// SysExPort is the private port for System Exclusive messages. Connect
// the instrument's source to it and it to the instrument's destination
// before sending the first request. Disconnect both when done.
func (s *Sequencer) SysExPort() Address { return s.sysex }

// SendSysEx writes one complete message, including F0 and F7, directly
// to one port. Only the instrument's reply can confirm delivery.
func (s *Sequencer) SendSysEx(to Address, data []byte) error {
	if len(data) < 2 || len(data) > maxSysEx || data[0] != 0xf0 || data[len(data)-1] != 0xf7 {
		return fmt.Errorf("sending SysEx to MIDI port %s: want one message from F0 to F7 of at most %d bytes", to, maxSysEx)
	}
	for i, b := range data[1 : len(data)-1] {
		if b >= 0x80 {
			return fmt.Errorf("sending SysEx to MIDI port %s: byte %d is %#x, want a 7-bit value", to, i+1, b)
		}
	}
	// A replacement at this address loses our subscription. It can be
	// open for another player before the caller learns of the change.
	if !s.subscribed(s.sysex, to) {
		return fmt.Errorf("sending SysEx to MIDI port %s: %w", to, ErrPortGone)
	}
	e := event{kind: eventSysEx, flags: lengthVariable, queue: queueDirect, source: s.sysex, destination: to}
	// snd_seq_write takes the exact length in snd_seq_ev_ext and the
	// bytes immediately after the header. The kernel sets the pointer.
	binary.NativeEndian.PutUint32(e.data[:], uint32(len(data)))
	packet := append(e.append(make([]byte, 0, eventSize+len(data))), data...)
	n, err := s.device.write(packet)
	if err == nil && n != len(packet) {
		err = io.ErrShortWrite
	}
	if err != nil {
		return fmt.Errorf("sending SysEx to MIDI port %s: %w", to, deliverError(err))
	}
	return nil
}

// Message is a complete System Exclusive message, including F0 and F7.
// A nil Data means messages were lost. Read every instrument again.
type Message struct {
	From Address
	Data []byte
}

// Messages delivers replies and unsolicited messages in arrival order.
// It closes with Changes and shares its Err.
func (s *Sequencer) Messages() <-chan Message { return s.messages }

// Only listen writes here. Reserve the last slot for a loss report,
// so a slow reader never stalls the announcements. A full channel
// already ends with such a report.
func (s *Sequencer) publish(m Message) {
	if len(s.messages) >= cap(s.messages)-1 {
		m = Message{}
	}
	select {
	case s.messages <- m:
	default:
	}
}

// Bound both an unfinished message and the number of sources holding
// one. Even a large reply with every part fits in a few kilobytes.
const (
	maxSysEx   = 64 << 10
	maxSources = 64
)

// fragment joins the events that the kernel splits at the size of
// its MIDI parser's buffer. Each cable has its own stream.
func (s *Sequencer) fragment(partial map[Address][]byte, from Address, data []byte) {
	message := partial[from]
	delete(partial, from)
	for _, b := range data {
		switch {
		case b == 0xf0:
			if message != nil {
				s.publish(Message{})
			}
			message = []byte{b}
		case message == nil || b >= 0xf8:
			// Ignore a tail from before we subscribed, and real-time bytes.
			continue
		case len(message) == maxSysEx || b >= 0x80 && b != 0xf7:
			s.publish(Message{})
			message = nil
		case b == 0xf7:
			s.publish(Message{From: from, Data: append(message, b)})
			message = nil
		default:
			message = append(message, b)
		}
	}
	if message != nil {
		if len(partial) >= maxSources {
			s.publish(Message{})
			return
		}
		partial[from] = message
	}
}
