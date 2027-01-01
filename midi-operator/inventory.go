package main

// The inventory is the ports of this machine as the router and sysfs
// have them now: the hardware's, under the names of their MidiPorts, and
// the virtual cables that claims use.

import (
	"cmp"
	"context"
	"errors"
	"fmt"
	"maps"
	"slices"

	"github.com/liken-sh/liken/midi-operator/sequencer"
)

// router is the kernel's MIDI router, which *sequencer.Sequencer
// reaches. Tests give the node a fake.
type router interface {
	// Ports and Connections list what the router has now, without the
	// ports of this program.
	Ports(ctx context.Context) ([]sequencer.Port, error)
	Connections(ctx context.Context) ([]sequencer.Connection, error)

	Connect(from, to sequencer.Address) error
	Disconnect(from, to sequencer.Address) error

	// Silence ends the notes of a destination on the given channels, from
	// 1 to 16, or on every channel when none is given.
	Silence(ctx context.Context, destination sequencer.Address, channels ...int) error
	// Send sends a System Real-Time message, a Program Change, or a Control
	// Change.
	Send(ctx context.Context, destination sequencer.Address, message []byte) error

	// The private port takes only System Exclusive messages. Its
	// subscriptions are outside the inventory of jacks and cables.
	SysExPort() sequencer.Address
	SendSysEx(to sequencer.Address, data []byte) error
	Messages() <-chan sequencer.Message

	// The clock port hears the clocks that are connected to it. Its
	// connections are outside the inventory too.
	ClockPort() sequencer.Address
	Ticks() <-chan sequencer.Tick

	// Changes receives a value after a port or a connection came or went.
	// It closes when the router can no longer be read, and Err says why.
	Changes() <-chan struct{}
	Err() error
}

// jack is one direction of one port of the router.
type jack struct {
	address sequencer.Address
	status  midiPortStatus
}

// cable is one virtual cable: a raw MIDI device of a snd_virmidi card.
// What a program writes to the raw device comes out of the cable's port
// in the router, and what the port receives, the program reads.
type cable struct {
	Card   int `json:"card"`
	Device int `json:"device"`
}

const cablePrefix = "cable "

// String is the cable's name. It has a space, which the name of a
// MidiPort can't have.
func (c cable) String() string { return fmt.Sprintf("%s%d-%d", cablePrefix, c.Card, c.Device) }
func (c cable) end() end       { return end(c.String()) }

// node is the raw MIDI device of the cable, and control the control node
// of its card.
func (c cable) node() string    { return fmt.Sprintf("/dev/snd/midiC%dD%d", c.Card, c.Device) }
func (c cable) control() string { return fmt.Sprintf("/dev/snd/controlC%d", c.Card) }

// inventory has the jacks of the machine by the names of their
// MidiPorts, and the cables.
type inventory struct {
	jacks  map[string]jack
	cables map[cable]sequencer.Address

	// ends has the address of each jack and each cable. A
	// jack is only in the map of its direction, and a cable is in both.
	ends map[direction]map[end]sequencer.Address

	// programs has the name of the program behind each port of one. This
	// program's own ports aren't there.
	programs map[sequencer.Address]string
}

// readInventory lists the ports of the machine's hardware and the
// virtual cables, and leaves out the ports of programs. skipped says why
// it left out any other card.
func readInventory(ctx context.Context, r router, machine, sysfs string) (found inventory, skipped []string, err error) {
	ports, err := r.Ports(ctx)
	if err != nil {
		return inventory{}, nil, err
	}
	// The kernel gives a new card the lowest free number, so of two
	// devices with one serial, the one that was there first usually keeps
	// the name with the serial.
	slices.SortFunc(ports, func(a, b sequencer.Port) int {
		return cmp.Or(cmp.Compare(a.Card, b.Card), cmp.Compare(a.Address.Client, b.Address.Client), cmp.Compare(a.Address.Port, b.Address.Port))
	})
	cards, programs := map[int][]sequencer.Port{}, map[sequencer.Address]string{}
	for _, port := range ports {
		if port.ClientType == sequencer.UserClient {
			programs[port.Address] = port.ClientName
		}
		if port.ClientType == sequencer.KernelClient && port.Card != sequencer.NoCard {
			cards[port.Card] = append(cards[port.Card], port)
		}
	}
	taken := map[string]bool{}
	found = inventory{
		jacks: map[string]jack{}, cables: map[cable]sequencer.Address{}, programs: programs,
		ends: map[direction]map[end]sequencer.Address{source: {}, destination: {}},
	}
	for _, number := range slices.Sorted(maps.Keys(cards)) {
		identity, err := readDevice(sysfs, number)
		switch {
		case errors.Is(err, errVirtualCable):
			found.addCables(cards[number])
			continue
		case err != nil:
			skipped = append(skipped, err.Error())
			continue
		}
		name := nameDevice(machine, identity, taken)
		taken[name] = true
		skipped = append(skipped, found.addJacks(cards[number], machine, name, identity)...)
	}
	return found, skipped, nil
}

