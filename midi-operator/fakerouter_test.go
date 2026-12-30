package main

// A fake of one machine's MIDI router, with the sysfs tree of the
// devices that are plugged into the machine. It behaves as the kernel
// does: a port that goes takes its connections with it, and a
// destination whose raw MIDI a pod has open refuses the router.

import (
	"cmp"
	"context"
	"fmt"
	"maps"
	"os"
	"path/filepath"
	"slices"
	"sync"
	"testing"
	"time"

	"golang.org/x/sys/unix"

	"github.com/liken-sh/liken/midi-operator/sequencer"
)

const (
	fromMachine = sequencer.CapRead | sequencer.CapSubsRead
	toMachine   = sequencer.CapWrite | sequencer.CapSubsWrite
)

// usbInstrument is a USB device with MIDI ports.
type usbInstrument struct {
	vendor, product, serial, name string
	ports                         int
	capabilities                  sequencer.Capability
}

var (
	keyboard    = usbInstrument{vendor: "09e8", product: "0049", name: "MPK mini 3", ports: 1, capabilities: fromMachine | toMachine}
	synthesizer = usbInstrument{vendor: "1397", product: "00d4", serial: "0123", name: "XR18", ports: 1, capabilities: fromMachine | toMachine}
	eightJacks  = usbInstrument{vendor: "0763", product: "2011", name: "MIDISPORT 8x8", ports: 8, capabilities: fromMachine | toMachine}
)

type fakeRouter struct {
	sysfs      string
	changes    chan struct{}
	messages   chan sequencer.Message
	ticks      chan sequencer.Tick
	instrument *jv2080

	mu          sync.Mutex
	ports       map[sequencer.Address]sequencer.Port
	connections map[sequencer.Connection]bool
	// busy has the destinations whose raw MIDI a pod has open.
	busy map[sequencer.Address]bool
	// done has each change that the operator made, in order.
	done []string
	// broken fails the next silences.
	broken int
	// slow is how long each message takes.
	slow time.Duration
	// stuck fails every disconnection.
	stuck   bool
	failure error
}

func newFakeRouter(t *testing.T) *fakeRouter {
	return &fakeRouter{
		messages: make(chan sequencer.Message, 64), ticks: make(chan sequencer.Tick, 64), sysfs: t.TempDir(), changes: make(chan struct{}, 1),
		ports: map[sequencer.Address]sequencer.Port{}, connections: map[sequencer.Connection]bool{}, busy: map[sequencer.Address]bool{},
	}
}

// cdi is the machine's directory of CDI files.
func (r *fakeRouter) cdi() string { return filepath.Join(r.sysfs, "cdi") }

func (r *fakeRouter) announce() {
	select {
	case r.changes <- struct{}{}:
	default:
	}
}

// clientOf is the number that the kernel gives the client of a card.
func clientOf(card int) uint8 { return uint8(16 + 4*card) }

func link2(from, to sequencer.Address) string { return fmt.Sprintf("%s %s", from, to) }

func must(t *testing.T, err error) {
	t.Helper()
	if err != nil {
		t.Fatal(err)
	}
}

// writeCard writes the sysfs tree of a sound card on a bus, and returns
// the directory of its device.
func writeCard(t *testing.T, sysfs string, card int, device, bus, driver string) string {
	t.Helper()
	path := filepath.Join(sysfs, "devices", device)
	class := filepath.Join(sysfs, "class", "sound", fmt.Sprintf("card%d", card))
	must(t, os.MkdirAll(path, 0o755))
	must(t, os.MkdirAll(class, 0o755))
	must(t, os.Symlink(path, filepath.Join(class, "device")))
	must(t, os.Symlink(filepath.Join(sysfs, "bus", bus), filepath.Join(path, "subsystem")))
	must(t, os.Symlink(filepath.Join(sysfs, "bus", bus, "drivers", driver), filepath.Join(path, "driver")))
	return path
}

func writeValues(t *testing.T, path string, values map[string]string) {
	t.Helper()
	for name, value := range values {
		if value != "" {
			must(t, os.WriteFile(filepath.Join(path, name), []byte(value+"\n"), 0o644))
		}
	}
}

