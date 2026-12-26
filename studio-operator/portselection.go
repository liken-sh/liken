package main

// Finding the MidiPort that a class and a selector describe, with the
// same rules as for a Source (selection.go).

import (
	"cmp"
	"context"
	"fmt"
	"slices"
	"strconv"

	resourceapi "k8s.io/api/resource/v1"

	"github.com/liken-sh/liken/studio-operator/studio"
)

// findPort returns the MidiPort that a claim with this class and selector
// gets.
func (f *finder) findPort(ctx context.Context, want studio.SourceSelector) (midiPort, *problem) {
	found, trouble := f.findDevice(ctx, want, midiDriver)
	if trouble != nil {
		return midiPort{}, trouble
	}
	port, exists := f.midi.portOf(found)
	if !exists {
		return midiPort{}, failed(reasonMidiPortNotFound, "The matching device is %s, which isn't a MidiPort that exists", found)
	}
	return port, nil
}

// selectorOf returns the class and selector for a claim of the MidiPort
// with this name. The attribute device is the same for every port of one
// instrument, so with the direction and the number it's exact.
func (f *finder) selectorOf(name string) (studio.SourceSelector, *problem) {
	at := slices.IndexFunc(f.devices, func(d device) bool {
		if d.driver != midiDriver || d.disconnected() {
			return false
		}
		port, exists := f.midi.portOf(d)
		return exists && port.Metadata.Name == name
	})
	if missing := f.incompleteFor(nil, midiDriver); at < 0 && len(missing) > 0 {
		return studio.SourceSelector{}, incomplete(missing)
	}
	if at < 0 {
		return studio.SourceSelector{}, failed(reasonMidiPortNotFound, "The MidiPort %q isn't plugged in", name)
	}
	found := f.devices[at]
	attribute := func(key, value string) string {
		return fmt.Sprintf("device.attributes[%q].%s == %s", midiDriver, key, value)
	}
	return studio.SourceSelector{Class: studio.DefaultPortClass, Selector: attribute("device", strconv.Quote(found.text("device"))) + " &&\n" +
		attribute("direction", strconv.Quote(found.text("direction"))) + " &&\n" +
		attribute("port", strconv.FormatInt(found.number("port"), 10))}, nil
}

// text returns a string attribute of the device's own domain, and an
// empty string for one that it doesn't have.
func (d device) text(key string) string {
	attribute := d.Attributes[resourceapi.QualifiedName(key)]
	if attribute.StringValue == nil {
		return ""
	}
	return *attribute.StringValue
}

func (d device) number(key string) int64 {
	return *cmp.Or(d.Attributes[resourceapi.QualifiedName(key)].IntValue, new(int64))
}

// disconnected reports whether the device is a MIDI port that is
// unplugged, and that only the claim that holds it still sees.
func (d device) disconnected() bool {
	return slices.ContainsFunc(d.Taints, func(taint resourceapi.DeviceTaint) bool { return taint.Key == disconnectedTaint })
}
