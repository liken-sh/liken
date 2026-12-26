package main

import (
	"encoding/binary"
	"errors"
	"os"
	"path/filepath"
	"slices"
	"testing"
	"unsafe"

	"golang.org/x/sys/unix"
)

// fakeCable assigns the first free raw MIDI input on each open, like
// assign_substream in sound/core/rawmidi.c. The framing of each input
// survives close. The ioctl layouts come from sound/asound.h on amd64.
type fakeCable struct {
	open   [16]bool
	framed [16]bool
	refuse error
	id     string
	repeat bool
}

type fakeInput struct {
	*fakeCable
	number int
}

func framedCable() *fakeCable {
	c := &fakeCable{id: "VirMidi"}
	for i := range c.framed {
		c.framed[i] = true
	}
	return c
}

func (c *fakeCable) openInput(path string, flags int) (rawInput, error) {
	if path != "/dev/snd/midiC5D1" || flags != unix.O_RDONLY|unix.O_NONBLOCK|unix.O_CLOEXEC {
		return nil, unix.EINVAL
	}
	n := slices.Index(c.open[:], false)
	if n < 0 {
		return nil, unix.EAGAIN
	}
	c.open[n] = true
	return fakeInput{c, n}, nil
}

func (in fakeInput) ioctl(request uintptr, argument unsafe.Pointer) error {
	switch request {
	case 0x810c5701: // SNDRV_RAWMIDI_IOCTL_INFO
		info := (*[268]byte)(argument)
		if binary.NativeEndian.Uint32(info[8:]) != 1 {
			return unix.EINVAL
		}
		if !in.repeat {
			binary.NativeEndian.PutUint32(info[4:], uint32(in.number))
		}
		copy(info[20:], in.id)
		binary.NativeEndian.PutUint32(info[196:], 16)
		return nil
	case 0xc0305710: // SNDRV_RAWMIDI_IOCTL_PARAMS
		p := (*[48]byte)(argument)
		if binary.NativeEndian.Uint32(p[:]) != 1 || binary.NativeEndian.Uint64(p[8:]) < 32 || binary.NativeEndian.Uint64(p[16:]) != 1 {
			return unix.EINVAL
		}
		if in.refuse != nil {
			return in.refuse
		}
		in.framed[in.number] = binary.NativeEndian.Uint32(p[28:]) != 0
		return nil
	default:
		return unix.ENOTTY
	}
}

func (in fakeInput) close() { in.open[in.number] = false }

func TestResetLeavesEveryRawInputClosedAndUnframed(t *testing.T) {
	c := framedCable()
	if err := resetInputs("/dev/snd/midiC5D1", c.openInput); err != nil {
		t.Fatal(err)
	}
	if c.open != [16]bool{} || c.framed != [16]bool{} {
		t.Errorf("open %v, framed %v, want no inputs open or framed", c.open, c.framed)
	}
}

func TestResetCannotSkipAnInputThatIsInUse(t *testing.T) {
	c := framedCable()
	c.open[7] = true
	before := c.open
	if err := resetInputs("/dev/snd/midiC5D1", c.openInput); !errors.Is(err, unix.EAGAIN) {
		t.Errorf("got %v, want EAGAIN", err)
	}
	if c.open != before {
		t.Errorf("open %v, want only input 7", c.open)
	}
}

func TestResetClosesTheInputsWhenTheKernelRefusesTheMode(t *testing.T) {
	c := framedCable()
	c.refuse = unix.EPERM
	if err := resetInputs("/dev/snd/midiC5D1", c.openInput); !errors.Is(err, unix.EPERM) {
		t.Errorf("got %v, want EPERM", err)
	}
	if c.open != [16]bool{} {
		t.Errorf("open %v, want none", c.open)
	}
}

func TestResetRefusesAnUnexpectedSetOfInputs(t *testing.T) {
	for _, c := range []struct {
		name, id string
		repeat   bool
	}{
		{"a different card", "Other", false},
		{"the same input twice", "VirMidi", true},
	} {
		t.Run(c.name, func(t *testing.T) {
			device := framedCable()
			device.id, device.repeat = c.id, c.repeat
			if err := resetInputs("/dev/snd/midiC5D1", device.openInput); err == nil {
				t.Error("accepted the wrong set of inputs")
			}
			if device.open != [16]bool{} || device.framed != framedCable().framed {
				t.Errorf("open %v, framed %v, want no inputs left open or changed", device.open, device.framed)
			}
		})
	}
}

func TestResetReportsTheKernelErrorForANonMIDIFile(t *testing.T) {
	path := filepath.Join(t.TempDir(), "midi")
	must(t, os.WriteFile(path, nil, 0o600))
	if err := resetInputs(path, openRawInput); !errors.Is(err, unix.ENOTTY) {
		t.Errorf("got %v, want ENOTTY", err)
	}
}