func (i inventory) addCables(ports []sequencer.Port) {
	for _, port := range ports {
		if port.Raw == nil {
			continue
		}
		c := cable{port.Card, port.Raw.Device}
		i.cables[c] = port.Address
		i.ends[source][c.end()], i.ends[destination][c.end()] = port.Address, port.Address
	}
}

// addJacks adds the ports of one card. It returns why it left any out.
func (i inventory) addJacks(ports []sequencer.Port, machine, device string, identity hardware) (skipped []string) {
	numbers := numberPorts(ports)
	for at, port := range ports {
		for way, serves := range map[direction]bool{source: port.IsSource(), destination: port.IsDestination()} {
			if !serves {
				continue
			}
			name := device + portSuffix(numbers[at], way)
			if len(name) > longestName {
				skipped = append(skipped, fmt.Sprintf("the name %s is %d characters, and a name has at most %d", name, len(name), longestName))
				continue
			}
			i.jacks[name] = jack{address: port.Address, status: midiPortStatus{
				Node: machine, Direction: way, Port: numbers[at], PortName: port.Name,
				DeviceName: cmp.Or(identity.name, port.ClientName),
				Vendor:     identity.vendor, Product: identity.product, Serial: identity.serial, Location: identity.location,
			}}
			i.ends[way][end(name)] = port.Address
		}
	}
	return skipped
}

// numberPorts numbers the ports of one card from 1, in their order. A
// card can have several raw MIDI devices, whose port numbers in the
// kernel are 32 apart, and the count goes on from one to the next.
//
// When a card goes, its ports go one at a time. A port's number comes from
// its place on its raw device, so it doesn't change with each one that
// goes before it.
func numberPorts(ports []sequencer.Port) []int {
	size := map[int]int{}
	for _, port := range ports {
		if port.Raw != nil {
			size[port.Raw.Device] = max(size[port.Raw.Device], port.Raw.Subdevice+1)
		}
	}
	numbers := make([]int, len(ports))
	for at, port := range ports {
		if port.Raw == nil {
			// The groups of a MIDI 2.0 device have no raw device.
			numbers[at] = at + 1
			continue
		}
		numbers[at] = port.Raw.Subdevice + 1
		for device, count := range size {
			if device < port.Raw.Device {
				numbers[at] += count
			}
		}
	}
	return numbers
}

// links returns the connections of the router whose two ends are in the
// inventory. So a connection of this program or of another one is never
// one of them. foreign has the programs that read a cable.
func (i inventory) links(ctx context.Context, r router) (links map[link]bool, foreign []foreignReader, err error) {
	connections, err := r.Connections(ctx)
	if err != nil {
		return nil, nil, err
	}
	at := map[direction]map[sequencer.Address]end{source: {}, destination: {}}
	for way, ends := range i.ends {
		for each, address := range ends {
			at[way][address] = each
		}
	}
	links = map[link]bool{}
	for _, connection := range connections {
		from, hasFrom := at[source][connection.From]
		to, hasTo := at[destination][connection.To]
		if hasFrom && hasTo {
			links[link{from, to}] = true
		}
		if program, is := i.programs[connection.To]; is && hasFrom && from.isCable() {
			foreign = append(foreign, foreignReader{from, connection.To, program})
		}
	}
	return links, foreign, nil
}

// has reports whether both ends of a link are there and go the right
// way.
func (i inventory) has(l link) bool {
	_, from := i.ends[source][l.from]
	_, to := i.ends[destination][l.to]
	return from && to
}

// address returns the two ends of a link that the inventory has.
func (i inventory) address(l link) (from, to sequencer.Address) {
	return i.ends[source][l.from], i.ends[destination][l.to]
}

// cards returns the numbers of the cards that have cables, in order.
func (i inventory) cards() []int {
	numbers := map[int]bool{}
	for c := range i.cables {
		numbers[c.Card] = true
	}
	return slices.Sorted(maps.Keys(numbers))
}

// programCards returns the cards that serve the claims for a MidiClock or
// for the port of a Sequencer. It's every card but the first, whose cables
// stay for the claims of recordings and of people.
func (i inventory) programCards() []int {
	cards := i.cards()
	return cards[min(1, len(cards)):]
}

func (i inventory) hasCable(c cable) bool {
	_, there := i.cables[c]
	return there
}
