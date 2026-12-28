package behringer

// The part of Open Sound Control 1.0 that the X Air protocol uses. A
// packet is one message: an address, a type tag string, and the
// arguments. Each string ends with a zero byte and is padded with zeros
// to a multiple of four bytes, and each number is big-endian.
// https://opensoundcontrol.stanford.edu/spec-1_0.html

import (
	"bytes"
	"encoding/binary"
	"fmt"
	"math"
	"strings"
)

// encode returns the packet of a query: its address and an empty type
// tag string. The mixer changes a setting when a message has an
// argument, and answers with the setting's value when it has none. So
// encode takes no arguments. The only packets of this package that have an
// argument are the constant levelRequest and those of muteMessage.
func encode(q query) []byte {
	return append(padded(string(q)), padded(",")...)
}

// padded returns text with its terminating zero and the padding.
func padded(text string) []byte {
	return append([]byte(text), make([]byte, 4-len(text)%4)...)
}

// message is a packet from the mixer. An argument is a string, an
// int32, a float32, or a []byte.
type message struct {
	address   string
	arguments []any
}

// decode parses one packet. When the address is readable and the
// arguments are not, it returns the message with the address and the
// error, so the caller can report which value it lost.
func decode(packet []byte) (message, error) {
	address, rest, err := text(packet)
	if err != nil {
		return message{}, fmt.Errorf("reading the address: %w", err)
	}
	m := message{address: address}
	tags, rest, err := text(rest)
	if err != nil {
		return m, fmt.Errorf("reading the type tags: %w", err)
	}
	if tags == "" || tags[0] != ',' {
		return m, fmt.Errorf("the type tags are %q, want a string that starts with a comma", tags)
	}
	for _, tag := range tags[1:] {
		var argument any
		switch tag {
		case 's':
			argument, rest, err = text(rest)
		case 'i', 'f':
			argument, rest, err = number(tag, rest)
		case 'b':
			argument, rest, err = blob(rest)
		default:
			err = fmt.Errorf("the type tag %q is not one of s, i, f, b", tag)
		}
		if err != nil {
			return message{address: address}, fmt.Errorf("reading argument %d of %q: %w", len(m.arguments)+1, tags, err)
		}
		m.arguments = append(m.arguments, argument)
	}
	return m, nil
}

// text returns the string at the start of data, and the data after its
// padding. Some senders leave out the padding of the last string of a
// packet, so a packet can end early there.
func text(data []byte) (string, []byte, error) {
	end := bytes.IndexByte(data, 0)
	if end < 0 {
		return "", nil, fmt.Errorf("%d bytes with no terminating zero", len(data))
	}
	next := min(end+4-end%4, len(data))
	// The mixer can hold a name in another encoding. JSON has only valid
	// UTF-8, so the API server would return other bytes than the driver
	// read, and the operator would see a change at each pass.
	return strings.ToValidUTF8(string(data[:end]), "\uFFFD"), data[next:], nil
}

func number(tag rune, data []byte) (any, []byte, error) {
	if len(data) < 4 {
		return nil, nil, fmt.Errorf("%d bytes left, want 4", len(data))
	}
	bits := binary.BigEndian.Uint32(data)
	if tag == 'f' {
		return math.Float32frombits(bits), data[4:], nil
	}
	return int32(bits), data[4:], nil
}

func blob(data []byte) (any, []byte, error) {
	if len(data) < 4 {
		return nil, nil, fmt.Errorf("%d bytes left, want 4 for the size", len(data))
	}
	size, data := uint64(binary.BigEndian.Uint32(data)), data[4:]
	if size > uint64(len(data)) {
		return nil, nil, fmt.Errorf("the size is %d bytes and %d are left", size, len(data))
	}
	next := min((size+3)/4*4, uint64(len(data)))
	return data[:size], data[next:], nil
}
