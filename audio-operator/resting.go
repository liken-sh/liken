package main

// The writes that make an endpoint match the level, mute, ALSA
// controls, and Bluetooth codec that its Sink or Source spec declares.
//
// A new sink gets its declared level or the default, limited by its
// maximum. Lowering that limit brings a louder sink down once. Checking
// the limit on every pass would fight a person using the speaker's knob.
//
// Controls and the codec are written on every pass where the endpoint
// differs from the spec. The declared level and mute are written only
// when the declaration changed or the node is new, as when a speaker
// reconnects. Other writers change the level on purpose, such as a volume
// request in status.commands.volume (asks.go) and the buttons on a
// speaker, and writing the declared level on every pass would undo their
// change.

import (
	"context"
	"errors"
	"fmt"
	"maps"
	"slices"
	"strings"

	"github.com/liken-sh/liken/kubernetes/events"
)

// levelWrite is a volume in percent of unity, a mute, or both. Both go
// to PipeWire in one Props pod, which PipeWire applies as a unit. A nil
// field is left out of the pod, so the node keeps its current value.
type levelWrite struct {
	Volume *int
	Mute   *bool
}

func (l levelWrite) same(other levelWrite) bool {
	return optionalEqual(l.Volume, other.Volume) && optionalEqual(l.Mute, other.Mute)
}

func optionalEqual[T comparable](a, b *T) bool {
	if a == nil || b == nil {
		return a == nil && b == nil
	}
	return *a == *b
}

func (l levelWrite) String() string {
	var parts []string
	if l.Volume != nil {
		parts = append(parts, fmt.Sprintf("volume %d%%", *l.Volume))
	}
	if l.Mute != nil {
		parts = append(parts, fmt.Sprintf("mute %t", *l.Mute))
	}
	return strings.Join(parts, ", ")
}

type controlWrite struct {
	Element control
	Value   string
}

// endpointWrites is empty when the endpoint already matches its spec.
type endpointWrites struct {
	Level    *levelWrite
	Controls []controlWrite
	Codec    string
}

// PipeWire can keep a node running through an operator restart.
// Save both the declaration and the last level we know about. A client
// command can change the latter without changing the former.
type nodeRecord struct {
	applied *EndpointApplied
	written *levelWrite
}

func (e *endpointControl) previousNode(facts endpointFacts, status EndpointStatus) nodeRecord {
	record, seen := e.nodes[facts.Name]
	if !seen {
		record.applied = status.Applied
		if observed := status.Observed; observed != nil {
			// A suspended node can still print its old level after
			// a command. Using it could turn a quiet speaker up
			// when someone lowered the maximum during the restart.
			record.written = &levelWrite{Volume: observed.Volume, Mute: observed.Mute}
		}
	}
	// PipeWire reuses node ids after a restart, with a new cookie.
	last := record.applied
	if last == nil || last.PipeWireCookie != facts.PipeWire || last.Node != facts.Node.ID {
		return nodeRecord{}
	}
	if _, _, known := facts.level(); known && !facts.suspended() {
		record.written = nil
	}
	return record
}

// actuate writes what the endpoint needs to match its spec, and updates
// the record of its node. It skips each declared value that the
// endpoint cannot accept, such as an unknown control name, a value out of
// range, or a codec the speaker does not offer. When the refused values
// differ from the ones of the last pass, it posts a SpecRefused Warning
// on the Sink or Source.
func (e *endpointControl) actuate(ctx context.Context, object events.ObjectReference, spec declaration,
	status EndpointStatus, reading endpoint) error {
	name := reading.facts.Name
	record := e.previousNode(reading.facts, status)
	writes, refusals := plannedWrites(spec, reading.facts, record)
	if message := e.report(name, refusals); message != "" {
		e.recorder.Warning(object, reasonSpecRefused, message)
	}
	err := e.apply(ctx, reading, writes)
	if !reading.facts.HasNode || (writes.Level != nil && err != nil) {
		// A failed write must be retried on the next pass.
		delete(e.nodes, name)
		return err
	}
	// Keep the declaration as written in spec. Storing the capped
	// level here would turn a later increase of max into a request
	// to turn up the speaker.
	record.applied = &EndpointApplied{
		PipeWireCookie: reading.facts.PipeWire, Node: reading.facts.Node.ID,
		Volume: spec.Volume, Mute: spec.Mute, Max: spec.Max,
	}
	if writes.Level != nil {
		// A mute change on an idle node must keep its last known gain.
		written := *writes.Level
		if record.written != nil {
			if written.Volume == nil {
				written.Volume = record.written.Volume
			}
			if written.Mute == nil {
				written.Mute = record.written.Mute
			}
		}
		record.written = &written
	}
	e.nodes[name] = record
	return err
}

func maximumVolume(limit *int) int {
	if limit == nil {
		return unityPercent
	}
	return *limit
}

