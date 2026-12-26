package roland

import (
	"encoding/hex"
	"fmt"
	"testing"
)

func TestIdentityRequiresTheChosenDeviceAndModel(t *testing.T) {
	r := replies(t)
	c := New(32)
	expect(t, hex.EncodeToString(c.Next()), "f07e1f0601f7")
	expect(t, c.Receive(r["identity"]), Update{})
	r["identity"][2] = 0x1f
	expect(t, c.Receive(r["identity"]), Update{Heard: true, Complete: true})
	expect(t, c.State().DeviceID, 32)
	expect(t, hex.EncodeToString(c.Next()), "f0411f6a1100000000000000621ef7")
	expect(t, c.Receive(r["system"]), Update{})
}

func TestOtherInstruments(t *testing.T) {
	for _, msg := range []string{
		"f07e100602416a00020000000000f7",
		"f07e100602436a00030000000000f7",
		"f07e1006020001026a00030000000000f7",
	} {
		t.Run(msg, func(t *testing.T) {
			c := New(0)
			c.Next()
			expect(t, c.Receive(packet(t, msg)), Update{Heard: true, Complete: true, Unsupported: true})
			expect(t, c.State(), State{})
		})
	}
}

func TestOnlyCompleteRepliesAdvanceTheRead(t *testing.T) {
	r := replies(t)
	c := identified(t, r)
	expect(t, c.Receive(r["selection"]), Update{Heard: true})
	expect(t, c.Receive(r["patch"]), Update{Heard: true})
	expect(t, c.Next(), nil)
	expect(t, c.Check(0), nil)
	expect(t, c.Receive(r["system"]), Update{Heard: true, Complete: true})
	expect(t, hex.EncodeToString(c.Next()), "f041106a11030000000000000c71f7")
}

func TestBadPacketsAreIgnored(t *testing.T) {
	for _, msg := range []string{
		"", "f0f7", "f041106a1200000000017f", "f041106a12000000000100f7",
		"0041106a1200000000017ff7", "f041106a1200000000817ff7",
		"f041106b1200000000017ff7", "f041106a1100000000000000067af7",
		"f07e100602416a000300000000f7", "f07e100602416a00030000000000f7",
	} {
		t.Run(msg, func(t *testing.T) {
			c := identified(t, replies(t))
			expect(t, c.Receive(packet(t, msg)), Update{})
			expect(t, c.State(), State{DeviceID: 17})
		})
	}
}

func TestTruncatedIdentityDoesNotClaimTheCable(t *testing.T) {
	c := New(0)
	c.Next()
	expect(t, c.Receive(packet(t, "f07e100602416a000300000000f7")), Update{})
	expect(t, c.Ready(), false)
	expect(t, c.Receive(replies(t)["identity"]), Update{Heard: true, Complete: true})
}

func TestBadParameterValuesCannotReplaceTheReading(t *testing.T) {
	for _, tc := range []struct {
		name, address string
		data          []byte
	}{
		{"mode", "00000000", []byte{3}},
		{"channel", "0000001d", []byte{16}},
		{"part channel", "01001001", []byte{16}},
		{"part output", "0100100a", []byte{5}},
		{"name", "02000001", []byte{10}},
		{"part number", "01001004", []byte{16, 0}},
		{"end of System Common", "00000061", []byte{1, 1}},
		{"end of a part", "01001019", []byte{1, 1}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			c := performance(t, replies(t))
			before := c.State()
			expect(t, c.Receive(edit(tc.address, tc.data...)), Update{})
			expect(t, c.State(), before)
			expect(t, c.Next(), nil)
		})
	}
}

func TestInvalidNameDoesNotCompleteARequest(t *testing.T) {
	r := replies(t)
	c := identified(t, r)
	c.Receive(r["system"])
	c.Next()
	expect(t, c.Receive(edit("03000000", make([]byte, 12)...)), Update{})
	expect(t, c.Next(), nil)
	expect(t, c.Receive(r["patch"]), Update{Heard: true, Complete: true})
	expect(t, c.Ready(), true)
}

func TestWholeCommonBlocksAndPartialEdits(t *testing.T) {
	r := replies(t)
	c := identified(t, r)
	c.Receive(r["system"])
	expect(t, c.Receive(r["patchCommon"]), Update{Heard: true})
	expect(t, c.State().Selection.Name, "Warm Piano")
	expect(t, c.Receive(r["patchEdit"]), Update{Heard: true})
	expect(t, c.State().Selection.Name, "Warm Piano")
	c.Receive(systemInPerformance(r))
	expect(t, c.Receive(r["performanceCommon"]), Update{Heard: true})
	expect(t, c.State().Selection.Name, "Harbor Set")
}

func TestOnlyThePartsRequestNeedsSixteenReplies(t *testing.T) {
	r := replies(t)
	c := readingParts(t, r)
	expect(t, c.ReplyPackets(), 16)
	for i := 1; i <= 16; i++ {
		c.Receive(r[fmt.Sprintf("part%d", i)])
	}
	expect(t, c.ReplyPackets(), 0)
	c.Next()
	expect(t, c.ReplyPackets(), 1)
}
