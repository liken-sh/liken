package sequencer

import (
	"fmt"
	"strings"
)

// AnySubdevice is the Subdevice of a virtual port. snd_virmidi gives all
// the subdevices of a device one port in the router, and that port
// reaches every one that is open.
const AnySubdevice = -1

// RawDevice is the raw MIDI device behind a port. Device 0 of card 2 is
// /dev/snd/midiC2D0.
type RawDevice struct {
	Device    int
	Subdevice int
}

const (
	// maxRawDevices is SNDRV_RAWMIDI_DEVICES, the most raw MIDI devices
	// that a card can have.
	maxRawDevices = 8

	// portsPerRawDevice is how many port numbers seq_midi.c keeps for each
	// raw MIDI device.
	portsPerRawDevice = 256 / maxRawDevices

	// The clients of a card have fixed numbers, from
	// snd_seq_create_kernel_client in seq_clientmgr.c: 4 for each card,
	// from 16 up to 127. Cards from 28 on get any free number.
	firstCardClient  = 16
	clientsPerCard   = 4
	firstFreeClient  = 128
	cardsWithClients = (firstFreeClient - firstCardClient) / clientsPerCard
)

// rawDevice works out the raw MIDI device from the numbers and the name
// that the kernel gave the port, because the router doesn't report it.
// The caller has already left out MIDI 2.0 clients, whose ports are
// groups of one endpoint and are numbered another way (seq_ump_client.c).
func rawDevice(port Port) *RawDevice {
	if port.ClientType != KernelClient || port.Card < 0 {
		return nil
	}
	if port.Type.Has(TypeSoftware) {
		return virtualDevice(port)
	}
	if !port.Type.Has(TypeHardware) {
		return nil
	}
	// snd_seq_midisynth_probe makes one client for the whole card, at the
	// card's first number. The other clients of a card, such as the
	// synthesizer of an old sound card, have no raw MIDI behind them.
	first := firstCardClient + port.Card*clientsPerCard
	if port.Card < cardsWithClients && int(port.Address.Client) != first {
		return nil
	}
	number := int(port.Address.Port)
	return &RawDevice{Device: number / portsPerRawDevice, Subdevice: number % portsPerRawDevice}
}

// virtualDevice reads the device from the client's name, because
// snd_virmidi_dev_attach_seq makes a client for each device, and its one
// port is always number 0. The name is "<device name> <card>-<device>".
func virtualDevice(port Port) *RawDevice {
	suffix := port.ClientName[strings.LastIndex(port.ClientName, " ")+1:]
	for device := range maxRawDevices {
		if suffix == fmt.Sprintf("%d-%d", port.Card, device) {
			return &RawDevice{Device: device, Subdevice: AnySubdevice}
		}
	}
	return nil
}
