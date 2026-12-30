package main

import (
	"strings"
	"testing"
)

func TestNamingADevice(t *testing.T) {
	const longSerial = "A1B2C3D4E5F6A7B8C9D0E1F2A3B4C5D6"
	usb := func(serial string) hardware {
		return hardware{bus: "usb", vendor: "1397", product: "00d4", serial: serial, location: "3-10.4"}
	}
	cases := []struct {
		name  string
		d     hardware
		taken string
		want  string
	}{
		{"a serial", usb("0123"), "", "stage-usb-1397-00d4-0123"},
		{"a serial with other characters", usb("SN:01 23"), "", "stage-usb-1397-00d4-sn-01-23"},
		{"no serial", usb(""), "", "stage-usb-1397-00d4-3-10-4"},
		{"a serial of only other characters", usb("???"), "", "stage-usb-1397-00d4-3-10-4"},
		{"a serial that another device has", usb("0123"), "stage-usb-1397-00d4-0123", "stage-usb-1397-00d4-3-10-4"},
		{"a serial that makes the name too long", usb(longSerial), "", "stage-usb-1397-00d4-" + hashOf(longSerial)},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			if got := nameDevice(stage, c.d, map[string]bool{c.taken: true}); got != c.want {
				t.Errorf("the name is %s, want %s", got, c.want)
			}
		})
	}
}

// The two look alike when a dash joins the namespace and the name.
func TestTwoSequencersThatLookAlikeHaveTwoPorts(t *testing.T) {
	long := strings.Repeat("a", 63)
	names := map[string]bool{}
	for _, each := range [][2]string{{"music", "drums-a"}, {"music-drums", "a"}, {long, long}, {long, long[:62] + "b"}, {"a", "b"}} {
		device := strings.TrimPrefix(sequencerPort(stage, each[0], each[1]), stage+"-")
		if len(device) > longestLabel || !strings.HasPrefix(device, "sequencer-"+each[0][:1]) || strings.Contains(device, "--") {
			t.Errorf("the device of %s/%s is %q, want a DNS label", each[0], each[1], device)
		}
		names[device] = true
	}
	if len(names) != 5 {
		t.Errorf("the names are %v, want 5 of them", names)
	}
	if clock := strings.TrimPrefix(clockPort(stage, long[:40], destination), stage+"-"); len(clock) > longestLabel {
		t.Errorf("the device of the longest clock is %q, over %d characters", clock, longestLabel)
	}
}
