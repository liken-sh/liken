package main

import (
	"encoding/binary"
	"reflect"
	"slices"
	"testing"
	"unsafe"
)

// Every read of an element's info or value decodes the value union, so
// the union must start at the offset that the kernel uses.
func TestMixerStructureLayout(t *testing.T) {
	cases := []struct {
		name string
		got  uintptr
		want uintptr
	}{
		{name: "snd_ctl_elem_info.value", got: unsafe.Offsetof(ctlElemInfo{}.Value), want: 80},
		{name: "snd_ctl_elem_value.value", got: unsafe.Offsetof(ctlElemValue{}.Value), want: 72},
	}
	for _, c := range cases {
		if c.got != c.want {
			t.Errorf("%s = %d, want %d", c.name, c.got, c.want)
		}
	}
}

func TestMixerIoctlNumber(t *testing.T) {
	if got, want := ctlIoctlElemWrite, uintptr(0xc4c85513); got != want {
		t.Errorf("SNDRV_CTL_IOCTL_ELEM_WRITE = %#x, want %#x", got, want)
	}
}

// integerInfo builds the info that the kernel returns for an integer
// control, which stores its range in the value union.
func integerInfo(count uint32, min, max, step int64) ctlElemInfo {
	info := ctlElemInfo{Type: ctlElemTypeInteger, Count: count}
	binary.NativeEndian.PutUint64(info.Value[0:8], uint64(min))
	binary.NativeEndian.PutUint64(info.Value[8:16], uint64(max))
	binary.NativeEndian.PutUint64(info.Value[16:24], uint64(step))
	return info
}

// enumeratedInfo builds the info of an enumerated control, which
// stores its item count in the value union.
func enumeratedInfo(count, items uint32) ctlElemInfo {
	info := ctlElemInfo{Type: ctlElemTypeEnumerated, Count: count}
	binary.NativeEndian.PutUint32(info.Value[0:4], items)
	return info
}

func TestCapabilityFromElementInfo(t *testing.T) {
	cases := []struct {
		name    string
		info    ctlElemInfo
		items   []string
		levels  *decibelRange
		skipped bool
		want    controlCapability
	}{
		{
			name: "a volume with a step and a dB range",
			info: integerInfo(2, 0, 87, 1),
			levels: &decibelRange{
				Low:  -6525,
				High: 0,
			},
			want: controlCapability{
				Type: capabilityInteger, Min: pointerTo(int64(0)), Max: pointerTo(int64(87)),
				Step: pointerTo(int64(1)), MinDecibels: "-65.25", MaxDecibels: "0", Channels: 2,
			},
		},
		{
			name: "a step of zero means every number in the range",
			info: integerInfo(1, 0, 3, 0),
			want: controlCapability{
				Type: capabilityInteger, Min: pointerTo(int64(0)), Max: pointerTo(int64(3)), Channels: 1,
			},
		},
		{
			name:   "a mute level is no level",
			info:   integerInfo(1, 0, 31, 1),
			levels: &decibelRange{Low: gainMute, High: 3000},
			want: controlCapability{
				Type: capabilityInteger, Min: pointerTo(int64(0)), Max: pointerTo(int64(31)),
				Step: pointerTo(int64(1)), MaxDecibels: "30", Channels: 1,
			},
		},
		{
			name: "a switch",
			info: ctlElemInfo{Type: ctlElemTypeBoolean, Count: 2},
			want: controlCapability{Type: capabilityBoolean, Channels: 2},
		},
		{
			name:  "an enumerated control carries its values",
			info:  enumeratedInfo(1, 3),
			items: []string{"Disabled", "Enabled", "Line Out+Speaker"},
			want: controlCapability{
				Type:     capabilityEnumerated,
				Values:   []string{"Disabled", "Enabled", "Line Out+Speaker"},
				Channels: 1,
			},
		},
		{name: "a block of bytes is not a capability", info: ctlElemInfo{Type: ctlElemTypeBytes, Count: 128}, skipped: true},
		{name: "IEC958 channel status is not a capability", info: ctlElemInfo{Type: 5, Count: 4}, skipped: true},
		{name: "a 64-bit integer is not a capability", info: ctlElemInfo{Type: 6, Count: 1}, skipped: true},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			got, ok := capabilityFrom(c.info, c.items, c.levels)
			if ok == c.skipped {
				t.Fatalf("capabilityFrom returned ok = %v, want %v", ok, !c.skipped)
			}
			if c.skipped {
				return
			}
			if !sameCapability(got, c.want) {
				t.Errorf("capabilityFrom = %+v, want %+v", got, c.want)
			}
		})
	}
}

