package main

// What a Sequencer hears beside its clock: the port of a keyboard, or of
// another Sequencer. Each entry of spec.hears is one more request in the
// claim of the program, and the driver gives it a cable of its own.
//
// An entry can find its port late, lose it, or find another one, and the
// program plays on. So the request asks for the source of the clock, which
// is always there, and the node connects the cable to the port that
// status.hears names.
//
// The operator doesn't know what the notes are for. The name of an entry
// is between the person and the program.

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"slices"
	"strconv"
	"strings"

	corev1 "k8s.io/api/core/v1"

	"github.com/liken-sh/liken/kubernetes/conditions"
)

// The requests that the claim of every Sequencer has. The CRD refuses both
// as the name of an entry.
const (
	clockRequest = "clock"
	outRequest   = "out"
)

// ofHears reports whether a request in the claim of a Sequencer is for an
// entry of spec.hears.
func ofHears(request string) bool { return request != clockRequest && request != outRequest }

// hears is an entry of spec.hears. Without a channel, it's for all of them.
type hears struct {
	Name     string `json:"name"`
	Selector string `json:"selector"`
	Channel  int    `json:"channel,omitempty"`
}

// heardPort says which MidiPort an entry chose.
type heardPort struct {
	Name string `json:"name"`
	Port string `json:"port"`
}

// portOfEntry returns the name of the port that an entry has, or "".
func portOfEntry(ports []heardPort, entry string) string {
	for _, each := range ports {
		if each.Name == entry {
			return each.Port
		}
	}
	return ""
}

// heard finds the port of each entry on the machine of the clock, and says why
// an entry has none. With keep, an entry whose port is gone keeps its name, so
// that the program hears the port again as soon as it's back.
func (s *studio) heard(ctx context.Context, item *sequencerObject, node string, keep bool) (ports []heardPort, troubles []problem) {
	// A program that heard its own notes would play to itself.
	others := *s.find
	others.ports = slices.DeleteFunc(slices.Clone(others.ports), func(port midiPort) bool { return port.Metadata.Name == item.port(node) })
	for _, entry := range item.Spec.Hears {
		held := portOfEntry(item.Status.Hears, entry.Name)
		port, trouble := others.heardBy(ctx, entry, item.Spec.Clock, node, held)
		if trouble != nil {
			troubles = append(troubles, *trouble)
		}
		if port == "" && keep {
			port = held
		}
		if port != "" {
			ports = append(ports, heardPort{Name: entry.Name, Port: port})
		}
	}
	return ports, troubles
}

// heardBy chooses the port of one entry. It can return a port and a problem,
// when the machine isn't Ready.
func (f *finder) heardBy(ctx context.Context, entry hears, clock, node, held string) (string, *problem) {
	chosen := f.choose(ctx, "hears["+entry.Name+"]", source, connectionEnd{entry.Selector}, held)
	if chosen.port == nil {
		return "", chosen.problem
	}
	name, machine := chosen.port.Metadata.Name, chosen.port.Status.Node
	switch {
	case machine != node:
		return "", &problem{reasonDifferentMachines, fmt.Sprintf(
			"The MidiClock %q is on the machine %s and the MidiPort %s in spec.hears[%s] is on %s, and both must be on one machine",
			clock, node, name, entry.Name, machine)}
	case chosen.problem != nil:
		return name, &problem{chosen.problem.reason, fmt.Sprintf("The MidiPort %s in spec.hears[%s] is on the machine %s, which isn't Ready", name, entry.Name, machine)}
	}
	return name, nil
}

// refusedToHear adds each port that the kernel refused to connect to the
// program.
func (s *studio) refusedToHear(next sequencerStatus, troubles []problem) []problem {
	at := slices.IndexFunc(s.find.ports, func(port midiPort) bool { return port.Metadata.Name == next.Port })
	if at < 0 {
		return troubles
	}
	for _, each := range next.Hears {
		for _, report := range s.find.ports[at].Status.Hears {
			if report.Port == each.Port && !report.Connected {
				troubles = append(troubles, problem{reasonConnectFailed, fmt.Sprintf(
					"The kernel on the machine %s refused to connect %s in spec.hears[%s] to the program: %s", next.Node, each.Port, each.Name, report.Error)})
			}
		}
	}
	return troubles
}

// hearing is the condition Hearing. Without entries, a Sequencer has none.
// waits says why the operator connects nothing now: the clock has no machine, and
// nobody knows which ports count, or the instrument is missing.
func (s *sequencerObject) hearing(ports []heardPort, troubles []problem, waits *problem) *conditions.Condition {
	if len(s.Spec.Hears) == 0 {
		return nil
	}
	next := &conditions.Condition{Type: conditionHearing, Status: conditions.True, Reason: reasonPortsFound, ObservedGeneration: s.Metadata.Generation}
	trouble := mostSevere(troubles)
	switch {
	case trouble != nil:
		next.Status, next.Reason, next.Message = conditions.False, trouble.reason, trouble.message
	case waits != nil:
		next.Status, next.Reason, next.Message = conditions.Unknown, waits.reason, waits.message
	default:
		var words []string
		for _, each := range ports {
			words = append(words, fmt.Sprintf("%s as %s", each.Port, each.Name))
		}
		next.Message = "Each entry of spec.hears has a port: " + strings.Join(words, ", ")
	}
	next.Message = truncate(next.Message, maxMessage)
	return next
}