// plug connects a USB device to a USB port of the machine, as a card.
func (r *fakeRouter) plug(t *testing.T, card int, location string, device usbInstrument) {
	t.Helper()
	usb := filepath.Join("usb", location)
	writeCard(t, r.sysfs, card, filepath.Join(usb, location+":1.0"), "usb", "snd-usb-audio")
	writeValues(t, filepath.Join(r.sysfs, "devices", usb), map[string]string{
		"idVendor": device.vendor, "idProduct": device.product, "serial": device.serial, "product": device.name,
	})
	r.addPorts(card, device.name, device.ports, device.capabilities, sequencer.TypeHardware|sequencer.TypePort)
}

func (r *fakeRouter) addPorts(card int, name string, count int, capabilities sequencer.Capability, kind sequencer.PortType) {
	r.mu.Lock()
	defer r.mu.Unlock()
	for number := range count {
		r.addPort(card, uint8(number), name, fmt.Sprintf("%s MIDI %d", name, number+1), capabilities, kind)
	}
	r.announce()
}

// addPort adds a port of a card. The kernel keeps 32 port numbers for
// each raw MIDI device of the card. The caller holds mu.
func (r *fakeRouter) addPort(card int, number uint8, client, name string, capabilities sequencer.Capability, kind sequencer.PortType) {
	at := sequencer.Address{Client: clientOf(card), Port: number}
	r.ports[at] = sequencer.Port{
		Address: at, ClientName: client, Name: name,
		ClientType: sequencer.KernelClient, Card: card, Capabilities: capabilities, Type: kind,
		Raw: &sequencer.RawDevice{Device: int(number) / 32, Subdevice: int(number) % 32},
	}
}

// addCables adds a card of snd_virmidi. Each of its raw MIDI devices is a
// client of its own, with one port.
func (r *fakeRouter) addCables(t *testing.T, card, count int) {
	t.Helper()
	writeCard(t, r.sysfs, card, fmt.Sprintf("platform/snd_virmidi.%d", card), "platform", virtualCableDriver)
	r.mu.Lock()
	defer r.mu.Unlock()
	for number := range count {
		at := cableAt(card, number)
		name := fmt.Sprintf("Virtual Raw MIDI %d-%d", card, number)
		r.ports[at] = sequencer.Port{
			Address: at, ClientName: name, Name: "VirMIDI", ClientType: sequencer.KernelClient, Card: card,
			Capabilities: fromMachine | toMachine, Type: sequencer.TypeSoftware,
			Raw: &sequencer.RawDevice{Device: number, Subdevice: sequencer.AnySubdevice},
		}
	}
	r.announce()
}

func cableAt(card, device int) sequencer.Address {
	return sequencer.Address{Client: clientOf(card) + uint8(device)}
}

// removeCables takes a card of snd_virmidi away, as a restart of the
// machine does when the cards get other numbers.
func (r *fakeRouter) removeCables(t *testing.T, card int) {
	t.Helper()
	must(t, os.RemoveAll(filepath.Join(r.sysfs, "class", "sound", fmt.Sprintf("card%d", card))))
	r.mu.Lock()
	defer r.mu.Unlock()
	r.forget(card)
}

func (r *fakeRouter) unplug(t *testing.T, card int) {
	t.Helper()
	class := filepath.Join(r.sysfs, "class", "sound", fmt.Sprintf("card%d", card))
	path, err := filepath.EvalSymlinks(filepath.Join(class, "device"))
	must(t, err)
	must(t, os.RemoveAll(filepath.Dir(path)))
	must(t, os.RemoveAll(class))
	r.mu.Lock()
	defer r.mu.Unlock()
	r.forget(card)
	r.announce()
}

// forget removes the clients of a card. The caller holds mu.
func (r *fakeRouter) forget(card int) {
	gone := func(at sequencer.Address) bool { return at.Client >= clientOf(card) && at.Client < clientOf(card+1) }
	maps.DeleteFunc(r.ports, func(at sequencer.Address, _ sequencer.Port) bool { return gone(at) })
	maps.DeleteFunc(r.connections, func(c sequencer.Connection, _ bool) bool { return gone(c.From) || gone(c.To) })
}

// join makes a connection as another program would.
func (r *fakeRouter) join(from, to sequencer.Address) {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.connections[sequencer.Connection{From: from, To: to}] = true
	r.announce()
}

func (r *fakeRouter) setBusy(at sequencer.Address, busy bool) {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.busy[at] = busy
}

func (r *fakeRouter) setStuck(stuck bool) {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.stuck = stuck
}