func pointerTo[T any](value T) *T { return &value }

func sameCapability(a, b controlCapability) bool {
	same := func(x, y *int64) bool {
		return (x == nil) == (y == nil) && (x == nil || *x == *y)
	}
	return a.Type == b.Type && same(a.Min, b.Min) && same(a.Max, b.Max) && same(a.Step, b.Step) &&
		a.MinDecibels == b.MinDecibels && a.MaxDecibels == b.MaxDecibels &&
		slices.Equal(a.Values, b.Values) && a.Channels == b.Channels
}

func elementValue(width, channels int, number int64) []byte {
	raw := make([]byte, 1024)
	for channel := range channels {
		switch width {
		case 8:
			binary.NativeEndian.PutUint64(raw[channel*8:], uint64(number))
		case 4:
			binary.NativeEndian.PutUint32(raw[channel*4:], uint32(number))
		}
	}
	return raw
}

func TestControlValueFrom(t *testing.T) {
	volume := controlCapability{Type: capabilityInteger, Min: pointerTo(int64(0)), Max: pointerTo(int64(87)), Channels: 2}
	switching := controlCapability{Type: capabilityBoolean, Channels: 2}
	source := controlCapability{Type: capabilityEnumerated, Values: []string{"Mic", "Line", "Internal Mic"}, Channels: 1}

	cases := []struct {
		name       string
		capability controlCapability
		raw        []byte
		want       string
		fails      bool
	}{
		{name: "a level is its number", capability: volume, raw: elementValue(8, 2, 64), want: "64"},
		{name: "a switch on", capability: switching, raw: elementValue(8, 2, 1), want: "on"},
		{name: "a switch off", capability: switching, raw: elementValue(8, 2, 0), want: "off"},
		{name: "an enumerated control is its item name", capability: source, raw: elementValue(4, 1, 2), want: "Internal Mic"},
		{name: "an item the control does not declare", capability: source, raw: elementValue(4, 1, 9), fails: true},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			got, err := controlValueFrom(c.capability, c.raw)
			if c.fails {
				if err == nil {
					t.Fatalf("controlValueFrom = %q, want an error", got)
				}
				return
			}
			if err != nil {
				t.Fatalf("controlValueFrom returned the error %v, want %q", err, c.want)
			}
			if got != c.want {
				t.Errorf("controlValueFrom = %q, want %q", got, c.want)
			}
		})
	}
}

func TestEncodeControlValue(t *testing.T) {
	volume := controlCapability{Type: capabilityInteger, Min: pointerTo(int64(0)), Max: pointerTo(int64(87)), Channels: 2}
	switching := controlCapability{Type: capabilityBoolean, Channels: 2}
	source := controlCapability{Type: capabilityEnumerated, Values: []string{"Mic", "Line"}, Channels: 1}

	cases := []struct {
		name       string
		capability controlCapability
		value      string
		want       []byte
		fails      bool
	}{
		{name: "a level reaches both channels", capability: volume, value: "64", want: elementValue(8, 2, 64)},
		{name: "a level above the range", capability: volume, value: "88", fails: true},
		{name: "a level below the range", capability: volume, value: "-1", fails: true},
		{name: "a level that is not a number", capability: volume, value: "loud", fails: true},
		{name: "a switch on", capability: switching, value: "on", want: elementValue(8, 2, 1)},
		{name: "a switch off", capability: switching, value: "off", want: elementValue(8, 2, 0)},
		{name: "a switch accepts only on or off", capability: switching, value: "true", fails: true},
		{name: "an item by name", capability: source, value: "Line", want: elementValue(4, 1, 1)},
		{name: "an item the control does not declare", capability: source, value: "Headset", fails: true},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			raw := make([]byte, 1024)
			err := encodeControlValue(c.capability, c.value, raw)
			if c.fails {
				if err == nil {
					t.Fatalf("encodeControlValue(%q) accepted the value, want a refusal", c.value)
				}
				return
			}
			if err != nil {
				t.Fatalf("encodeControlValue(%q) returned %v, want no error", c.value, err)
			}
			if !slices.Equal(raw, c.want) {
				t.Errorf("encodeControlValue(%q) wrote a union that starts %v, want %v",
					c.value, raw[:16], c.want[:16])
			}
		})
	}
}

