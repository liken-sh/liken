package main

import "testing"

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