func (r *fakeRouter) Ports(context.Context) ([]sequencer.Port, error) {
	r.mu.Lock()
	defer r.mu.Unlock()
	return slices.Collect(maps.Values(r.ports)), nil
}

func (r *fakeRouter) Connections(context.Context) ([]sequencer.Connection, error) {
	r.mu.Lock()
	defer r.mu.Unlock()
	var public []sequencer.Connection
	for c := range r.connections {
		if !r.private(c.From, c.To) {
			public = append(public, c)
		}
	}
	return public, nil
}

func (r *fakeRouter) Connect(from, to sequencer.Address) error {
	r.mu.Lock()
	defer r.mu.Unlock()
	if r.busy[to] {
		return fmt.Errorf("connecting MIDI port %s to %s: %w: %w", from, to, sequencer.ErrBusy, unix.EAGAIN)
	}
	r.connections[sequencer.Connection{From: from, To: to}] = true
	if r.private(from, to) {
		return nil
	}
	r.done = append(r.done, "connect "+link2(from, to))
	r.announce()
	return nil
}

func (r *fakeRouter) Disconnect(from, to sequencer.Address) error {
	r.mu.Lock()
	defer r.mu.Unlock()
	if r.stuck {
		return unix.EPERM
	}
	delete(r.connections, sequencer.Connection{From: from, To: to})
	if r.private(from, to) {
		return nil
	}
	r.done = append(r.done, "disconnect "+link2(from, to))
	r.announce()
	return nil
}

func (r *fakeRouter) Silence(_ context.Context, at sequencer.Address, channels ...int) error {
	r.mu.Lock()
	defer r.mu.Unlock()
	if r.broken > 0 {
		r.broken--
		return unix.EIO
	}
	line := "silence " + at.String()
	if len(channels) > 0 {
		line += fmt.Sprintf(" %d", channels)
	}
	r.done = append(r.done, line)
	return nil
}

func (r *fakeRouter) setSlow(slow time.Duration) {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.slow = slow
}

func (r *fakeRouter) Send(_ context.Context, at sequencer.Address, message []byte) error {
	r.mu.Lock()
	slow := r.slow
	r.mu.Unlock()
	time.Sleep(slow)
	r.mu.Lock()
	defer r.mu.Unlock()
	r.done = append(r.done, fmt.Sprintf("send %x %s", message, at))
	return nil
}

func (r *fakeRouter) ClockPort() sequencer.Address { return sequencer.Address{Client: 128, Port: 2} }
func (r *fakeRouter) Ticks() <-chan sequencer.Tick { return r.ticks }

// private reports whether a connection is one of the operator's own ports.
func (r *fakeRouter) private(from, to sequencer.Address) bool {
	return from == r.SysExPort() || to == r.SysExPort() || to == r.ClockPort()
}

func (r *fakeRouter) Changes() <-chan struct{} { return r.changes }

func (r *fakeRouter) Err() error { return r.failure }

// connected returns the connections, sorted.
func (r *fakeRouter) connected() []string {
	r.mu.Lock()
	defer r.mu.Unlock()
	all := []string{}
	for c := range r.connections {
		if !r.private(c.From, c.To) {
			all = append(all, link2(c.From, c.To))
		}
	}
	slices.SortFunc(all, cmp.Compare[string])
	return all
}

// take returns what the operator did since the last call.
func (r *fakeRouter) take() []string {
	r.mu.Lock()
	defer r.mu.Unlock()
	done := r.done
	r.done = nil
	return done
}

func (r *fakeRouter) SysExPort() sequencer.Address       { return sequencer.Address{Client: 128, Port: 1} }
func (r *fakeRouter) Messages() <-chan sequencer.Message { return r.messages }
func (r *fakeRouter) SendSysEx(to sequencer.Address, data []byte) error {
	r.mu.Lock()
	defer r.mu.Unlock()
	if !r.connections[sequencer.Connection{From: r.SysExPort(), To: to}] {
		return unix.ENODEV
	}
	if j := r.instrument; j != nil && to == rackAddress {
		if data[1] != 0x41 || data[4] != 0x12 {
			if !r.connections[sequencer.Connection{From: rackAddress, To: r.SysExPort()}] {
				return unix.ENODEV
			}
		}
		j.answer(data)
	}
	return nil
}
