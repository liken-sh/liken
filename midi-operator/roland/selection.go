package roland

import (
	"cmp"
	"fmt"
	"slices"
	"strconv"
	"strings"
)

// Select returns a mode change if needed, then the DT1 for the choice.
// A part (1–16) selects a sound within Performance mode. Part zero
// selects the Performance or the Patch itself. An empty result means
// the instrument already has that sound. No write updates the cache.
func (c *Cache) Select(mode string, part int, group string, number int) ([][]byte, error) {
	if mode != "Patch" && mode != "Performance" {
		return nil, fmt.Errorf("cannot select a sound in mode %q, choose Patch or Performance", mode)
	}
	if part < 0 || part > 16 || (part != 0 && mode != "Performance") {
		return nil, fmt.Errorf("invalid part %d, use 1–16 in Performance mode or omit the part", part)
	}
	addr, data, err := selectionData(mode, part, group, number)
	if err != nil {
		return nil, err
	}
	if c.Matches(mode, part, group, number) {
		return nil, nil
	}
	// A cable with no return path gets the configured ID or the
	// factory default and an explicit mode before every selection.
	id := cmp.Or(c.deviceID, c.configured, 17)
	var writes [][]byte
	if !c.loaded || modes[c.system[0]] != mode {
		var value byte = performanceMode
		if mode == "Patch" {
			value = patch
		}
		writes = append(writes, message(id, dt1, systemCommon, value))
	}
	return append(writes, message(id, dt1, addr, data...)), nil
}

func selectionData(mode string, part int, group string, number int) (address, []byte, error) {
	id := slices.Index(groups[:], group)
	if mode == "Performance" && part == 0 {
		if id < 1 || id > 4 || number < 1 || number > 32 {
			return address{}, nil, fmt.Errorf("invalid Performance %q number %d, choose 1–32 in USER, CARD, PR-A or PR-B", group, number)
		}
		return address{0, 0, 0, 1}, []byte{byte((id-1)*32 + number - 1)}, nil
	}

	// SysEx identifies an expansion by board number, independent of
	// which slot holds it. Board sounds can use both banks.
	kind, limit := 0, 128
	if part == 10 {
		limit = 2
	}
	if id < 1 {
		board, err := strconv.Atoi(strings.TrimPrefix(group, "SR-JV80-"))
		if err != nil || board < 1 || board > 127 || group != fmt.Sprintf("SR-JV80-%02d", board) {
			return address{}, nil, fmt.Errorf("unknown patch group %q, choose USER, CARD, PR-A, PR-B, PR-C, GM, PR-E or an SR-JV80 board", group)
		}
		kind, id, limit = 2, board, 255
	}
	if number < 1 || number > limit {
		return address{}, nil, fmt.Errorf("invalid sound number %d for %q, choose 1–%d", number, group, limit)
	}
	addr := systemCommon
	if part != 0 {
		addr = partAddress(part - 1)
	}
	addr[3] = 2
	index := number - 1
	return addr, []byte{byte(kind), byte(id), byte(index >> 4), byte(index & 15)}, nil
}

// Matches includes parts whose receive switch is off. They have a
// patch and can be selected even though State leaves them out.
func (c *Cache) Matches(mode string, part int, group string, number int) bool {
	if !c.loaded || modes[c.system[0]] != mode || part < 0 || part > 16 {
		return false
	}
	if part == 0 {
		s := c.State().Selection
		return s != nil && s.Group == group && s.Number == number
	}
	p := c.parts[part-1]
	if !p.loaded {
		return false
	}
	s := patchSound(p.data[2:6], p.name)
	return s.Group == group && s.Number == number
}