// withHeard adds the entries to what the version of a claim comes from.
// Without entries it adds nothing, so a release that knows them replaces
// no program of an earlier one.
func (s *sequencerObject) withHeard(content []any, more ...any) []any {
	if len(s.Spec.Hears) == 0 {
		return content
	}
	return append(append(content, s.Spec.Hears), more...)
}

// claimVersion is the version of a claim for these ports. The ones that the
// program hears are in it only because they were in the release
// 2027.01.01-001 and in earlier ones, which replace a claim whose version has
// others.
func (s *sequencerObject) claimVersion(node, to string, heard []heardPort) string {
	return digestOf(s.withHeard([]any{node, s.Spec.Clock, to, s.Spec.Plays.Channel}, heard))
}

// lastHeard returns the ports that the version of the claim has.
func (s *sequencerObject) lastHeard(claim *resourceClaimObject) []heardPort {
	var ports []heardPort
	if claim == nil || json.Unmarshal([]byte(claim.Annotations[heardAnnotation]), &ports) != nil {
		return s.Status.Hears
	}
	return ports
}

// claimAnnotations returns what the claim says beside its version.
func (s *sequencerObject) claimAnnotations(heard []heardPort) map[string]string {
	annotations := map[string]string{channelAnnotation: strconv.Itoa(s.Spec.Plays.Channel)}
	if len(s.Spec.Hears) > 0 {
		ports, _ := json.Marshal(heard)
		annotations[heardAnnotation] = string(ports)
	}
	return annotations
}

// heardChannels returns the variable of each entry that has a channel. The
// router connects ports and no channels, so the program obeys it.
func (s *sequencerObject) heardChannels() []corev1.EnvVar {
	var variables []corev1.EnvVar
	for _, entry := range s.Spec.Hears {
		if entry.Channel != 0 {
			variables = append(variables, corev1.EnvVar{Name: "MIDI_CHANNEL_" + strings.ToUpper(entry.Name), Value: strconv.Itoa(entry.Channel)})
		}
	}
	return variables
}

// cables is how many the claim needs. The clock and the notes share one.
func (s *sequencerObject) cables() int64 { return 1 + int64(len(s.Spec.Hears)) }

// nothingHeard stands in a hold for the port of an entry that never had one.
// A release that connects each hold to its port finds no such port, and
// connects nothing. It also publishes the port in the ResourceSlice, so the
// name has to fit one.
func nothingHeard(machine string) midiPort {
	return midiPort{Metadata: metadata{Name: slug(machine) + "-hears-nothing"}, Status: midiPortStatus{Node: machine, Direction: source, Port: 1}}
}

// heardAtFirst is the port of an entry when its claim is prepared. In a claim
// of the release 2027.01.01-001 or an earlier one, the device is the port that
// the entry had then.
func (n *node) heardAtFirst(entry string, owner *sequencerObject, device midiPort, known bool, found inventory, programs map[string]midiPort) midiPort {
	if port, there := portNamed(portOfEntry(owner.Status.Hears, entry), found, programs); there {
		return port
	}
	if known && device.Status.Clock == "" {
		return device
	}
	return nothingHeard(n.machine)
}

// followHeard puts the port that each entry has now into its hold, from which
// the connection is made. It writes the file before the router changes. So
// after a restart, the next pod knows what fed the cable, and an earlier
// release connects the same port. The caller holds mu.
func (n *node) followHeard(here programs, found inventory) error {
	declared := here.devices(n.machine)
	chosen := map[claimName][]heardPort{}
	for _, each := range here.sequencers {
		chosen[claimName{each.Metadata.Namespace, each.Metadata.Name}] = each.Status.Hears
	}
	var problems []error
	for claim, holds := range n.holds {
		owner, _ := sequencerOf(holds)
		ports, placed := chosen[owner]
		if !placed {
			continue
		}
		next, changed := slices.Clone(holds), false
		for index, h := range next {
			if !ofHears(h.Request) {
				continue
			}
			// A port that isn't there has nothing to connect, and the last one
			// can come back.
			port, there := portNamed(portOfEntry(ports, h.Request), found, declared)
			if !there && h.Allocated == nil && h.Port.Status.Clock != "" {
				// An earlier release prepared a claim of this one, and took the
				// device for what the program hears.
				port, there = nothingHeard(n.machine), true
			}
			if !there || port.Metadata.Name == h.Port.Metadata.Name {
				continue
			}
			if h.Allocated == nil && h.Port.Metadata.Name != nothingHeard(n.machine).Metadata.Name {
				next[index].Allocated = &h.Port
			}
			next[index].Port, changed = port, true
		}
		if !changed {
			continue
		}
		if err := writeHolds(n.cdi, claim, next); err != nil {
			problems = append(problems, fmt.Errorf("writing the CDI file: %w", err))
			continue
		}
		n.holds[claim] = next
	}
	return errors.Join(problems...)
}
