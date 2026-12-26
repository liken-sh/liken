package main

// Reading what a sound card is from sysfs. The router gives only the
// number of a port's card, and that number can change at each plug.

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
)

// errVirtualCable marks a card of snd_virmidi. Its ports are the cables
// that pods will claim, and no MidiPort stands for one.
var errVirtualCable = errors.New("the card is a virtual cable")

const virtualCableDriver = "snd_virmidi"

// hardware is what is behind a sound card. A field that the device
// doesn't report is empty.
type hardware struct {
	// bus is usb or pci.
	bus     string
	vendor  string
	product string
	serial  string
	name    string

	// location is where the device is plugged in: the path of its USB
	// port, such as 3-9, or its PCI address.
	location string
}

// readDevice finds the device of a sound card.
// /sys/class/sound/card<N>/device is a chain of symbolic links that ends
// at the USB interface or the PCI function that the card is bound to.
func readDevice(sysfs string, card int) (hardware, error) {
	path, err := filepath.EvalSymlinks(fmt.Sprintf("%s/class/sound/card%d/device", sysfs, card))
	if err != nil {
		return hardware{}, fmt.Errorf("finding the device of sound card %d: %w", card, err)
	}
	if linkName(path, "driver") == virtualCableDriver {
		return hardware{}, errVirtualCable
	}
	switch bus := linkName(path, "subsystem"); bus {
	case "usb":
		usb, err := usbDevice(path)
		if err != nil {
			return hardware{}, fmt.Errorf("finding the USB device of sound card %d: %w", card, err)
		}
		return hardware{
			bus: bus, location: filepath.Base(usb),
			vendor: attribute(usb, "idVendor"), product: attribute(usb, "idProduct"),
			serial: attribute(usb, "serial"), name: attribute(usb, "product"),
		}, nil
	case "pci":
		return hardware{
			bus: bus, location: filepath.Base(path),
			vendor:  strings.TrimPrefix(attribute(path, "vendor"), "0x"),
			product: strings.TrimPrefix(attribute(path, "device"), "0x"),
		}, nil
	default:
		return hardware{}, fmt.Errorf("sound card %d is on the bus %q, and only USB and PCI cards are supported", card, bus)
	}
}

// usbDevice returns the USB device above an interface. A card binds to
// an interface, such as 3-9:1.0, and the identity is on the device, 3-9.
// Only a device has an idVendor.
func usbDevice(path string) (string, error) {
	for at := path; at != filepath.Dir(at); at = filepath.Dir(at) {
		if _, err := os.Stat(filepath.Join(at, "idVendor")); err == nil {
			return at, nil
		}
	}
	return "", fmt.Errorf("no directory above %s has an idVendor", path)
}

// linkName returns the last part of where a symbolic link points, which
// is the name of a device's driver or bus.
func linkName(path, link string) string {
	target, err := os.Readlink(filepath.Join(path, link))
	if err != nil {
		return ""
	}
	return filepath.Base(target)
}

// attribute reads one value of a device. A device with no serial has no
// file for it.
func attribute(path, name string) string {
	raw, err := os.ReadFile(filepath.Join(path, name))
	if err != nil {
		return ""
	}
	return strings.TrimSpace(string(raw))
}
