package roland

import "bytes"

// Addresses and sizes use four seven-bit digits. For the JV-2080
// memory map and checksums see the Owner's Manual, pp. 187–194.
type address [4]byte

var (
	systemCommon    = address{}
	patchName       = address{3}
	performanceName = address{1}
)

func partAddress(index int) address { return address{1, 0, 0x10 + byte(index)} }
func partName(index int) address    { return address{2, byte(index)} }

const (
	rq1        = 0x11
	dt1        = 0x12
	systemSize = 98
	partSize   = 26
	nameSize   = 12
	// The part blocks start 128 bytes apart. A single request spans
	// the gaps, but the reply is 16 packets of 26 data bytes each.
	allParts = 15*128 + partSize
)

func message(deviceID int, command byte, addr address, data ...byte) []byte {
	msg := []byte{0xf0, 0x41, byte(deviceID - 1), 0x6a, command}
	msg = append(msg, addr[:]...)
	msg = append(msg, data...)
	return append(msg, checksum(msg[5:]), 0xf7)
}

func checksum(data []byte) byte {
	var sum byte
	for _, b := range data {
		sum -= b
	}
	return sum & 0x7f
}

type request struct {
	address  address
	size     int
	received uint16
	stale    bool
}

func (r *request) matches(addr address, size int) bool {
	if r.size != allParts {
		return r.address == addr && r.size == size
	}
	return size == partSize && addr[3] == 0 && isPart(addr)
}

func isPart(addr address) bool {
	return addr[0] == 1 && addr[1] == 0 && addr[2] >= 0x10 && addr[2] <= 0x1f
}

// Update describes one complete SysEx packet. Heard includes valid edits
// outside the cache. Complete ends the current request. A Performance
// change needs extra time for the instrument to load the new parts.
type Update struct {
	Heard              bool
	Complete           bool
	Unsupported        bool
	PerformanceChanged bool
}

// Receive accepts one entire message, including F0 and F7. A reply to
// another reader can fill the same cache as our own reply.
func (c *Cache) Receive(msg []byte) Update {
	if len(msg) < 6 || msg[0] != 0xf0 || msg[len(msg)-1] != 0xf7 {
		return Update{}
	}
	for _, b := range msg[1 : len(msg)-1] {
		if b > 127 {
			return Update{}
		}
	}
	if c.deviceID == 0 {
		return c.identity(msg)
	}
	if len(msg) < 12 || msg[1] != 0x41 || int(msg[2])+1 != c.deviceID ||
		msg[3] != 0x6a || msg[4] != dt1 || checksum(msg[5:len(msg)-1]) != 0 {
		return Update{}
	}
	addr := address(msg[5:9])
	data := msg[9 : len(msg)-2]
	if !validParameters(addr, data) {
		return Update{}
	}
	update := Update{Heard: true}
	if r := c.pending; r != nil && r.matches(addr, len(data)) {
		if r.size == allParts {
			r.received |= 1 << (addr[2] - 0x10)
		}
		if r.size != allParts || r.received == 0xffff {
			update.Complete = true
			c.pending = nil
		}
		// A dial turned while the previous selection was in flight.
		// Drain that reply before requesting the new sound.
		if r.stale {
			return update
		}
	}
	update.PerformanceChanged = c.apply(addr, data)
	return update
}

// Check the fields we use before a matching packet can complete a
// request. A one-byte edit and a full dump obey the same limits.
func validParameters(addr address, data []byte) bool {
	offset := int(addr[3])
	addr[3] = 0
	atMost := func(index int, limit byte) bool {
		i := index - offset
		return i < 0 || i >= len(data) || data[i] <= limit
	}
	switch {
	case addr == systemCommon:
		return offset+len(data) <= systemSize && atMost(0, gm) &&
			atMost(4, 15) && atMost(5, 15) &&
			atMost(8, 1) && atMost(9, 1) && atMost(10, 1) && atMost(12, 1) &&
			atMost(0x1c, 16) && atMost(0x1d, 15) && atMost(0x60, 15) && atMost(0x61, 15)
	case isPart(addr):
		return offset+len(data) <= partSize && atMost(0, 1) && atMost(1, 15) &&
			atMost(4, 15) && atMost(5, 15) && atMost(10, byte(len(outputs)-1))
	case addr == patchName, addr == performanceName, isPartName(addr):
		for i, b := range data {
			if offset+i < nameSize && (b < 32 || b > 125) {
				return false
			}
		}
	}
	return true
}

func isPartName(addr address) bool {
	return addr[0] == 2 && addr[1] < 16 && addr[2] == 0
}

// The family 6A is shared with other models. Only member 03 is a
// JV-2080. Manufacturers may have either one or three ID bytes.
func (c *Cache) identity(msg []byte) Update {
	id := int(msg[2]) + 1
	if c.pending == nil || msg[1] != 0x7e || msg[3] != 6 || msg[4] != 2 ||
		(c.configured != 0 && id != c.configured) {
		return Update{}
	}
	if (msg[5] == 0 && len(msg) != 17) || (msg[5] != 0 && len(msg) != 15) {
		return Update{}
	}
	c.pending = nil
	if !bytes.Equal(msg[5:10], []byte{0x41, 0x6a, 0, 3, 0}) || id < 17 || id > 32 {
		return Update{Heard: true, Complete: true, Unsupported: true}
	}
	c.deviceID = id
	return Update{Heard: true, Complete: true}
}
