package main

// The MQTT 3.1.1 packets the operator sends to an external broker:
// CONNECT, then PINGREQ for as long as the connection stays open. The
// operator subscribes to nothing and publishes nothing, so it needs no
// more of the protocol. The section numbers are those of the OASIS
// MQTT 3.1.1 standard.

import (
	"bufio"
	"encoding/binary"
	"errors"
	"fmt"
	"io"
)

// The control packet types of section 2.2.1, in the high nibble of the
// first byte.
const (
	packetConnect  = 1
	packetConnack  = 2
	packetPingreq  = 12
	packetPingresp = 13
)

// connectPacket encodes CONNECT (section 3.1) with a clean session and
// the keep alive in seconds. An empty username sends none, and a
// password is sent only with a username, as section 3.1.2.9 requires.
func connectPacket(clientID, username, password string, keepAliveSeconds uint16) []byte {
	var flags byte = 0x02 // clean session
	payload := mqttString(clientID)
	if username != "" {
		flags |= 0x80
		payload = append(payload, mqttString(username)...)
		if password != "" {
			flags |= 0x40
			payload = append(payload, mqttString(password)...)
		}
	}
	variable := append(mqttString("MQTT"), 4, flags, byte(keepAliveSeconds>>8), byte(keepAliveSeconds))
	body := append(variable, payload...)
	return append(append([]byte{packetConnect << 4}, remainingLength(len(body))...), body...)
}

// pingPacket is PINGREQ (section 3.12).
var pingPacket = []byte{packetPingreq << 4, 0}

func mqttString(text string) []byte {
	out := binary.BigEndian.AppendUint16(nil, uint16(len(text)))
	return append(out, text...)
}

// remainingLength encodes a length as section 2.2.3 describes: seven
// bits in each byte, with the high bit set when another byte follows.
func remainingLength(length int) []byte {
	var out []byte
	for {
		digit := byte(length % 128)
		length /= 128
		if length > 0 {
			digit |= 0x80
		}
		out = append(out, digit)
		if length == 0 {
			return out
		}
	}
}

// packet is one control packet the operator read.
type packet struct {
	kind byte
	body []byte
}

// readPacket reads one control packet. A remaining length of more than
// four bytes breaks section 2.2.3, and the operator expects no packet
// larger than a CONNACK, so it refuses a body over 64 KiB.
func readPacket(reader *bufio.Reader) (packet, error) {
	first, err := reader.ReadByte()
	if err != nil {
		return packet{}, err
	}
	length, multiplier := 0, 1
	for i := 0; ; i++ {
		if i == 4 {
			return packet{}, errors.New("the broker sent a remaining length of more than four bytes")
		}
		digit, err := reader.ReadByte()
		if err != nil {
			return packet{}, err
		}
		length += int(digit&0x7f) * multiplier
		multiplier *= 128
		if digit&0x80 == 0 {
			break
		}
	}
	if length > 64<<10 {
		return packet{}, fmt.Errorf("the broker sent a packet of %d bytes, and the operator reads at most 65536", length)
	}
	body := make([]byte, length)
	if _, err := io.ReadFull(reader, body); err != nil {
		return packet{}, err
	}
	return packet{kind: first >> 4, body: body}, nil
}

// connackCodes are the meanings of CONNACK's return codes (section
// 3.2.2.3).
var connackCodes = map[byte]string{
	1: "the broker does not accept protocol level 4 (MQTT 3.1.1)",
	2: "the broker refused the client identifier",
	3: "the broker reports that the MQTT service is unavailable",
	4: "the broker refused the username or the password",
	5: "the broker does not authorize this client",
}

// connackRefusal reads a CONNACK and answers nil when the broker
// accepted the connection.
func connackRefusal(p packet) error {
	if p.kind != packetConnack || len(p.body) != 2 {
		return fmt.Errorf("the broker answered CONNECT with packet type %d of %d bytes, not a CONNACK", p.kind, len(p.body))
	}
	code := p.body[1]
	if code == 0 {
		return nil
	}
	if meaning, known := connackCodes[code]; known {
		return fmt.Errorf("%s (CONNACK return code %d)", meaning, code)
	}
	return fmt.Errorf("the broker refused the connection with CONNACK return code %d", code)
}
