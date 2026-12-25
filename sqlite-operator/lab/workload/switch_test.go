package main

import (
	"encoding/binary"
	"testing"
)

func frame(port uint16) []byte {
	b := make([]byte, 54)
	b[12] = 8
	b[14] = 0x45
	b[23] = 6
	binary.BigEndian.PutUint16(b[36:], port)
	return b
}
func tunnel(inner []byte) []byte {
	b := frame(8472)
	b[23] = 17
	return append(b[:50], inner...)
}
func TestPartition(t *testing.T) {
	for _, tc := range []struct {
		name, mode string
		packet     []byte
		src, dst   int
		drop       bool
	}{
		{"peer", "peers", tunnel(frame(8443)), 2, 4, true},
		{"peer reverse", "peers", frame(8443), 4, 2, true},
		{"same side", "peers", frame(8443), 2, 1, false},
		{"api survives", "peers", frame(6443), 4, 1, false},
		{"api down", "api", frame(6443), 4, 1, true},
		{"peer survives", "api", tunnel(frame(8443)), 4, 1, false},
		{"short", "api", []byte{1}, 4, 1, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			rule := link{Mode: tc.mode, Left: []int{1, 2}, Right: []int{3, 4, 5}}
			if rule.drop(tc.src, tc.dst, tc.packet) != tc.drop {
				t.Fatal("wrong side of partition")
			}
		})
	}
}
