package sequencer

import (
	"reflect"
	"testing"
)

func TestRawDevice(t *testing.T) {
	hardware := TypeMIDIGeneric | TypeHardware | TypePort
	virtual := TypeMIDIGeneric | TypeSoftware | TypePort
	cases := []struct {
		name string
		port Port
		want *RawDevice
	}{
		{"the first port of a USB keyboard",
			Port{Address: Address{24, 0}, ClientType: KernelClient, Card: 2, Type: hardware},
			&RawDevice{Device: 0, Subdevice: 0}},
		{"the third jack of an interface",
			Port{Address: Address{24, 2}, ClientType: KernelClient, Card: 2, Type: hardware},
			&RawDevice{Device: 0, Subdevice: 2}},
		{"a jack of a card's second device",
			Port{Address: Address{24, 33}, ClientType: KernelClient, Card: 2, Type: hardware},
			&RawDevice{Device: 1, Subdevice: 1}},
		{"a USB synthesizer, which the USB driver gives other type bits",
			Port{Address: Address{24, 0}, ClientType: KernelClient, Card: 2, Type: TypeMIDIGeneric | TypeHardware | TypeSynthesizer},
			&RawDevice{Device: 0, Subdevice: 0}},
		{"a card past the fixed client numbers",
			Port{Address: Address{140, 32}, ClientType: KernelClient, Card: 28, Type: hardware},
			&RawDevice{Device: 1, Subdevice: 0}},
		{"the third cable of a virtual card",
			Port{Address: Address{22, 0}, ClientName: "Virtual Raw MIDI 1-2", ClientType: KernelClient, Card: 1, Type: virtual},
			&RawDevice{Device: 2, Subdevice: AnySubdevice}},
		{"a virtual port whose name has another card",
			Port{Address: Address{22, 0}, ClientName: "Virtual Raw MIDI 3-2", ClientType: KernelClient, Card: 1, Type: virtual},
			nil},
		{"the synthesizer chip of an old sound card",
			Port{Address: Address{17, 0}, ClientType: KernelClient, Card: 0, Type: TypeMIDIGeneric | TypeHardware | TypeSynthesizer},
			nil},
		{"Midi Through, which has no card",
			Port{Address: Address{14, 0}, ClientType: KernelClient, Card: NoCard, Type: virtual},
			nil},
		{"a program",
			Port{Address: Address{128, 0}, ClientType: UserClient, Card: NoCard, Type: TypeApplication},
			nil},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			if got := rawDevice(c.port); !reflect.DeepEqual(got, c.want) {
				t.Errorf("got %+v, want %+v", got, c.want)
			}
		})
	}
}
