package main

import (
	"bytes"
	"context"
	"encoding/binary"
	"errors"
	"io"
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
			got := 0
			if err := readPresses(bytes.NewReader(bytes.Join(c.records, nil)), func() { got++ }); !errors.Is(err, io.EOF) {
				t.Errorf("the reader ended with %v, want the error of the node", err)
			}
			if got != c.want {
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
}

func (k *fakeKeyboard) open() []io.ReadCloser {
	k.mu.Lock()
	defer k.mu.Unlock()
	if k.absent {
		return nil
	}
	node, keys := io.Pipe()
	k.keys = keys
	return []io.ReadCloser{node}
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
func (k *fakeKeyboard) tap() {
	k.mu.Lock()
	keys := k.keys
	k.mu.Unlock()
	for _, value := range []int32{1, 0} {
		_, _ = keys.Write(append(keyRecord(keyEvent, spaceBar, value), keyRecord(0, 0, 0)...))
	}
	synctest.Wait()
}

func TestAKeyboardThatComesBackWorksAgain(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		fake, presses, found := &fakeKeyboard{}, atomic.Int32{}, atomic.Bool{}
		ctx, cancel := context.WithCancel(t.Context())
		done := make(chan struct{})
		go func() {
			defer close(done)
			keyboard{open: fake.open, press: func() { presses.Add(1) }, found: found.Store, log: func(string) {}}.run(ctx)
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
		if got := presses.Load(); got != 2 {
			t.Errorf("counted %d presses, want one before and one after", got)
		}
		cancel()
		<-done
	})
}

// The number of an ioctl has the size of its argument, and the kernel
// refuses any other number. These are the values of the C macros.
func TestTheNumbersOfTheIoctls(t *testing.T) {
	if keysRequest != 0x80604521 || maskRequest != 0x40104593 {
		t.Errorf("got %#x and %#x, want EVIOCGBIT(EV_KEY, 96) and EVIOCSMASK", uint32(keysRequest), uint32(maskRequest))
	}
}
