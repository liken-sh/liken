package sequencer

import (
	"context"
	"errors"
	"fmt"
	"unsafe"

	"golang.org/x/sys/unix"
)

// ClientType says who owns a client: a driver, or a program.
type ClientType int

const (
	UserClient   ClientType = clientTypeUser
	KernelClient ClientType = clientTypeKernel
)

func (t ClientType) String() string {
	switch t {
	case UserClient:
		return "user"
	case KernelClient:
		return "kernel"
	}
	return fmt.Sprintf("ClientType(%d)", int(t))
}

// Capability is the set of SNDRV_SEQ_PORT_CAP bits of a port.
type Capability uint32

const (
	CapRead      Capability = 1 << 0
	CapWrite     Capability = 1 << 1
	CapDuplex    Capability = 1 << 4
	CapSubsRead  Capability = 1 << 5
	CapSubsWrite Capability = 1 << 6
	CapNoExport  Capability = 1 << 7
)

// Has reports whether every bit of want is set.
func (c Capability) Has(want Capability) bool { return c&want == want }

// PortType is the set of SNDRV_SEQ_PORT_TYPE bits of a port.
type PortType uint32

const (
	TypeMIDIGeneric PortType = 1 << 1
	TypeHardware    PortType = 1 << 16
	TypeSoftware    PortType = 1 << 17
	TypeSynthesizer PortType = 1 << 18
	TypePort        PortType = 1 << 19
	TypeApplication PortType = 1 << 20
)

// Has reports whether every bit of want is set.
func (t PortType) Has(want PortType) bool { return t&want == want }

// NoCard is the Card of a port that belongs to no sound card.
const NoCard = -1

// Port is one port of one client of the router.
type Port struct {
	Address      Address
	ClientName   string
	Name         string
	ClientType   ClientType
	Card         int
	Capabilities Capability
	Type         PortType

	// Raw is the raw MIDI device behind the port, on the card that Card
	// names. It's nil when the port has none, or none that can be told.
	Raw *RawDevice
}

// IsSource reports whether another program can connect this port to a
// destination. It's the rule of check_subscription_permission.
func (p Port) IsSource() bool {
	return p.Capabilities.Has(CapRead|CapSubsRead) && !p.Capabilities.Has(CapNoExport)
}

// IsDestination reports whether another program can connect a source to
// this port.
func (p Port) IsDestination() bool {
	return p.Capabilities.Has(CapWrite|CapSubsWrite) && !p.Capabilities.Has(CapNoExport)
}

// Ports lists the ports of every client, except this one and the
// kernel's System client. A client that goes during the listing is left
// out, and its going is a change. The kernel leaves out the ports that a
// MIDI 2.0 device declares and doesn't use.
func (s *Sequencer) Ports(ctx context.Context) ([]Port, error) {
	var ports []Port
	client := clientInfo{client: systemClient}
	for {
		if err := ctx.Err(); err != nil {
			return nil, fmt.Errorf("listing the MIDI ports: %w", err)
		}
		err := s.device.ioctl(ioctlQueryNextClient, unsafe.Pointer(&client))
		if errors.Is(err, unix.ENOENT) {
			return ports, nil
		}
		if err != nil {
			return nil, fmt.Errorf("listing the MIDI clients after client %d: %w", client.client, err)
		}
		if uint8(client.client) == s.own.Client {
			continue
		}
		found, err := s.portsOf(client)
		if err != nil {
			return nil, err
		}
		ports = append(ports, found...)
	}
}

func (s *Sequencer) portsOf(client clientInfo) ([]Port, error) {
	var ports []Port
	// The kernel adds one to the port number before it looks. The number
	// is a byte, so 255 becomes 0, the first port.
	at := Address{Client: uint8(client.client), Port: 255}
	for {
		info := portInfo{address: at}
		err := s.device.ioctl(ioctlQueryNextPort, unsafe.Pointer(&info))
		if errors.Is(err, unix.ENOENT) || errors.Is(err, unix.ENXIO) {
			return ports, nil
		}
		if err != nil {
			return nil, fmt.Errorf("listing the ports of MIDI client %d after port %d: %w", at.Client, at.Port, err)
		}
		at = info.address
		ports = append(ports, describe(client, info))
	}
}

func describe(client clientInfo, info portInfo) Port {
	port := Port{
		Address:      info.address,
		ClientName:   text(client.name),
		Name:         text(info.name),
		ClientType:   ClientType(client.kind),
		Card:         int(client.card),
		Capabilities: Capability(info.capability),
		Type:         PortType(info.kind),
	}
	if client.midiVersion == 0 {
		port.Raw = rawDevice(port)
	}
	return port
}
