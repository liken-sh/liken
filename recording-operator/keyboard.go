package main

// The space bar, and the letters of the parts of a song (playalongkeys.go).
// The kernel gives each input device a character node under
// /dev/input, and a read on a node returns records of a fixed size, which
// are a stable ABI. The compositor offers its clients no keyboard, so
// control reads the node of the keyboard in its claim.

import (
	"context"
	"encoding/binary"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"runtime"
	"slices"
	"syscall"
	"time"
	"unsafe"
)

const (
	keyEvent    = 0x01
	spaceBar    = 57
	keyPressed  = 1 // 0 is a release, and 2 is a repeat while a key is held.
	recordBytes = 24

	// KEY_MAX is 0x2ff, so 96 bytes have a bit for each key.
	keyBitmapBytes = 96

	inputNodes = "/dev/input/event*"

	// reopenDelay is how long control waits before it looks for a keyboard
	// again. The keyboard's nodes are in the container from its start, and
	// nothing tells a program when one that failed works again.
	reopenDelay = 2 * time.Second
)

// readPresses calls press each time somebody presses the space bar, and letter
// with the code of any other key, until the reader fails. letter must return at
// once, because the space bar waits for it.
func readPresses(keyboard io.Reader, press func(), letter func(code uint16)) error {
	record := make([]byte, recordBytes)
	for {
		if _, err := io.ReadFull(keyboard, record); err != nil {
			return err
		}
		kind, code := binary.LittleEndian.Uint16(record[16:18]), binary.LittleEndian.Uint16(record[18:20])
		value := int32(binary.LittleEndian.Uint32(record[20:24]))
		switch {
		case kind != keyEvent || value != keyPressed:
		case code == spaceBar:
			press()
		default:
			letter(code)
		}
	}
}

// keyboardNode is an input device that has a space bar.
type keyboardNode interface {
	io.ReadCloser
	// allow says which keys the kernel sends beside the space bar, which it
	// always sends.
	allow(letters []uint16) error
}

// keyboard follows every node that has a space bar. One keyboard can have
// several nodes, and only one of them reports a press.
type keyboard struct {
	open func() []keyboardNode
	// press runs for each press, and found whenever the keyboard is there
	// or gone.
	press   func()
	letters *letters
	found   func(bool)
	log     func(string)
}

// run reads the keyboard until ctx ends. A keyboard can vanish, for example
// when its USB hub loses power, and then every read fails with ENODEV.
func (k keyboard) run(ctx context.Context) {
	for ctx.Err() == nil {
		nodes := k.open()
		k.found(len(nodes) > 0)
		if len(nodes) > 0 {
			err := k.read(ctx, nodes)
			if ctx.Err() == nil {
				k.log(fmt.Sprintf("reading the keyboard: %v", err))
			}
		}
		select {
		case <-ctx.Done():
		case <-time.After(reopenDelay):
		}
	}
}

// read returns after the first node fails and every node is closed.
func (k keyboard) read(ctx context.Context, nodes []keyboardNode) error {
	failed := make(chan error, len(nodes))
	for _, node := range nodes {
		go func() { failed <- readPresses(node, k.press, k.letters.press) }()
	}
	var first error
	ended := 0
	var allowed []uint16
	for waits := true; waits; {
		if wanted := k.letters.codes(); !slices.Equal(wanted, allowed) {
			allowed = wanted
			k.allow(nodes, wanted)
		}
		select {
		case first = <-failed:
			ended, waits = 1, false
		case <-ctx.Done():
			waits = false
		case <-k.letters.changed:
		}
	}
	for _, node := range nodes {
		_ = node.Close()
	}
	for ; ended < len(nodes); ended++ {
		<-failed
	}
	return first
}

// allow tells the kernel which letters to send. Without it the letters do
// nothing, and the space bar works as before.
func (k keyboard) allow(nodes []keyboardNode, letters []uint16) {
	for _, node := range nodes {
		if err := node.allow(letters); err != nil {
			k.log(fmt.Sprintf("asking the kernel for the letters of the parts: %v", err))
		}
	}
}

