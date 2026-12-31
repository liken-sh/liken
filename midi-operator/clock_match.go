package main

// The machine of each MidiClock. Every follower of a clock has to be on
// one machine with it, because the kernel carries the ticks.

import (
	"context"
	"errors"
	"fmt"
	"reflect"
	"slices"
	"strconv"

	corev1 "k8s.io/api/core/v1"
	resourceapi "k8s.io/api/resource/v1"

	"github.com/liken-sh/liken/kubernetes/apiclient"
	"github.com/liken-sh/liken/kubernetes/conditions"
	"github.com/liken-sh/liken/kubernetes/events"
	"github.com/liken-sh/liken/kubernetes/informer"
)

// matchClocks returns the MidiClocks with the status that it wrote.
func (m *matcher) matchClocks(ctx context.Context, find *finder) ([]midiClock, error) {
	view := m.midiClocks.View()
	view.Whole = true
	items, err := informer.List[midiClock](m.client, informer.Held{View: view, Versions: m.clockWritten}, clocksPath, clockPath)
	if err != nil {
		return nil, fmt.Errorf("listing the MidiClocks: %w", err)
	}
	machines := m.machines(find)
	free := m.freeForPrograms()
	var problems []error
	listed := map[string]bool{}
	for index := range items {
		if ctx.Err() != nil {
			return items, errors.Join(problems...)
		}
		item := &items[index]
		listed[item.Metadata.Name] = true
		if err := m.placeClock(item, machines, find, free); err != nil && !errors.Is(err, apiclient.ErrNotFound) {
			problems = append(problems, fmt.Errorf("matching the MidiClock %q: %w", item.Metadata.Name, err))
		}
	}
	m.clockWritten.ForgetGone(view.Store, listed)
	return items, errors.Join(problems...)
}

// machine is a Node that a MidiClock can be on, or not.
type machine struct{ ready, router bool }

// machines returns the Nodes. A machine has the router when liken says so,
// or when the operator published a port there.
func (m *matcher) machines(find *finder) map[string]machine {
	all := map[string]machine{}
	for _, node := range informer.CachedList[corev1.Node](m.nodes.View()) {
		all[node.Name] = machine{ready: isReady(node), router: node.Labels[routerLabel] == "present"}
	}
	for _, port := range find.ports {
		// A port of a program is there only because a clock already was.
		if node, exists := all[port.Status.Node]; exists && !port.Status.ofProgram() {
			node.router = true
			all[port.Status.Node] = node
		}
	}
	return all
}

// place returns the machine of a clock. It keeps the one that the clock
// has, because a move would part it from everything that follows it.
func place(c *midiClock, machines map[string]machine) (string, *problem) {
	if chosen := c.Spec.NodeName; chosen != "" {
		switch at, exists := machines[chosen]; {
		case !exists:
			return "", &problem{reasonNodeNotFound, fmt.Sprintf("spec.nodeName is %q, and the cluster has no Node with that name", chosen)}
		case !at.router && c.Status.Node != chosen:
			return "", &problem{reasonNoRouter, fmt.Sprintf("The machine %s has no MIDI router. Add the module snd-seq to its Machine, or choose another one in spec.nodeName", chosen)}
		}
		return chosen, nil
	}
	if _, exists := machines[c.Status.Node]; exists {
		return c.Status.Node, nil
	}
	var fit []string
	for name, at := range machines {
		if at.router {
			fit = append(fit, name)
		}
	}
	slices.Sort(fit)
	switch len(fit) {
	case 0:
		return "", &problem{reasonNoRouter, "No machine of the cluster has the MIDI router"}
	case 1:
		return fit[0], nil
	}
	return "", &problem{reasonSeveralMachines, fmt.Sprintf("%d machines have the MIDI router: %s. Choose one in spec.nodeName", len(fit), list(fit))}
}

func (m *matcher) placeClock(item *midiClock, machines map[string]machine, find *finder, free map[string]int64) error {
	node, trouble := place(item, machines)
	var failure error
	if trouble == nil {
		trouble, failure = m.clockTrouble(item, node, machines[node], find, free)
	} else {
		_, _, failure = m.withdraw(ownerOf(clockKind, item.Metadata).UID, m.namespace, senderName(item), "")
	}
	next := conditions.Condition{Type: conditionReady, Status: conditions.True, Reason: reasonClockPublished, ObservedGeneration: item.Metadata.Generation,
		Message: fmt.Sprintf("Programs on the machine %s can claim the clock", node)}
	if trouble != nil {
		next.Status, next.Reason, next.Message = conditions.False, trouble.reason, truncate(trouble.message, maxMessage)
	}
	var transitioned bool
	written, err := patchStatus(m.client, m.clockWritten, matcherManager, clockPath(item.Metadata.Name), item, func(c *midiClock) bool {
		status := c.Status
		if status.Node != node {
			// What the pod on the last machine heard says nothing here.
			status = midiClockStatus{Node: node, Conditions: status.Conditions}
		}
		status.Conditions = slices.Clone(status.Conditions)
		transitioned = conditions.Set(&status.Conditions, next)
		if reflect.DeepEqual(status, c.Status) {
			return false
		}
		c.Status = status
		return true
	})
	if written && transitioned {
		m.recorder.Transition(events.ObjectReference{
			APIVersion: apiVersion, Kind: clockKind, Name: item.Metadata.Name, UID: item.Metadata.UID,
		}, next, badUnlessStarting(next))
	}
	return errors.Join(failure, err)
}

