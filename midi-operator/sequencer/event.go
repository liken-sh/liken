package sequencer

import "encoding/binary"

// The types of the events that this package sends or hears.
const (
	eventController       = 10
	eventProgramChange    = 11
	eventStart            = 30
	eventContinue         = 31
	eventStop             = 32
	eventClock            = 36
	eventClientStart      = 60
	eventClientExit       = 61
	eventPortExit         = 64
	eventPortSubscribed   = 66
	eventPortUnsubscribed = 67
	eventSysEx            = 130

	lengthVariable = 1 << 2
	lengthMask     = 3 << 2
)

// eventSize is the size of struct snd_seq_event.
const eventSize = 28

// event is the part of struct snd_seq_event that this package uses. The
// kernel fills in the sending client itself.
type event struct {
	kind        uint8
	flags       uint8
	queue       uint8
	source      Address
	destination Address
	data        [12]byte
}

func (e event) append(buffer []byte) []byte {
	buffer = append(buffer, e.kind, e.flags, 0, e.queue)
	buffer = append(buffer, make([]byte, 8)...) // the time, which a direct event has no use for
	buffer = append(buffer, e.source.Client, e.source.Port, e.destination.Client, e.destination.Port)
	return append(buffer, e.data[:]...)
}

// decodeEvent reads one event from the start of buffer, which has at
// least eventSize bytes.
func decodeEvent(buffer []byte) event {
	return event{
		kind:        buffer[0],
		flags:       buffer[1],
		queue:       buffer[3],
		source:      Address{Client: buffer[12], Port: buffer[13]},
		destination: Address{Client: buffer[14], Port: buffer[15]},
		data:        [12]byte(buffer[16:eventSize]),
	}
}

// controlChange is a MIDI control change to one port, past every queue.
func controlChange(from, to Address, channel uint8, controller uint32, value int32) event {
	e := event{kind: eventController, queue: queueDirect, source: from, destination: to}
	e.data[0] = channel
	binary.NativeEndian.PutUint32(e.data[4:], controller)
	binary.NativeEndian.PutUint32(e.data[8:], uint32(value))
	return e
}

// shortMessage is a System Real-Time message, a Program Change, or a Control
// Change, as MIDI writes them, to one port and past every queue.
func shortMessage(from, to Address, message []byte) (event, bool) {
	e := event{queue: queueDirect, source: from, destination: to}
	if len(message) == 2 && message[0]&0xf0 == 0xc0 && message[1] < 0x80 {
		e.kind, e.data[0] = eventProgramChange, message[0]&0x0f
		binary.NativeEndian.PutUint32(e.data[8:], uint32(message[1]))
		return e, true
	}
	if len(message) == 3 && message[0]&0xf0 == 0xb0 && message[1] < 0x80 && message[2] < 0x80 {
		return controlChange(from, to, message[0]&0x0f, uint32(message[1]), int32(message[2])), true
	}
	for kind, status := range realTime {
		if len(message) == 1 && message[0] == status[0] {
			e.kind = kind
			return e, true
		}
	}
	return event{}, false
}

// realTime has the byte of each message that a clock is made of.
var realTime = map[uint8][]byte{
	eventClock: {0xf8}, eventStart: {0xfa}, eventContinue: {0xfb}, eventStop: {0xfc},
}

// connection reads the two ports of a subscribed or unsubscribed event.
func (e event) connection() Connection {
	return Connection{
		From: Address{Client: e.data[0], Port: e.data[1]},
		To:   Address{Client: e.data[2], Port: e.data[3]},
	}
}

func (e event) isAnnouncement() bool {
	return e.kind >= eventClientStart && e.kind <= eventPortUnsubscribed
}

// eventFilter has one bit for each event type, set for the
// announcements, System Exclusive messages, and the messages of a clock.
func eventFilter() [32]byte {
	var filter [32]byte
	for kind := eventClientStart; kind <= eventPortUnsubscribed; kind++ {
		filter[kind/8] |= 1 << (kind % 8)
	}
	filter[eventSysEx/8] |= 1 << (eventSysEx % 8)
	for kind := range realTime {
		filter[kind/8] |= 1 << (kind % 8)
	}
	return filter
}
