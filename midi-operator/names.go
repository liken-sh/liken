package main

// The name of a MidiPort comes from the identity of the hardware, so a
// device that you unplug and plug in again gets the names that it had.
// The parts are the machine, the bus, the vendor, the product, the
// serial, the port's number, and the direction:
//
//	stage-usb-1397-00d4-0123-port-1-destination
//
// A device with no serial has its USB location in that place, because
// two identical keyboards differ in nothing else.

import (
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"strings"
)

const (
	// longestLabel is the limit of a DNS label. An object's name can be
	// longer, but a DRA device's can't, and the two will be the same name.
	// So a name over it has a hash of the serial in place of the serial.
	longestLabel = 63

	// longestName is the limit of an object's name.
	longestName = 253
)

// deviceName returns the part of the name that all the ports of a device
// have in common. unique is the serial or the location.
func deviceName(machine string, d hardware, unique string) string {
	var parts []string
	for _, part := range []string{machine, d.bus, d.vendor, d.product, unique} {
		if part = slug(part); part != "" {
			parts = append(parts, part)
		}
	}
	return strings.Join(parts, "-")
}

// nameDevice returns the name of a device that no name in taken has.
// Some makers give every unit the same serial, so the second such device
// on a machine is named by its location, like one with no serial.
func nameDevice(machine string, d hardware, taken map[string]bool) string {
	unique := slug(d.serial)
	if longest := len(deviceName(machine, d, unique) + portSuffix(16, destination)); longest > longestLabel {
		unique = hashOf(d.serial)
	}
	if name := deviceName(machine, d, unique); slug(d.serial) != "" && !taken[name] {
		return name
	}
	return deviceName(machine, d, d.location)
}

// hashOf returns the first eight hex digits of the SHA-256 of a text.
func hashOf(text string) string {
	sum := sha256.Sum256([]byte(text))
	return hex.EncodeToString(sum[:])[:8]
}

// clockPort is the name of one direction of a MidiClock. The CRD limits
// the name of a MidiClock, so this one fits a DNS label.
func clockPort(machine, clock string, way direction) string {
	return slug(machine) + "-clock-" + clock + programSuffix(way)
}

// sequencerPort is the name of a Sequencer's output. A name and a
// namespace can have dashes, so music/drums-a and music-drums/a differ
// only in the hash of the two.
func sequencerPort(machine, namespace, name string) string {
	const prefix = "sequencer-"
	unique := "-" + hashOf(namespace+"/"+name) + programSuffix(source)
	readable := namespace + "-" + name
	if longest := longestLabel - len(prefix) - len(unique); len(readable) > longest {
		readable = strings.TrimRight(readable[:longest], "-")
	}
	return slug(machine) + "-" + prefix + readable + unique
}

func programSuffix(way direction) string { return "-" + strings.ToLower(string(way)) }

func portSuffix(number int, way direction) string {
	return fmt.Sprintf("-port-%d-%s", number, strings.ToLower(string(way)))
}

// deviceOf returns the value of the attribute device, which is the same
// for every port of one instrument.
func deviceOf(port midiPort) string {
	if port.Status.ofProgram() {
		return strings.TrimSuffix(port.Metadata.Name, programSuffix(port.Status.Direction))
	}
	return strings.TrimSuffix(port.Metadata.Name, portSuffix(port.Status.Port, port.Status.Direction))
}

// slug turns one part of an identity into part of an object's name:
// lowercase letters and digits, with one dash for each run of other
// characters, and none at either end.
func slug(value string) string {
	return strings.Join(strings.FieldsFunc(strings.ToLower(value), func(r rune) bool {
		return (r < 'a' || r > 'z') && (r < '0' || r > '9')
	}), "-")
}
