package main

import (
	"fmt"
	"unsafe"

	"golang.org/x/sys/unix"
)

// Reset only the input. Opening the output can send a byte on close.
// snd_rawmidi_input_params stores the framing on the substream, where
// it outlives the file that set it.
func resetCable(c cable) error {
	return resetInputs(c.node(), openRawInput)
}

type rawInput interface {
	ioctl(request uintptr, argument unsafe.Pointer) error
	close()
}

// snd_virmidi_new in sound/core/seq/seq_virmidi.c creates 16 inputs.
// Keep them open together because each open gets the first free one.
// Verify the whole set before changing any of it.
func resetInputs(path string, open func(string, int) (rawInput, error)) error {
	var inputs [16]rawInput
	for range inputs {
		input, err := open(path, unix.O_RDONLY|unix.O_NONBLOCK|unix.O_CLOEXEC)
		if err != nil {
			return err
		}
		defer input.close()
		info := rawInfo{stream: rawStreamInput}
		if err := input.ioctl(rawInfoRequest, unsafe.Pointer(&info)); err != nil {
			return fmt.Errorf("reading the raw MIDI input: %w", err)
		}
		if id := unix.ByteSliceToString(info.id[:]); id != "VirMidi" || info.count != uint32(len(inputs)) {
			return fmt.Errorf("found %q with %d inputs, want a virtual MIDI cable with %d inputs", id, info.count, len(inputs))
		}
		if info.subdevice >= info.count || inputs[info.subdevice] != nil {
			return fmt.Errorf("the kernel assigned unexpected MIDI input %d", info.subdevice)
		}
		inputs[info.subdevice] = input
	}
	for number, input := range inputs {
		// A mode of zero selects ordinary MIDI bytes with no timestamp.
		params := rawParams{stream: rawStreamInput, bufferSize: 4096, availMin: 1}
		if err := input.ioctl(rawParamsRequest, unsafe.Pointer(&params)); err != nil {
			return fmt.Errorf("restoring plain MIDI bytes on input %d: %w", number, err)
		}
	}
	return nil
}

// The 64-bit layouts and ioctl numbers of sound/asound.h.
const (
	rawStreamInput   = 1
	rawInfoRequest   = 2<<30 | unsafe.Sizeof(rawInfo{})<<16 | 'W'<<8 | 0x01
	rawParamsRequest = 3<<30 | unsafe.Sizeof(rawParams{})<<16 | 'W'<<8 | 0x10
)

type rawInfo struct {
	device, subdevice uint32
	stream, card      int32
	flags             uint32
	id                [64]byte
	name              [80]byte
	subname           [32]byte
	count             uint32
	_                 [68]byte
}

type rawParams struct {
	stream                int32
	bufferSize, availMin  uint64
	noActiveSensing, mode uint32
	_                     [12]byte
}

type rawFD int

func openRawInput(path string, flags int) (rawInput, error) {
	fd, err := unix.Open(path, flags, 0)
	return rawFD(fd), err
}

func (fd rawFD) ioctl(request uintptr, argument unsafe.Pointer) error {
	if _, _, errno := unix.Syscall(unix.SYS_IOCTL, uintptr(fd), request, uintptr(argument)); errno != 0 {
		return errno
	}
	return nil
}

func (fd rawFD) close() { unix.Close(int(fd)) }
