package main

import (
	"context"
	"fmt"
	"slices"
	"strings"

	"github.com/liken-sh/liken/kubernetes/conditions"
	"github.com/liken-sh/liken/studio-operator/studio"
)

// composeInstruments returns the status of spec.instruments and the
// condition InstrumentsReady. wiring is nil when it has a fault, and
// sources is the status of spec.sources.
func composeInstruments(ctx context.Context, wanted []studio.Instrument, wiring *studio.Wiring, sources []studio.SourceStatus, find *finder) ([]studio.InstrumentStatus, conditions.Condition) {
	var next []studio.InstrumentStatus
	var problems []problem
	for _, instrument := range wanted {
		status, found := composeInstrument(ctx, instrument, wiring, find)
		next = append(next, status)
		problems = append(problems, found...)
	}
	return next, instrumentsReady(next, wiring != nil, sources, problems, find.midi)
}

// composeInstrument returns the status of one instrument, and a problem
// for each part of it that isn't usable.
func composeInstrument(ctx context.Context, wanted studio.Instrument, wiring *studio.Wiring, find *finder) (studio.InstrumentStatus, []problem) {
	next := studio.InstrumentStatus{Name: wanted.Name, Synthesizer: wanted.Synthesizer}
	var problems []problem
	trouble := func(where string, found *problem) {
		if found != nil {
			named := *found
			named.message = where + ": " + found.message
			problems = append(problems, named)
		}
	}
	add := func(name string, role studio.PortRole, want studio.SourceSelector) string {
		port := studio.InstrumentPort{Name: name, Role: role, Class: want.Class, Selector: want.Selector}
		if role == studio.RolePlayedFrom && len(find.midi.unread) == 0 {
			port.Connected = new(bool)
		}
		found, missing := find.findPort(ctx, want)
		trouble(wanted.Name+": "+name, missing)
		port.MidiPort, port.Node = found.Metadata.Name, found.Status.Node
		next.Ports = append(next.Ports, port)
		return port.MidiPort
	}
	// addJack adds a port that a Synthesizer names.
	addJack := func(from jack) string {
		missing := from.problem
		var want studio.SourceSelector
		if missing == nil {
			want, missing = find.selectorOf(from.port)
		}
		if missing != nil {
			trouble(wanted.Name+": "+from.name, missing)
			next.Ports = append(next.Ports, studio.InstrumentPort{Name: from.name, Role: from.role})
			return ""
		}
		return add(from.name, from.role, want)
	}

	for _, from := range wanted.PlayedFrom {
		add(from.Name, studio.RolePlayedFrom, directed(from.PortSelector, midiSource))
	}
	into := ""
	if wanted.Port != nil {
		into = add("in", studio.RoleIn, directed(*wanted.Port, midiDestination))
	} else {
		jacks, missing := find.midi.synthesizers.jacks(wanted.Synthesizer)
		trouble(wanted.Name, missing)
		for _, each := range jacks {
			if port := addJack(each); each.role == studio.RoleIn {
				into = port
			}
		}
	}
	for index := range next.Ports {
		if port := &next.Ports[index]; port.Connected != nil {
			*port.Connected = into != "" && find.midi.joined(port.MidiPort, into)
		}
	}

	if wiring != nil {
		var err error
		if next.Returns, err = wiring.Returns(wanted); err != nil {
			trouble(wanted.Name, failed(reasonReturnNotFound, "%v", err))
		}
	}
	return next, problems
}

// instrumentsReady reports whether a program can use every port and every
// return. A port that no MidiConnection joins to its instrument is
// usable. The message names it, because it's also why nothing sounds.
func instrumentsReady(instruments []studio.InstrumentStatus, wiringValid bool, sources []studio.SourceStatus, problems []problem, midi midiView) conditions.Condition {
	next := conditions.Condition{Type: studio.ConditionInstrumentsReady, Status: conditions.False}
	switch {
	case !wiringValid:
		next.Reason, next.Message = reasonWiringInvalid, wiringInvalid
		return next
	case midi.kindMissing:
		next.Reason = reasonMidiPortKindMissing
		next.Message = fmt.Sprintf("The cluster has no MidiPort kind (%s), so install midi-operator: https://liken.sh/midi/docs/guides/install/", portsResource.GroupResource())
		return next
	case len(midi.unread) > 0:
		next.Status, next.Reason = conditions.Unknown, reasonMidiKindsUnread
		next.Message = fmt.Sprintf("The operator can't tell whether the ports are there, because it hasn't read these kinds from the API server: %s. "+
			"The audio isn't affected. If this lasts, the operator's log says why", strings.Join(midi.unread, ", "))
		return next
	case len(problems) > 0:
		next.Status, next.Reason, next.Message = worst(problems)
		return next
	}

	var places, nodes, found, silent []string
	place := func(what, node string) {
		if node != "" {
			places = append(places, fmt.Sprintf("%s is on %q", what, node))
			if !slices.Contains(nodes, node) {
				nodes = append(nodes, node)
			}
		}
	}
	for _, source := range sources {
		place(source.Name, source.Node)
	}
	for _, instrument := range instruments {
		var ports []string
		for _, port := range instrument.Ports {
			place(instrument.Name+"/"+port.Name, port.Node)
			ports = append(ports, port.Name)
			if port.Connected != nil && !*port.Connected {
				silent = append(silent, fmt.Sprintf("%q to %q", port.Name, instrument.Name))
			}
		}
		found = append(found, fmt.Sprintf("%s has the ports %s", instrument.Name, strings.Join(ports, ", ")))
	}
	if len(nodes) > 1 {
		next.Reason = reasonPortsOnSeveralNodes
		next.Message = "One pod can't reach the audio and every port, because they are on different nodes: " + strings.Join(places, ", ")
		return next
	}
	next.Status, next.Reason, next.Message = conditions.True, reasonInstrumentsFound, strings.Join(found, ". ")
	if len(silent) > 0 {
		next.Message += ". Only a cable of your own can carry these notes, because no MidiConnection carries " + strings.Join(silent, ", or ")
	}
	return next
}
