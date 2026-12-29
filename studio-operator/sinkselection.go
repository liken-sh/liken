package main

import (
	"context"
	"fmt"
	"slices"
	"strings"

	resourceapi "k8s.io/api/resource/v1"

	"github.com/liken-sh/liken/studio-operator/studio"
)

// sinkAttribute is the attribute that names a playback device's Sink.
const sinkAttribute = "sink"

// cardAttributes identify the card of a device. The playback and capture
// devices of one card have the same values. Two cards of one model can
// report the same serial, and the card's number tells them apart.
var cardAttributes = []resourceapi.QualifiedName{"card", "vendor", "product", "serial"}

// attribute returns an attribute of audio-operator's, whose name can have
// its domain or not.
func (d device) attribute(name resourceapi.QualifiedName) resourceapi.DeviceAttribute {
	if value, short := d.Attributes[name]; short {
		return value
	}
	return d.Attributes[audioDriver+"/"+name]
}

func (d device) sinkName() string {
	if value := d.attribute(sinkAttribute).StringValue; value != nil {
		return *value
	}
	return ""
}

// onCardOf reports whether two devices belong to one card of one node. A
// device with no card number belongs to none.
func (d device) onCardOf(other device) bool {
	if d.driver != audioDriver || d.node != other.node || d.attribute("card").IntValue == nil {
		return false
	}
	return !slices.ContainsFunc(cardAttributes, func(name resourceapi.QualifiedName) bool {
		return text(d.attribute(name)) != text(other.attribute(name))
	})
}

func text(value resourceapi.DeviceAttribute) string {
	switch {
	case value.IntValue != nil:
		return fmt.Sprint(*value.IntValue)
	case value.StringValue != nil:
		return *value.StringValue
	}
	return ""
}

// sinkFound is the Sink on the card of a Source. problem is nil when
// there is one and a claim can have it, and selector is empty otherwise.
type sinkFound struct {
	name, node, selector string
	problem              *problem
}

// findSink returns the Sink on the same card as the Source that want
// selects, and checks that a ResourceClaim of the class gets it.
func (f *finder) findSink(ctx context.Context, want studio.SourceSelector, class string) sinkFound {
	// The selection runs first, for the messages of its problems.
	if selected := f.find(ctx, want); selected.problem != nil {
		return sinkFound{problem: selected.problem}
	}
	source, trouble := f.findDevice(ctx, want, audioDriver)
	if trouble != nil {
		return sinkFound{problem: trouble}
	}
	var sinks []device
	for _, d := range f.devices {
		if d.sinkName() != "" && d.onCardOf(source) {
			sinks = append(sinks, d)
		}
	}
	if len(sinks) > 1 {
		var names []string
		for _, sink := range sinks {
			names = append(names, sink.sinkName())
		}
		return sinkFound{problem: failed(reasonSeveralSinks, "The card of the Source %q has %d Sinks, and playback needs one: %s",
			source.sourceName(), len(sinks), list(names))}
	}
	if missing := f.incompleteFor(sinks, audioDriver); len(missing) > 0 {
		return sinkFound{problem: incomplete(missing)}
	}
	if len(sinks) == 0 {
		return sinkFound{problem: failed(reasonNoSink,
			"The card of the Source %q on the node %q has no Sink, so a program can't play anything on it", source.sourceName(), source.node)}
	}

	found := sinkFound{name: sinks[0].sinkName(), node: sinks[0].node}
	// The same words as a person writes in a ResourceClaim. %q of a device
	// name is also a CEL string.
	found.selector = fmt.Sprintf("device.attributes[%q].?sink.orValue(\"\") == %q", audioDriver, found.name)
	if _, trouble := f.findDevice(ctx, studio.SourceSelector{Class: class, Selector: found.selector}, audioDriver); trouble != nil {
		return sinkFound{problem: trouble}
	}
	if taints := sinks[0].Taints; len(taints) > 0 {
		var keys []string
		for _, taint := range taints {
			keys = append(keys, taint.Key)
		}
		found.problem = failed(reasonSinkNotReady, "A claim for the Sink %q would wait, because its device has the taints %s",
			found.name, strings.Join(keys, ", "))
		found.selector = ""
	}
	return found
}