// badUnlessStarting returns the status whose Event is a Warning.
func badUnlessStarting(next conditions.Condition) conditions.Status {
	if next.Reason == reasonStarting {
		return ""
	}
	return conditions.False
}

// clockTrouble returns why nobody can follow the clock on its machine, or
// why the operator's own program doesn't send it.
func (m *matcher) clockTrouble(item *midiClock, node string, at machine, find *finder, free map[string]int64) (*problem, error) {
	trouble, err := m.sendInternal(item, node)
	name := clockPort(node, item.Metadata.Name, source)
	index := slices.IndexFunc(find.ports, func(port midiPort) bool { return port.Metadata.Name == name })
	switch {
	case !at.ready:
		return &problem{reasonNodeNotReady, fmt.Sprintf("The machine %s isn't Ready", node)}, err
	case index < 0:
		return &problem{reasonStarting, fmt.Sprintf("The operator's pod on the machine %s hasn't published the MidiPort %s", node, name)}, err
	case trouble != nil && trouble.reason == reasonStarting && !find.ports[index].Status.HasProgram:
		if none := noFreeCable(node, free, 1); none != nil {
			return none, err
		}
	}
	return trouble, err
}

// noFreeCable returns the reason for a pod that waits for its cables, or nil
// when enough are free.
func noFreeCable(node string, free map[string]int64, needed int64) *problem {
	left, published := free[node]
	if !published || left >= needed {
		return nil
	}
	has := fmt.Sprintf("The machine %s has no free virtual MIDI cable for the program", node)
	if needed > 1 {
		has = fmt.Sprintf("The machine %s has %d free virtual MIDI cables for programs, and the program needs %d", node, left, needed)
	}
	return &problem{reasonNoFreeCable, fmt.Sprintf(
		"%s. Programs get the cables from the second card on. "+
			"Delete another Sequencer, or add a card with snd_virmidi.enable in spec.moduleParameters of the Machine and restart it", has)}
}

// freeForPrograms returns how many cables each machine has for programs,
// as its ResourceSlice says.
func (m *matcher) freeForPrograms() map[string]int64 {
	free := map[string]int64{}
	for _, slice := range informer.CachedList[resourceapi.ResourceSlice](m.slices.View()) {
		if left, published := programCables(slice); published && slice.Spec.NodeName != nil {
			free[*slice.Spec.NodeName] = left
		}
	}
	return free
}

func programCables(slice resourceapi.ResourceSlice) (left int64, published bool) {
	for _, device := range slice.Spec.Devices {
		ofProgram := false
		for _, each := range []resourceapi.QualifiedName{"clock", "sequencer"} {
			value := device.Attributes[each].StringValue
			ofProgram = ofProgram || value != nil && *value != ""
		}
		if count := device.Attributes[freeCablesAttribute].IntValue; ofProgram && count != nil {
			return *count, true
		}
	}
	return 0, false
}

// senderName is the name of the pod and the claim that send a clock with
// spec.internal. They're in the operator's own namespace.
func senderName(c *midiClock) string { return "midi-clock-" + c.Metadata.Name }

// sendCommand is the crate clock's program in the image of the operator. It
// takes the tempo and the meter, and sends to the device that the claim names
// in MIDI_DEVICE_CLOCK.
const sendCommand = "/send-clock"

// sendInternal runs the operator's own sender while spec.internal.running
// is true. A change of the beat replaces the pod, so the clock stops and
// starts again at bar 1.
func (m *matcher) sendInternal(item *midiClock, node string) (*problem, error) {
	owner := ownerOf(clockKind, item.Metadata)
	beat := item.Spec.Internal
	if beat == nil || !beat.Running {
		_, _, err := m.withdraw(owner.UID, m.namespace, senderName(item), "")
		return nil, err
	}
	image, err := m.ownImage()
	if err != nil {
		return nil, err
	}
	name := item.Metadata.Name
	out := midiPort{Metadata: metadata{Name: clockPort(node, name, destination)}, Status: midiPortStatus{Node: node, Direction: destination, Port: 1, Clock: name}}
	requests := []resourceapi.DeviceRequest{deviceRequest("clock", out)}
	program := corev1.Container{Image: image, ImagePullPolicy: corev1.PullIfNotPresent, Command: []string{sendCommand}, Args: []string{
		strconv.FormatFloat(beat.QuarterNotesPerMinute, 'f', -1, 64), strconv.Itoa(beat.Beats), strconv.Itoa(beat.Unit),
	}}
	running, trouble, err := m.ensure(workload{
		owner: owner, namespace: m.namespace, name: senderName(item),
		claimVersion: digestOf([]any{node, name}), podVersion: digestOf(beat), claim: resourceapi.ResourceClaimSpec{Devices: resourceapi.DeviceClaim{Requests: requests}},
		pod: programPod(program, senderName(item), requests),
	})
	if trouble == nil && running != nil {
		trouble = podTrouble(running)
	}
	return trouble, err
}
