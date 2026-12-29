package main

import (
	"encoding/binary"
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"sync"
	"testing"
	"unsafe"

	"golang.org/x/sys/unix"
)

// fakeCard answers the ioctls of the ALSA control interface for one
// sound card in memory, the way the kernel's control core answers them
// in sound/core/control.c. The operator's real code opens the card's
// device node, makes the ioctls, and reads control events, so the
// structures, the offsets, and the request numbers stay real, and only
// the kernel is replaced.
//
// The device node is a named pipe, so that a reader of control events
// blocks in the runtime's poller the way it does on a real control
// device. The fake keeps the pipe's write end open and writes one
// struct snd_ctl_event to it for each value that a write changes,
// after a reader subscribed.
//
// The kernel's snd_ctl_poll returns before it calls poll_wait while the
// reader has not subscribed. So a reader that adds its descriptor to an
// epoll instance first, and subscribes later, never wakes. A pipe wakes
// it in either order, so the fake sends no event to such a reader.
type fakeCard struct {
	mutex      sync.Mutex
	elements   []*fakeElement
	events     *os.File
	subscribed bool
}

// fakeElement is one control element. Its value is the bytes of the
// value union of struct snd_ctl_elem_value: one long for each channel
// of an integer or boolean element, and one unsigned int for each
// channel of an enumerated element.
type fakeElement struct {
	id       ctlElemID
	kind     int32
	access   uint32
	channels uint32
	min, max int64
	items    []string
	tlv      []uint32
	value    []byte
	// infoFails makes the info ioctl fail, as it does for an element
	// whose driver callback returns an error.
	infoFails bool
}

func elementID(numid uint32, iface int32, device uint32, name string) ctlElemID {
	id := ctlElemID{NumID: numid, Interface: iface, Device: device}
	copy(id.Name[:], name)
	return id
}

func integerElement(numid uint32, name string, min, max, value int64) *fakeElement {
	raw := make([]byte, 8)
	binary.NativeEndian.PutUint64(raw, uint64(value))
	return &fakeElement{id: elementID(numid, ctlElemIfaceMixer, 0, name), kind: ctlElemTypeInteger,
		access: ctlAccessWrite, channels: 1, min: min, max: max, value: raw}
}

func booleanElement(numid uint32, name string, on bool) *fakeElement {
	element := integerElement(numid, name, 0, 1, 0)
	element.kind = ctlElemTypeBoolean
	if on {
		binary.NativeEndian.PutUint64(element.value, 1)
	}
	return element
}

func enumeratedElement(numid uint32, name string, items []string, item uint32) *fakeElement {
	raw := make([]byte, 4)
	binary.NativeEndian.PutUint32(raw, item)
	return &fakeElement{id: elementID(numid, ctlElemIfaceMixer, 0, name), kind: ctlElemTypeEnumerated,
		access: ctlAccessWrite, channels: 1, items: items, value: raw}
}

// jackElement is read-only and on the card interface, as the kernel's
// jack layer creates it.
func jackElement(numid uint32, name string, plugged bool) *fakeElement {
	element := booleanElement(numid, name, plugged)
	element.id.Interface = ctlElemIfaceCard
	element.access = 0
	return element
}

// analogCard is an HDA card with a Realtek analog codec and an Intel
// HDMI codec whose output has no monitor. It also has each kind of
// element that the mixer skips.
func analogCard() []*fakeElement {
	volume := integerElement(1, "Master Playback Volume", 0, 87, 60)
	// SNDRV_CTL_TLVD_DB_SCALE: -65.25 dB at 0, 0.75 dB a step, and the
	// mute bit above the step.
	volume.access |= ctlAccessTLVRead
	volume.tlv = []uint32{tlvTypeDBScale, 8, uint32(0xffffe683), 75 | 0x10000}

	inactive := integerElement(5, "Capture Volume", 0, 63, 39)
	inactive.access |= ctlAccessInactive
	readOnly := integerElement(6, "Beep Playback Volume", 0, 31, 0)
	readOnly.access = 0
	unsupported := integerElement(7, "IEC958 Playback Default", 0, 0, 0)
	unsupported.kind = 5 // SNDRV_CTL_ELEM_TYPE_IEC958
	broken := booleanElement(9, "Loopback Mixing", false)
	broken.infoFails = true
	eld := &fakeElement{id: elementID(8, ctlElemIfacePCM, 3, eldElementName), kind: ctlElemTypeBytes}

	return []*fakeElement{
		volume,
		booleanElement(2, "Master Playback Switch", true),
		enumeratedElement(3, "Auto-Mute Mode", []string{"Disabled", "Enabled"}, 1),
		jackElement(4, "Headphone Jack", true),
		inactive, readOnly, unsupported, eld, broken,
	}
}