func TestJackControls(t *testing.T) {
	cases := []struct {
		name  string
		iface int32
		jack  bool
	}{
		{name: "Headphone Jack", iface: ctlElemIfaceCard, jack: true},
		{name: "HDMI/DP,pcm=3 Jack", iface: ctlElemIfaceCard, jack: true},
		{name: "Mic Jack", iface: ctlElemIfaceCard, jack: true},
		{name: "Master Playback Volume", iface: ctlElemIfaceMixer, jack: false},
		{name: "Jack", iface: ctlElemIfaceCard, jack: false},
		{name: "Headphone Jack", iface: ctlElemIfaceMixer, jack: false},
	}
	for _, c := range cases {
		if got := isJackControl(c.iface, c.name); got != c.jack {
			t.Errorf("isJackControl(%d, %q) = %v, want %v", c.iface, c.name, got, c.jack)
		}
	}
}

// This mixer has no open device, so these calls pass only when the
// mixer refuses them before it makes an ioctl.
func TestTheCardRefusesWhatItDoesNotDeclare(t *testing.T) {
	card := &mixer{card: 0, byName: map[string]control{}}

	if value, err := card.readControl("No Such Control"); err == nil {
		t.Errorf("an undeclared control read as %q, want an error", value)
	}
	if err := card.writeControl("No Such Control", controlOn); err == nil {
		t.Error("an undeclared control accepted a write, want a refusal")
	}
	volume := control{Name: "Master Playback Volume",
		Capability: controlCapability{Type: capabilityInteger, Min: pointerTo(int64(0)), Max: pointerTo(int64(87)), Channels: 1}}
	if err := card.writeElement(volume, "loud"); err == nil {
		t.Error("a control that takes a number accepted a word, want a refusal")
	}
}

// The mixer lists the controls that a spec can write, with their dB
// range, and the jacks. It skips an inactive element, a read-only
// element that is not a jack, an element of a type that the API cannot
// show, and an element that the card fails to describe.
func TestTheMixerListsTheWritableControlsAndTheJacks(t *testing.T) {
	fakeCards(t, map[int][]*fakeElement{0: analogCard()})
	card, err := openMixer(0)
	if err != nil {
		t.Fatalf("opening card 0: %v", err)
	}
	defer card.Close()

	want := []control{
		{NumID: 1, Interface: ctlElemIfaceMixer, Name: "Master Playback Volume",
			Capability: controlCapability{Type: capabilityInteger, Min: pointerTo(int64(0)), Max: pointerTo(int64(87)),
				MinDecibels: "-65.25", MaxDecibels: "0", Channels: 1}},
		{NumID: 2, Interface: ctlElemIfaceMixer, Name: "Master Playback Switch",
			Capability: controlCapability{Type: capabilityBoolean, Channels: 1}},
		{NumID: 3, Interface: ctlElemIfaceMixer, Name: "Auto-Mute Mode",
			Capability: controlCapability{Type: capabilityEnumerated, Values: []string{"Disabled", "Enabled"}, Channels: 1}},
	}
	if !reflect.DeepEqual(card.controls, want) {
		t.Errorf("the controls are\n%+v\nwant\n%+v", card.controls, want)
	}
	jacks, err := card.jackStates()
	if err != nil {
		t.Fatalf("reading the jacks: %v", err)
	}
	if want := map[string]bool{"Headphone Jack": true}; !reflect.DeepEqual(jacks, want) {
		t.Errorf("the jacks read %v, want %v", jacks, want)
	}
}

// A value written to a control reads back as written.
func TestTheMixerReadsWhatItWrites(t *testing.T) {
	cases := []struct {
		control       string
		before, write string
	}{
		{"Master Playback Volume", "60", "30"},
		{"Master Playback Switch", controlOn, controlOff},
		{"Auto-Mute Mode", "Enabled", "Disabled"},
	}
	for _, c := range cases {
		t.Run(c.control, func(t *testing.T) {
			fakeCards(t, map[int][]*fakeElement{0: analogCard()})
			card, err := openMixer(0)
			if err != nil {
				t.Fatalf("opening card 0: %v", err)
			}
			defer card.Close()

			if got, err := card.readControl(c.control); err != nil || got != c.before {
				t.Errorf("before the write, %q reads %q (%v), want %q", c.control, got, err, c.before)
			}
			if err := card.writeControl(c.control, c.write); err != nil {
				t.Fatalf("writing %q: %v", c.write, err)
			}
			if got, err := card.readControl(c.control); err != nil || got != c.write {
				t.Errorf("after the write, %q reads %q (%v), want %q", c.control, got, err, c.write)
			}
		})
	}
}
