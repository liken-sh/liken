package main

import (
	"bytes"
	"context"
	"encoding/binary"
	"errors"
	"io"
	"maps"
	"slices"
	"sync"
	"sync/atomic"
	"syscall"
	"testing"
	"testing/synctest"
)

// keyRecord returns the bytes of the kernel's struct input_event.
func keyRecord(kind, code uint16, value int32) []byte {
	record := make([]byte, 0, recordBytes)
	record = binary.LittleEndian.AppendUint64(record, 1797898502)
	record = binary.LittleEndian.AppendUint64(record, 120000)
	record = binary.LittleEndian.AppendUint16(record, kind)
	record = binary.LittleEndian.AppendUint16(record, code)
	return binary.LittleEndian.AppendUint32(record, uint32(value))
}

func TestWhatCountsAsAPress(t *testing.T) {
	t.Parallel()
	const enter = 28
	scan, report := keyRecord(4, 4, spaceBar), keyRecord(0, 0, 0)
	cases := []struct {
		name    string
		records [][]byte
		want    int
	}{
		{"a press and its release", [][]byte{scan, keyRecord(keyEvent, spaceBar, 1), report, scan, keyRecord(keyEvent, spaceBar, 0), report}, 1},
		{"a held key", [][]byte{keyRecord(keyEvent, spaceBar, 1), report, keyRecord(keyEvent, spaceBar, 2), report, keyRecord(keyEvent, spaceBar, 2), report}, 1},
		{"two presses", [][]byte{keyRecord(keyEvent, spaceBar, 1), keyRecord(keyEvent, spaceBar, 0), keyRecord(keyEvent, spaceBar, 1)}, 2},
		{"another key", [][]byte{keyRecord(keyEvent, enter, 1), report}, 0},
		{"another type with the same code", [][]byte{keyRecord(3, spaceBar, 1), report}, 0},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			presses := newKeyQueue()
			if err := readKeys(bytes.NewReader(bytes.Join(c.records, nil)), func(k keyPress) { presses.add(k) }); !errors.Is(err, io.EOF) {
				t.Errorf("the reader ended with %v, want the error of the node", err)
			}
			if got := len(all(presses)); got != c.want {
				t.Errorf("counted %d presses, want %d", got, c.want)
			}
		})
	}
}

// fakeKeyboard has one node, which a test can unplug.
type fakeKeyboard struct {
	mu     sync.Mutex
	keys   *io.PipeWriter
	absent bool
	// mask has the keys that the kernel sends, and refused how often it
	// refused another mask. refuses makes it do that.
	mask    []byte
	refuses bool
	refused int
}

// fakeNode is the node of a fakeKeyboard.
type fakeNode struct {
	*io.PipeReader
	keyboard *fakeKeyboard
}

func (n fakeNode) allow(letters []uint16) error {
	n.keyboard.mu.Lock()
	defer n.keyboard.mu.Unlock()
	if n.keyboard.refuses {
		n.keyboard.refused++
		return syscall.EINVAL
	}
	n.keyboard.mask = keyMask(letters)
	return nil
}

func (k *fakeKeyboard) open() []keyboardNode {
	k.mu.Lock()
	defer k.mu.Unlock()
	if k.absent {
		return nil
	}
	node, keys := io.Pipe()
	k.keys, k.mask = keys, keyMask(nil)
	return []keyboardNode{fakeNode{node, k}}
}

// setAbsent takes the keyboard away, or puts it back.
func (k *fakeKeyboard) setAbsent(absent bool) {
	k.mu.Lock()
	defer k.mu.Unlock()
	k.absent = absent
	if absent {
		_ = k.keys.CloseWithError(syscall.ENODEV)
	}
}

// tap presses the space bar and lets it go.
func (k *fakeKeyboard) tap() { k.hit(spaceBar) }

// typeLetter presses the key of a letter and lets it go.
func (k *fakeKeyboard) typeLetter(letter string) { k.hit(keyCodes[letter]) }

// hit sends nothing for a key that the mask holds back.
func (k *fakeKeyboard) hit(code uint16) {
	k.mu.Lock()
	keys, sends := k.keys, hasKey(k.mask, int(code))
	k.mu.Unlock()
	for _, value := range []int32{1, 0} {
		if sends {
			_, _ = keys.Write(append(keyRecord(keyEvent, code, value), keyRecord(0, 0, 0)...))
		}
	}
	synctest.Wait()
}

// lettersSent returns the letters that the kernel sends now, and whether it
// sends the space bar.
func (k *fakeKeyboard) lettersSent() (sent string, space bool) {
	k.mu.Lock()
	defer k.mu.Unlock()
	for _, letter := range slices.Sorted(maps.Keys(keyCodes)) {
		if hasKey(k.mask, int(keyCodes[letter])) {
			sent += letter
		}
	}
	return sent, hasKey(k.mask, spaceBar)
}

// A mask replaces the one before it, so one without the space bar would take
// it away.
func TestEveryMaskHasTheSpaceBarAndTheShiftKeys(t *testing.T) {
	t.Parallel()
	cases := []struct {
		name    string
		letters []uint16
	}{
		{"no letters", nil},
		{"some letters", []uint16{keyCodes["v"], keyCodes["g"]}},
		{"every letter", slices.Collect(maps.Values(keyCodes))},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			mask := keyMask(c.letters)
			var sent []uint16
			for code := range uint16(keyBitmapBytes * 8) {
				if hasKey(mask, int(code)) {
					sent = append(sent, code)
				}
			}
			if want := slices.Sorted(slices.Values(append([]uint16{spaceBar, leftShift, rightShift}, c.letters...))); !slices.Equal(sent, want) {
				t.Errorf("the mask lets %v through, want %v", sent, want)
			}
		})
	}
}

func TestAKeyboardThatComesBackWorksAgain(t *testing.T) {
	t.Parallel()
	synctest.Test(t, func(t *testing.T) {
		fake, presses, found := &fakeKeyboard{}, newKeyQueue(), atomic.Bool{}
		ctx, cancel := context.WithCancel(t.Context())
		done := make(chan struct{})
		go func() {
			defer close(done)
			keyboard{open: fake.open, keys: presses, found: found.Store, log: func(string) {}}.run(ctx)
		}()
		synctest.Wait()
		fake.tap()
		fake.setAbsent(true)
		wait(reopenDelay)
		if found.Load() {
			t.Error("the keyboard counts as there, want it reported as gone")
		}
		fake.setAbsent(false)
		wait(reopenDelay)
		fake.tap()
		if got := len(all(presses)); got != 2 {
			t.Errorf("counted %d presses, want one before and one after", got)
		}
		cancel()
		<-done
	})
}

// The number of an ioctl has the size of its argument, and the kernel
// refuses any other number. These are the values of the C macros.
func TestTheNumbersOfTheIoctls(t *testing.T) {
	t.Parallel()
	if keysRequest != 0x80604521 || maskRequest != 0x40104593 {
		t.Errorf("got %#x and %#x, want EVIOCGBIT(EV_KEY, 96) and EVIOCSMASK", uint32(keysRequest), uint32(maskRequest))
	}
}