func plannedLevel(spec declaration, facts endpointFacts, node nodeRecord) *levelWrite {
	if !facts.HasNode {
		return nil
	}
	volume, mute, known := facts.level()
	current := known && !facts.suspended()
	limit := maximumVolume(spec.Max)
	var want levelWrite
	last := node.applied
	switch {
	case spec.Volume != nil && (last == nil || !optionalEqual(spec.Volume, last.Volume)):
		want.Volume = new(min(*spec.Volume, limit))
	case last == nil && facts.Direction == directionSink:
		// A codec switch replaces the node while the physical
		// speaker keeps its volume. Never turn it up to the default.
		_, _, absolute := facts.absoluteRoute()
		if absolute && known {
			if volume > limit {
				want.Volume = &limit
			}
		} else if limit < unityPercent || (known && spec.Mute == nil) {
			want.Volume = &limit
		}
	case last != nil && limit < maximumVolume(last.Max):
		if node.written != nil && node.written.Volume != nil {
			volume, known = *node.written.Volume, true
		}
		if known && volume > limit {
			want.Volume = &limit
		}
	}
	if spec.Mute != nil && (last == nil || !optionalEqual(spec.Mute, last.Mute)) {
		want.Mute = spec.Mute
	}
	if want.Volume == nil && want.Mute == nil {
		return nil
	}
	if current && (want.Volume == nil || *want.Volume == volume) && (want.Mute == nil || *want.Mute == mute) {
		return nil
	}
	return &want
}

// plannedWrites returns the writes that make the endpoint match the
// spec, and a message for each declared value that the endpoint cannot
// accept. A declared level is written when the node is new or the
// declaration changed, unless the node already has that level. A
// refused value is never written, so a mistyped control name makes no
// write to the card.
func plannedWrites(spec declaration, facts endpointFacts, node nodeRecord) (endpointWrites, []string) {
	var writes endpointWrites
	var refusals []string

	writes.Level = plannedLevel(spec, facts, node)

	for _, name := range slices.Sorted(maps.Keys(spec.Controls)) {
		value := spec.Controls[name]
		element, declared := findControl(facts.Controls, name)
		if !declared {
			refusals = append(refusals, fmt.Sprintf("spec.controls names the control %q, "+
				"and this endpoint lists no control by that name", name))
			continue
		}
		if err := declarable(element.Capability, value); err != nil {
			refusals = append(refusals, fmt.Sprintf("spec.controls sets %q to %q: %v", name, value, err))
			continue
		}
		if current, read := facts.Values[name]; read && current == value {
			continue
		}
		writes.Controls = append(writes.Controls, controlWrite{Element: element, Value: value})
	}

	if codec, refusal := plannedCodec(spec, facts); refusal != "" {
		refusals = append(refusals, refusal)
	} else {
		writes.Codec = codec
	}
	return writes, refusals
}

// plannedCodec returns the codec to switch the speaker to, or a refusal
// message when the speaker does not offer the declared codec. It
// returns neither while a claim has the speaker, because a switch
// replaces the speaker's node and interrupts playback, and a codec
// parameter on the claim takes precedence. The spec's codec is written
// on a pass after the claim ends.
func plannedCodec(spec declaration, facts endpointFacts) (string, string) {
	if spec.Codec == nil || facts.Speaker == nil || !facts.Speaker.HasSink {
		return "", ""
	}
	codec := *spec.Codec
	if facts.Speaker.Sink.Codec == codec || len(facts.Claims) > 0 {
		return "", ""
	}
	if _, offered := findCodec(facts.Speaker.Sink.Codecs, codec); !offered {
		return "", fmt.Sprintf("spec.codec is %q, and the speaker offers %s",
			codec, codecList(facts.Speaker.Sink.Codecs))
	}
	return codec, ""
}

func findControl(controls []control, name string) (control, bool) {
	for _, element := range controls {
		if element.Name == name {
			return element, true
		}
	}
	return control{}, false
}

// declarable uses the encoder of the real write, so the check and the
// write cannot disagree about which values a control accepts.
func declarable(capability controlCapability, value string) error {
	var scratch ctlElemValue
	return encodeControlValue(capability, value, scratch.Value[:])
}

// apply logs each write, because a write to the hardware does not show
// in any resource. A failed write does not stop the others.
func (e *endpointControl) apply(ctx context.Context, reading endpoint, writes endpointWrites) error {
	var failures []error
	facts := reading.facts
	if level := writes.Level; level != nil {
		if err := e.applyLevel(ctx, facts, *level); err != nil {
			failures = append(failures, err)
			e.readings.controlFailed(operationVolume)
		} else {
			fmt.Printf("%s: set %s\n", facts.Name, level)
		}
	}
	// A card that did not open lists no controls, so no control write is
	// planned when reading.card is nil.
	for _, write := range writes.Controls {
		if reading.card == nil {
			break
		}
		if err := reading.card.writeElement(write.Element, write.Value); err != nil {
			failures = append(failures, err)
			e.readings.controlFailed(operationControl)
			continue
		}
		fmt.Printf("%s: set the control %q to %s\n", facts.Name, write.Element.Name, write.Value)
	}
	if writes.Codec != "" {
		if _, err := e.switchCodec(ctx, facts.Speaker.Address, writes.Codec, facts.Speaker.Sink); err != nil {
			failures = append(failures, err)
			e.readings.controlFailed(operationCodec)
		} else {
			fmt.Printf("%s: switched the codec to %s\n", facts.Name, writes.Codec)
		}
	}
	return errors.Join(failures...)
}

func (e *endpointControl) applyLevel(ctx context.Context, facts endpointFacts, level levelWrite) error {
	if device, route, absolute := facts.absoluteRoute(); absolute {
		return e.setRoute(ctx, device, route, level)
	}
	return e.setLevel(ctx, facts.Node, level)
}
