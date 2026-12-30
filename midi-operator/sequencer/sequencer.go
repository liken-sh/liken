// Package sequencer talks to the ALSA sequencer, the kernel's MIDI
// router, through /dev/snd/seq. It lists the ports, makes and removes
// connections between them, says when any of that changed, silences
// an instrument, and exchanges System Exclusive messages with it. It also
// hears clocks. No note passes through it.
//
// Statements about the kernel are from Linux 7.3.9, under
// sound/core/seq unless a comment names another place.
package sequencer

import (
	"fmt"
	"sync"
	"unsafe"
)

const clientName = "liken midi-operator"

// longestQueue is SNDRV_SEQ_MAX_CLIENT_EVENTS.
const longestQueue = 2000

// Sequencer is one client of the router. Its methods are safe to call
// from several goroutines, but the kernel runs one request of a client
// at a time (the client's ioctl_mutex). So while Disconnect or Silence
// waits for a cable, the other methods wait too.
type Sequencer struct {
	device device

	// Silence makes a temporary connection from own. It must never
	// take down a subscription that SysEx still needs.
	own      Address
	sysex    Address
	messages chan Message

	// clock is the port that hears the clocks, and ticks has what came.
	clock Address
	ticks chan Tick

	silencing sync.Mutex

	changes chan struct{}
	stopped chan struct{}
	failure error
}

// Open joins the router at path, which is /dev/snd/seq on a real
// machine. It has subscribed to the router's announcements when it
// returns, so a caller that lists the ports after Open misses nothing.
func Open(path string) (*Sequencer, error) {
	device, err := openNode(path)
	if err != nil {
		return nil, fmt.Errorf("opening the MIDI sequencer %s: %w", path, err)
	}
	s, err := join(device)
	if err != nil {
		device.close()
		return nil, fmt.Errorf("joining the MIDI sequencer %s: %w", path, err)
	}
	return s, nil
}

func join(device device) (*Sequencer, error) {
	var version int32
	if err := device.ioctl(ioctlProtocolVersion, unsafe.Pointer(&version)); err != nil {
		return nil, fmt.Errorf("reading the protocol version: %w", err)
	}
	if err := checkVersion(version); err != nil {
		return nil, err
	}

	var client int32
	if err := device.ioctl(ioctlClientID, unsafe.Pointer(&client)); err != nil {
		return nil, fmt.Errorf("reading the client number: %w", err)
	}
	info := clientInfo{client: client}
	if err := device.ioctl(ioctlGetClientInfo, unsafe.Pointer(&info)); err != nil {
		return nil, fmt.Errorf("reading client %d: %w", client, err)
	}
	info.name = [nameLength]byte{}
	copy(info.name[:], clientName)
	// Any program can send events to any port that takes them. The filter
	// keeps notes and other traffic out of the client's queue.
	info.filter |= filterUseEvent
	info.eventFilter = eventFilter()
	if err := device.ioctl(ioctlSetClientInfo, unsafe.Pointer(&info)); err != nil {
		return nil, fmt.Errorf("naming client %d: %w", client, err)
	}

	own, err := privatePort(device, uint8(client), clientName)
	if err != nil {
		return nil, err
	}
	sysex, err := privatePort(device, uint8(client), clientName+" SysEx")
	if err != nil {
		return nil, err
	}

	clock, err := privatePort(device, uint8(client), clientName+" clock")
	if err != nil {
		return nil, err
	}
	// When the queue of a subscriber is full, the kernel holds up the
	// sender after each event (snd_virmidi_output_trigger in
	// seq_virmidi.c). A pod that stands still for a moment must not delay a
	// beat, so the queue is the longest that the kernel allows.
	pool := clientPool{client: client, inputPool: longestQueue}
	if err := device.ioctl(ioctlSetClientPool, unsafe.Pointer(&pool)); err != nil {
		return nil, fmt.Errorf("setting the queue of client %d: %w", client, err)
	}

	s := &Sequencer{
		device:   device,
		own:      own,
		sysex:    sysex,
		messages: make(chan Message, 65),
		clock:    clock,
		ticks:    make(chan Tick, longestQueue),
		changes:  make(chan struct{}, 1),
		stopped:  make(chan struct{}),
	}
	announce := Address{Client: systemClient, Port: systemAnnouncePort}
	if err := s.subscribe(announce, s.own); err != nil {
		return nil, fmt.Errorf("subscribing to the announcements: %w", err)
	}
	go s.listen()
	return s, nil
}

// The kernel delivers events only to a port with CapWrite. Without the
// two subscription bits, no other program can connect this port.
func privatePort(device device, client uint8, name string) (Address, error) {
	port := portInfo{
		address:    Address{Client: client},
		capability: uint32(CapRead | CapWrite | CapDuplex | CapNoExport),
		kind:       uint32(TypeApplication),
	}
	copy(port.name[:], name)
	if err := device.ioctl(ioctlCreatePort, unsafe.Pointer(&port)); err != nil {
		return Address{}, fmt.Errorf("creating MIDI port %q: %w", name, err)
	}
	return port.address, nil
}

// checkVersion applies the kernel's own rule, SNDRV_PROTOCOL_INCOMPATIBLE:
// the major and minor numbers must match, and the last may differ.
func checkVersion(version int32) error {
	if version>>8 != protocolVersion>>8 {
		return fmt.Errorf("the kernel has version %d.%d.%d of the protocol, and this program needs 1.0",
			version>>16&0xffff, version>>8&0xff, version&0xff)
	}
	return nil
}

// Close leaves the router and waits for the end of the goroutine that
// reads the events. The connections between other ports stay.
func (s *Sequencer) Close() error {
	err := s.device.close()
	<-s.stopped
	return err
}

func text(name [nameLength]byte) string {
	for i, b := range name {
		if b == 0 {
			return string(name[:i])
		}
	}
	return string(name[:])
}
