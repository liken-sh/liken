package main

import (
	"fmt"
	"strings"

	"github.com/liken-sh/liken/kubernetes/conditions"
	"github.com/liken-sh/liken/studio-operator/mixer"
	"github.com/liken-sh/liken/studio-operator/studio"
)

// composeMixerStatus returns the status of a Mixer from what its driver
// knows and the Source that its selector found. owner is the name of the
// Mixer that has the connection to this address, and is empty for a spec
// with no driver block that the operator knows. The status keeps the commands
// that a client wrote there. It returns the conditions apart from the status,
// and setConditions sets them. muteCommands has the results.
func composeMixerStatus(m *studio.Mixer, state mixer.State, owner string, found selection) (studio.MixerStatus, []conditions.Condition) {
	next := studio.MixerStatus{Address: m.Spec.Address(), Source: found.SelectedSource, Commands: m.Status.Commands}
	if owner != "" && owner != m.Metadata.Name {
		return next, sharedAddress(m, owner)
	}
	reading := state.Reading
	switch {
	case reading != nil:
		next.Model, next.Firmware, next.Inputs, next.Behringer = reading.Model, reading.Firmware, reading.Inputs, reading.Behringer
	case m.Status.Address == m.Spec.Address():
		// A new operator process has read nothing yet, and the mixer may
		// be off. What the last process read from this address is still
		// the best answer.
		next.Model, next.Firmware, next.Inputs, next.Behringer = m.Status.Model, m.Status.Firmware, m.Status.Inputs, m.Status.Behringer
	}
	return next, []conditions.Condition{
		mixerReachable(m, state, owner != ""),
		mixerReady(m, next, reading, found),
	}
}

// sharedAddress returns the conditions of a Mixer whose address belongs
// to an older one. The operator opens no second connection, so this Mixer
// has no readings of its own.
func sharedAddress(m *studio.Mixer, owner string) []conditions.Condition {
	message := fmt.Sprintf("The Mixer %q already reads the mixer at %s, and the operator opens one connection to a mixer. Delete one of the two, or correct its address", owner, m.Spec.Address())
	return []conditions.Condition{
		{Type: conditionReachable, Status: conditions.Unknown, Reason: reasonAddressInUse, Message: message},
		{Type: conditionReady, Status: conditions.False, Reason: reasonAddressInUse, Message: message},
	}
}

// heldCondition returns a condition that the last operator process wrote
// about the mixer at this address. It returns false when there is none,
// or when that process couldn't tell either.
func heldCondition(m *studio.Mixer, kind string) (conditions.Condition, bool) {
	held, found := conditions.Find(m.Status.Conditions, kind)
	return held, found && held.Status != conditions.Unknown && m.Status.Address == m.Spec.Address()
}

func mixerReachable(m *studio.Mixer, state mixer.State, hasDriver bool) conditions.Condition {
	next := conditions.Condition{Type: conditionReachable, Status: state.Reachable}
	switch {
	case !hasDriver:
		next.Status, next.Reason = conditions.Unknown, reasonNoDriver
		next.Message = "The spec has no driver block that this version of studio-operator knows"
	case state.Reachable == conditions.True:
		next.Reason, next.Message = reasonAnswers, "The mixer answers at "+m.Spec.Address()
	case state.Reachable == conditions.False:
		next.Reason = reasonUnreachable
		next.Message = "The operator tries again at least once a minute, and the last attempt failed: " + state.Failure
	default:
		// A new process doesn't know yet. The condition of the last one
		// stays until the driver has an answer, so a rollout posts no
		// Events about a mixer that didn't change.
		if held, usable := heldCondition(m, conditionReachable); usable {
			return held
		}
		next.Status, next.Reason, next.Message = conditions.Unknown, reasonConnecting, "The operator is waiting for the first answer from "+m.Spec.Address()
	}
	return next
}

// mixerReady reports whether the Mixer gives a Studio everything it can:
// a Source, a model that the driver can read, and every setting. It says
// nothing about whether the mixer answers now, which Reachable does.
func mixerReady(m *studio.Mixer, status studio.MixerStatus, reading *mixer.Reading, found selection) conditions.Condition {
	next := conditions.Condition{Type: conditionReady, Status: conditions.False}
	if found.problem != nil {
		next.Status, next.Reason, next.Message = found.problem.status, found.problem.reason, found.problem.message
		return next
	}
	if reading == nil {
		// Only the mixer can show that a fault is gone. So a new process
		// keeps the fault that the last one found until the mixer
		// answers.
		if held, usable := heldCondition(m, conditionReady); usable && (held.Reason == reasonModelUnsupported || held.Reason == reasonSettingsUnread) {
			return held
		}
	}
	switch {
	case reading != nil && !reading.Supported && reading.Model == "":
		next.Reason = reasonSettingsUnread
		next.Message = "The mixer didn't identify itself: " + strings.Join(reading.Problems, ". ")
	case status.Model != "" && status.Behringer == nil:
		// A driver sets its block in the status for each model that it
		// supports, so this also holds for a status from the last process.
		next.Reason = reasonModelUnsupported
		next.Message = fmt.Sprintf("The driver can't read the settings of the model %q, so the status has no input names", status.Model)
	case reading != nil && len(reading.Problems) > 0:
		next.Reason = reasonSettingsUnread
		next.Message = "The status leaves out what the operator couldn't read: " + list(reading.Problems)
	case status.Model == "":
		next.Status, next.Reason = conditions.Unknown, reasonModelUnknown
		next.Message = fmt.Sprintf("The audio is the Source %q, and the mixer hasn't reported its model yet", found.Source)
	default:
		next.Status, next.Reason = conditions.True, reasonSourceSelected
		next.Message = fmt.Sprintf("The audio of the %s is the Source %q on the node %q", status.Model, found.Source, found.Node)
	}
	return next
}

// listedProblems is how many phrases a message lists. A mixer whose
// firmware numbers its settings differently can give one for each.
const listedProblems = 4

func list(phrases []string) string {
	shown := strings.Join(phrases[:min(len(phrases), listedProblems)], ", ")
	if more := len(phrases) - listedProblems; more > 0 {
		shown += fmt.Sprintf(", and %d more", more)
	}
	return shown
}
