package main

import (
	"context"
	"errors"
	"fmt"
	"reflect"
	"slices"

	"github.com/liken-sh/liken/kubernetes/apiclient"
	"github.com/liken-sh/liken/kubernetes/conditions"
	"github.com/liken-sh/liken/kubernetes/events"
	"github.com/liken-sh/liken/kubernetes/informer"
)

// matchSynthesizers returns the Synthesizers with the status that it wrote.
func (m *matcher) matchSynthesizers(ctx context.Context, find *finder) ([]synthesizerObject, error) {
	view := m.synthesizers.View()
	view.Whole = true
	items, err := informer.List[synthesizerObject](m.client, informer.Held{View: view, Versions: m.synthWritten}, synthesizersPath, synthesizerPath)
	if err != nil {
		return nil, fmt.Errorf("listing the Synthesizers: %w", err)
	}
	var problems []error
	listed := map[string]bool{}
	for i := range items {
		if ctx.Err() != nil {
			return items, errors.Join(problems...)
		}
		item := &items[i]
		listed[item.Metadata.Name] = true
		if err := m.assign(ctx, item, find); err != nil && !errors.Is(err, apiclient.ErrNotFound) {
			problems = append(problems, fmt.Errorf("writing the status of the Synthesizer %s: %w", item.Metadata.Name, err))
		}
	}
	m.synthWritten.ForgetGone(view.Store, listed)
	return items, errors.Join(problems...)
}

func (m *matcher) assign(ctx context.Context, item *synthesizerObject, find *finder) error {
	var next conditions.Condition
	var transitioned bool
	written, err := patchSynthesizer(m.client, m.synthWritten, matcherManager, item, func(s *synthesizerObject) bool {
		status := s.Status
		node, ports, found := find.jacks(ctx, s)
		next = found
		previous, _ := conditions.Find(status.Conditions, conditionPortsFound)
		status.Conditions = slices.Clone(status.Conditions)
		// Clear the old readings in the assignment itself. If the machine
		// went down, its pod can no longer withdraw them.
		if node == "" || node != status.Node || ports != status.Ports || previous.ObservedGeneration != s.Metadata.Generation {
			status = synthesizerStatus{
				Commands: status.Commands, Results: status.Results,
				Conditions: slices.DeleteFunc(status.Conditions, func(c conditions.Condition) bool { return c.Type == conditionReachable }),
			}
		}
		status.Node, status.Ports = node, ports
		transitioned = conditions.Set(&status.Conditions, next)
		if reflect.DeepEqual(status, s.Status) {
			return false
		}
		s.Status = status
		return true
	})
	if written && transitioned {
		m.recorder.Transition(events.ObjectReference{
			APIVersion: apiVersion, Kind: synthesizerKind, Name: item.Metadata.Name, UID: item.Metadata.UID,
		}, next, conditions.False)
	}
	return err
}

// A declared return path has to match, even if the input alone could
// take a command. Only an omitted midiOut requests one-way operation.
func (f *finder) jacks(ctx context.Context, s *synthesizerObject) (string, synthPorts, conditions.Condition) {
	in := f.choose(ctx, "midiIn", destination, s.Spec.MidiIn, s.Status.Ports.In)
	var out choice
	if s.Spec.MidiOut != nil {
		out = f.choose(ctx, "midiOut", source, *s.Spec.MidiOut, s.Status.Ports.Out)
	}
	var ports synthPorts
	if in.port != nil {
		ports.In = in.port.Metadata.Name
	}
	if out.port != nil {
		ports.Out = out.port.Metadata.Name
	}
	found := conditions.Condition{Type: conditionPortsFound, ObservedGeneration: s.Metadata.Generation}
	if trouble := worst(in, out); trouble != nil {
		found.Status, found.Reason, found.Message = conditions.False, trouble.reason, truncate(trouble.message, maxMessage)
		return "", ports, found
	}
	node := in.port.Status.Node
	found.Status, found.Reason = conditions.True, reasonPortsFound
	found.Message = fmt.Sprintf("MIDI IN matches %s on the machine %s", ports.In, node)
	if out.port != nil {
		found.Message += fmt.Sprintf(" and MIDI OUT matches %s", ports.Out)
	}
	found.Message = truncate(found.Message+alsoMatching("midiIn", in)+alsoMatching("midiOut", out), maxMessage)
	return node, ports, found
}
