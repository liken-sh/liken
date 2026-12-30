package main

import (
	"errors"
	"fmt"
	"reflect"
	"slices"
	"time"

	"github.com/liken-sh/liken/kubernetes/apiclient"
	"github.com/liken-sh/liken/kubernetes/conditions"
	"github.com/liken-sh/liken/kubernetes/events"
	"github.com/liken-sh/liken/midi-operator/roland"
)

func (u *instrument) write(b *instruments) {
	status := conditions.False
	switch u.reason {
	case reasonAnswered:
		status = conditions.True
	case reasonNoReturnPort:
		status = conditions.Unknown
	}
	reachable := conditions.Condition{Type: conditionReachable, Reason: u.reason, Message: u.detail, Status: status, ObservedGeneration: u.item.Metadata.Generation}
	var changed bool
	var selected string
	var answered *selectResult
	item := u.item
	written, err := patchSynthesizer(b.client, b.written, nodeManager, &item, func(s *synthesizerObject) bool {
		if !u.owns(s) {
			return false
		}
		next := s.Status
		next.Conditions = slices.Clone(next.Conditions)
		if u.reason != "" {
			changed = conditions.Set(&next.Conditions, reachable)
			next.Model, next.Manufacturer = "", ""
			if u.state.DeviceID != 0 {
				next.Model, next.Manufacturer = "JV-2080", "Roland"
			}
			next.Mode, next.Selection, next.Parts, next.Roland = u.state.Mode, u.state.Selection, u.state.Parts, u.state.Roland
		}
		answered = nil
		if u.result != nil && reflect.DeepEqual(s.Status.Commands.Select, &u.result.cmd) {
			answered = &u.result.result
			next.Results.Select = answered
		}
		if reflect.DeepEqual(s.Status, next) {
			return false
		}
		selected = selectionChange(s.Status, next)
		s.Status = next
		return true
	})
	u.publish, u.firstEdit = time.Time{}, time.Time{}
	if err != nil && !errors.Is(err, apiclient.ErrNotFound) {
		b.failures.Failedf("writing the status of Synthesizer %s: %w", item.Metadata.Name, err)
		u.publish = time.Now().Add(nodeRetry)
		return
	}
	// Another Synthesizer can fail meanwhile. It tries again before the log takes
	// the failure for over.
	b.failures.Worked()
	if !written {
		return
	}
	ref := events.ObjectReference{APIVersion: apiVersion, Kind: synthesizerKind, Name: item.Metadata.Name, UID: item.Metadata.UID}
	if changed {
		b.recorder.Transition(ref, reachable, conditions.False)
	}
	if answered != nil {
		b.report(fmt.Sprintf("Synthesizer %s select %s: %s (%s)", ref.Name, answered.ID, answered.Result, answered.Reason))
		// A part whose receive switch is off has no row in status.
		if cmd := u.result.cmd; selected == "" && answered.Result == "Confirmed" && cmd.Part != 0 {
			selected = fmt.Sprintf("Selected %s %d for part %d", cmd.Patch.Group, cmd.Patch.Number, cmd.Part)
		}
		if answered.Result == "Sent" {
			selected = "Sent a selection to MIDI IN without a return port"
		}
	}
	if selected != "" {
		b.recorder.Normal(ref, reasonSelected, selected)
	}
	u.result = nil
	// Keep the response, but let the watch deliver a newer command.
	if reflect.DeepEqual(item.Status.Commands, u.item.Status.Commands) {
		u.item = item
	}
}

func selectionChange(before, after synthesizerStatus) string {
	if s := after.Selection; s != nil && (before.Mode != after.Mode || differentSound(before.Selection, s)) {
		return fmt.Sprintf("Selected %s %s %d %q", after.Mode, s.Group, s.Number, s.Name)
	}
	for _, part := range after.Parts {
		for _, old := range before.Parts {
			if old.Number != part.Number {
				continue
			}
			a, b := old.Patch, part.Patch
			if b == nil {
				a, b = old.RhythmSet, part.RhythmSet
			}
			if b != nil && differentSound(a, b) {
				return fmt.Sprintf("Selected %s %d %q for part %d", b.Group, b.Number, b.Name, part.Number)
			}
		}
	}
	return ""
}

func differentSound(a, b *roland.Sound) bool {
	return a == nil || a.Group != b.Group || a.Number != b.Number
}
