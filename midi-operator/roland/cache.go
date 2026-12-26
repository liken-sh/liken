package roland

// Cache follows one instrument. The caller serializes access, paces
// requests and starts over with New after losing the subscription or
// timing out on a reply.
type Cache struct {
	configured int
	deviceID   int
	pending    *request

	system [systemSize]byte
	loaded bool
	name   soundName
	parts  [16]partBlock
}

type partBlock struct {
	data   [partSize]byte
	loaded bool
	name   soundName
}

// New takes the displayed device ID (17–32), or zero to learn it
// from the Identity reply.
func New(deviceID int) *Cache {
	return &Cache{configured: deviceID}
}

// Next requests the first missing block. It returns nil while a reply
// is outstanding or when the instrument has supplied every block.
func (c *Cache) Next() []byte {
	if c.pending != nil {
		return nil
	}
	if c.deviceID == 0 {
		id := byte(0x7f)
		if c.configured != 0 {
			id = byte(c.configured - 1)
		}
		c.pending = &request{}
		return []byte{0xf0, 0x7e, id, 6, 1, 0xf7}
	}
	addr, size := c.missing()
	if size == 0 {
		return nil
	}
	return c.read(addr, size)
}

// ReplyPackets is the number of packets in the full reply to the
// current request. Allow for a gap between successive packets.
func (c *Cache) ReplyPackets() int {
	if c.pending == nil {
		return 0
	}
	if c.pending.size == allParts {
		return len(c.parts)
	}
	return 1
}

// Ready reports whether State has every block for this selection.
func (c *Cache) Ready() bool {
	_, size := c.missing()
	return c.deviceID != 0 && size == 0
}

func (c *Cache) missing() (address, int) {
	if c.system[0] == gm {
		return address{}, 0
	}
	if !c.loaded {
		return systemCommon, systemSize
	}
	if c.name == (soundName{}) {
		if c.system[0] == patch {
			return patchName, nameSize
		}
		return performanceName, nameSize
	}
	if c.system[0] == performanceMode {
		for _, p := range c.parts {
			if !p.loaded {
				return partAddress(0), allParts
			}
		}
		for i, p := range c.parts {
			if p.data[0] != 0 && p.name == (soundName{}) {
				return partName(i), nameSize
			}
		}
	}
	return address{}, 0
}

// Check requests the current mode and selection (part zero), or a
// single part (1–16) to confirm a change.
func (c *Cache) Check(part int) []byte {
	if c.deviceID == 0 || c.pending != nil || part < 0 || part > 16 {
		return nil
	}
	if part == 0 {
		return c.read(systemCommon, 6)
	}
	return c.read(partAddress(part-1), partSize)
}

func (c *Cache) read(addr address, size int) []byte {
	c.pending = &request{address: addr, size: size}
	return message(c.deviceID, rq1, addr, 0, 0, byte(size>>7), byte(size&127))
}

// apply overlays a panel edit or a whole block onto the same raw
// bytes. The last address digit is the offset within that block.
func (c *Cache) apply(addr address, data []byte) bool {
	offset := int(addr[3])
	addr[3] = 0
	if addr == systemCommon {
		return c.applySystem(offset, data)
	}
	if !c.loaded || c.system[0] == gm {
		return false
	}
	switch {
	case addr == patchName && c.system[0] == patch, addr == performanceName && c.system[0] == performanceMode:
		c.name.update(offset, data)
	case c.system[0] != performanceMode:
		return false
	case isPart(addr):
		i := int(addr[2] - 0x10)
		p := &c.parts[i]
		old := p.data
		copy(p.data[offset:], data)
		if [4]byte(old[2:6]) != [4]byte(p.data[2:6]) {
			p.name = soundName{}
			if c.pending != nil && c.pending.address == partName(i) {
				c.pending.stale = true
			}
		}
		p.loaded = p.loaded || len(data) == partSize
	case isPartName(addr):
		c.parts[addr[1]].name.update(offset, data)
	}
	return false
}

func (c *Cache) applySystem(offset int, data []byte) bool {
	old := c.system
	next := old
	copy(next[offset:], data)
	c.system = next
	modeChanged := next[0] != old[0]
	performanceChanged := next[0] == performanceMode && (modeChanged || next[1] != old[1])
	patchChanged := next[0] == patch && [4]byte(next[2:6]) != [4]byte(old[2:6])
	changed := c.loaded && performanceChanged
	if !c.loaded || modeChanged || performanceChanged || patchChanged {
		c.name = soundName{}
		c.parts = [16]partBlock{}
		if c.pending != nil && c.pending.address != systemCommon {
			c.pending.stale = true
		}
	}
	c.loaded = c.loaded || len(data) == systemSize
	return changed
}