// openKeyboards opens each input node that has a space bar.
func openKeyboards() []keyboardNode {
	paths, _ := filepath.Glob(inputNodes)
	var found []keyboardNode
	for _, path := range paths {
		if node := openKeyboard(path); node != nil {
			found = append(found, node)
		}
	}
	return found
}

// openKeyboard returns nil for a node without a space bar. With
// O_NONBLOCK, the file is in Go's poller, so Close ends a Read that waits.
func openKeyboard(path string) keyboardNode {
	descriptor, err := syscall.Open(path, syscall.O_RDONLY|syscall.O_NONBLOCK|syscall.O_CLOEXEC, 0)
	if err != nil {
		return nil
	}
	keys := make([]byte, keyBitmapBytes)
	if ioctl(descriptor, keysRequest, unsafe.Pointer(&keys[0])) != nil || !hasKey(keys, spaceBar) {
		_ = syscall.Close(descriptor)
		return nil
	}
	// A person can type a password on this keyboard. With the masks, the
	// kernel gives this program the space bar, the letters that take out a
	// part of a song, and no other key. Without them the program still
	// ignores every other key, so a kernel that refuses the masks is no
	// reason to give up.
	_ = allow(descriptor, 0, bitmapOf(eventTypeBytes, keyEvent))
	_ = allow(descriptor, keyEvent, keyMask(nil))
	return keyboardFile{os.NewFile(uintptr(descriptor), path)}
}

// keyboardFile is an open character node.
type keyboardFile struct{ *os.File }

// allow uses the file's raw connection, because Fd can take the file out of
// Go's poller, and Close would then not end a Read.
func (f keyboardFile) allow(letters []uint16) error {
	raw, err := f.SyscallConn()
	if err != nil {
		return err
	}
	var refused error
	if err := raw.Control(func(descriptor uintptr) { refused = allow(int(descriptor), keyEvent, keyMask(letters)) }); err != nil {
		return err
	}
	return refused
}

// keyMask returns the keys that the kernel sends. A mask replaces the one
// before it, so each has the space bar.
func keyMask(letters []uint16) []byte {
	return bitmapOf(keyBitmapBytes, append([]uint16{spaceBar}, letters...)...)
}

func bitmapOf(size int, codes ...uint16) []byte {
	bitmap := make([]byte, size)
	for _, code := range codes {
		bitmap[code/8] |= 1 << (code % 8)
	}
	return bitmap
}

func hasKey(bitmap []byte, code int) bool { return bitmap[code/8]&(1<<(code%8)) != 0 }

// The numbers of the ioctls, built as the C macro _IOC does: the direction,
// the size of the argument, the type 'E', and the command.
const (
	keysRequest = 2<<30 | keyBitmapBytes<<16 | 'E'<<8 | (0x20 + keyEvent) // EVIOCGBIT
	maskRequest = 1<<30 | 16<<16 | 'E'<<8 | 0x93                          // EVIOCSMASK

	// eventTypeBytes is the size of a mask of event types. The kernel has
	// 32 types, and a mask has to be a whole number of words.
	eventTypeBytes = 8
)

// inputMask is the kernel's struct input_mask.
type inputMask struct {
	kind  uint32
	size  uint32
	codes uint64
}

// allow lets only some codes of an event type through. The type 0 selects the
// mask of the types themselves. The kernel always sends the events that end
// a report.
func allow(descriptor int, kind uint32, codes []byte) error {
	mask := inputMask{kind: kind, size: uint32(len(codes)), codes: uint64(uintptr(unsafe.Pointer(&codes[0])))}
	err := ioctl(descriptor, maskRequest, unsafe.Pointer(&mask))
	// The garbage collector doesn't see that mask.codes is a pointer.
	runtime.KeepAlive(codes)
	return err
}

func ioctl(descriptor int, request uintptr, argument unsafe.Pointer) error {
	if _, _, errno := syscall.Syscall(syscall.SYS_IOCTL, uintptr(descriptor), request, uintptr(argument)); errno != 0 {
		return errno
	}
	return nil
}