// fakeCards points sndDir at a new directory with a control node for
// each card, and answers the ioctls on those nodes from the cards. An
// ioctl on any other file goes to the kernel.
func fakeCards(t *testing.T, cards map[int][]*fakeElement) map[int]*fakeCard {
	t.Helper()
	dir := t.TempDir()
	byPath := map[string]*fakeCard{}
	fakes := map[int]*fakeCard{}
	for number, elements := range cards {
		path := filepath.Join(dir, fmt.Sprintf("controlC%d", number))
		if err := unix.Mkfifo(path, 0o600); err != nil {
			t.Fatalf("making the control node of card %d: %v", number, err)
		}
		// O_RDWR opens a named pipe without waiting for a reader.
		events, err := os.OpenFile(path, os.O_RDWR, 0)
		if err != nil {
			t.Fatalf("opening the control node of card %d: %v", number, err)
		}
		t.Cleanup(func() { events.Close() })
		card := &fakeCard{elements: elements, events: events}
		byPath[path] = card
		fakes[number] = card
	}

	kernel := ioctl
	ioctl = func(file *os.File, request uintptr, argument unsafe.Pointer) error {
		card, faked := byPath[file.Name()]
		if !faked {
			return kernel(file, request, argument)
		}
		// The kernel refuses an ioctl on a closed descriptor, and so
		// does the fake.
		raw, err := file.SyscallConn()
		if err != nil {
			return err
		}
		polled := false
		if err := raw.Control(func(descriptor uintptr) { polled = inAnEpoll(descriptor) }); err != nil {
			return err
		}
		if request == ctlIoctlSubscribeEvents && polled {
			return nil
		}
		return card.ioctl(request, argument)
	}
	previous := sndDir
	sndDir = dir
	t.Cleanup(func() {
		ioctl = kernel
		sndDir = previous
	})
	return fakes
}

// inAnEpoll reports whether an epoll instance of this process has the
// descriptor. The fdinfo of an epoll instance has one tfd line for each
// descriptor in it.
func inAnEpoll(descriptor uintptr) bool {
	instances, _ := filepath.Glob("/proc/self/fdinfo/*")
	entry := regexp.MustCompile(fmt.Sprintf(`(?m)^tfd:\s+%d\s`, descriptor))
	return slices.ContainsFunc(instances, func(path string) bool {
		// A descriptor that closed since the Glob has no file.
		info, err := os.ReadFile(path)
		return err == nil && entry.Match(info)
	})
}

func (c *fakeCard) ioctl(request uintptr, argument unsafe.Pointer) error {
	c.mutex.Lock()
	defer c.mutex.Unlock()
	switch request {
	case ctlIoctlElemList:
		c.list((*ctlElemList)(argument))
	case ctlIoctlElemInfo:
		return c.info((*ctlElemInfo)(argument))
	case ctlIoctlElemRead:
		return c.read((*ctlElemValue)(argument))
	case ctlIoctlElemWrite:
		return c.write((*ctlElemValue)(argument))
	case ctlIoctlTLVRead:
		return c.readTLV((*[2 + tlvPayloadWords]uint32)(argument))
	case ctlIoctlSubscribeEvents:
		c.subscribed = *(*int32)(argument) != 0
	default:
		return unix.ENOTTY
	}
	return nil
}

func (c *fakeCard) list(list *ctlElemList) {
	list.Count = uint32(len(c.elements))
	list.Used = 0
	if list.Space == 0 {
		return
	}
	ids := unsafe.Slice(list.IDs, list.Space)
	for at := list.Offset; at < list.Count && list.Used < list.Space; at++ {
		ids[list.Used] = c.elements[at].id
		list.Used++
	}
}

// find looks an element up by numid, as the kernel does when the numid
// is not zero.
func (c *fakeCard) find(id ctlElemID) (*fakeElement, error) {
	for _, element := range c.elements {
		if element.id.NumID == id.NumID {
			return element, nil
		}
	}
	return nil, unix.ENOENT
}

func (c *fakeCard) info(info *ctlElemInfo) error {
	element, err := c.find(info.ID)
	if err != nil {
		return err
	}
	if element.infoFails {
		return unix.EIO
	}
	info.ID = element.id
	info.Type = element.kind
	info.Access = element.access
	info.Count = element.channels
	switch element.kind {
	case ctlElemTypeInteger:
		binary.NativeEndian.PutUint64(info.Value[infoIntegerMin:], uint64(element.min))
		binary.NativeEndian.PutUint64(info.Value[infoIntegerMax:], uint64(element.max))
	case ctlElemTypeEnumerated:
		item := binary.NativeEndian.Uint32(info.Value[infoEnumeratedItem:])
		if int(item) >= len(element.items) {
			return unix.EINVAL
		}
		binary.NativeEndian.PutUint32(info.Value[infoEnumeratedItems:], uint32(len(element.items)))
		clear(info.Value[infoEnumeratedName : infoEnumeratedName+enumeratedNameSize])
		copy(info.Value[infoEnumeratedName:], element.items[item])
	case ctlElemTypeBytes:
		info.Count = uint32(len(element.value))
	}
	return nil
}

func (c *fakeCard) read(value *ctlElemValue) error {
	element, err := c.find(value.ID)
	if err != nil {
		return err
	}
	value.ID = element.id
	copy(value.Value[:], element.value)
	return nil
}

// write stores the value and, when the value changed, queues an event
// for a subscriber, as snd_ctl_elem_write does.
func (c *fakeCard) write(value *ctlElemValue) error {
	element, err := c.find(value.ID)
	if err != nil {
		return err
	}
	if element.access&ctlAccessWrite == 0 {
		return unix.EPERM
	}
	written := value.Value[:len(element.value)]
	if string(written) == string(element.value) {
		return nil
	}
	copy(element.value, written)
	if !c.subscribed {
		return nil
	}
	event := ctlEvent{Mask: ctlEventMaskValue, ID: element.id}
	_, err = c.events.Write(unsafe.Slice((*byte)(unsafe.Pointer(&event)), ctlEventSize))
	return err
}

func (c *fakeCard) readTLV(buffer *[2 + tlvPayloadWords]uint32) error {
	element, err := c.find(ctlElemID{NumID: buffer[0]})
	if err != nil {
		return err
	}
	if element.access&ctlAccessTLVRead == 0 {
		return unix.ENXIO
	}
	copy(buffer[2:], element.tlv)
	return nil
}
