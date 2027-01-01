package main

// What the matcher does for a Sequencer: it finds the clock and the
// synthesizer, runs the program on their machine, and says in the
// condition Ready what a person has to fix.

import (
	"context"
	"errors"
	"fmt"
	"reflect"
	"slices"
	"strconv"
	"strings"

	corev1 "k8s.io/api/core/v1"
	resourceapi "k8s.io/api/resource/v1"

	"github.com/liken-sh/liken/kubernetes/apiclient"
	"github.com/liken-sh/liken/kubernetes/conditions"
	"github.com/liken-sh/liken/kubernetes/events"
	"github.com/liken-sh/liken/kubernetes/informer"
	"github.com/liken-sh/liken/kubernetes/memo"
)

// studio is what one pass knows about the cluster.
type studio struct {
	find         *finder
	clocks       map[string]*midiClock
	synthesizers map[string]*synthesizerObject
	free         map[string]int64
}

func (m *matcher) matchSequencers(ctx context.Context, find *finder, clocks []midiClock, synthesizers []synthesizerObject) error {
	view := m.sequencers.View()
	view.Whole = true
	items, err := informer.List[sequencerObject](m.client, informer.Held{View: view, Versions: m.sequencerWritten}, sequencersPath, memo.NamespacedPath(sequencerPath))
	if err != nil {
		return fmt.Errorf("listing the Sequencers: %w", err)
	}
	here := &studio{find: find, clocks: map[string]*midiClock{}, synthesizers: map[string]*synthesizerObject{}, free: m.freeForPrograms()}
	for index := range clocks {
		here.clocks[clocks[index].Metadata.Name] = &clocks[index]
	}
	for index := range synthesizers {
		here.synthesizers[synthesizers[index].Metadata.Name] = &synthesizers[index]
	}
	var problems []error
	listed := map[string]bool{}
	for index := range items {
		if ctx.Err() != nil {
			return errors.Join(problems...)
		}
		item := &items[index]
		name := item.Metadata.Namespace + "/" + item.Metadata.Name
		listed[name] = true
		if err := m.settleSequencer(ctx, item, here); err != nil && !errors.Is(err, apiclient.ErrNotFound) {
			problems = append(problems, fmt.Errorf("matching the Sequencer %s: %w", name, err))
		}
	}
	m.sequencerWritten.ForgetGone(view.Store, listed)
	return errors.Join(problems...)
}

// part is what a Sequencer's spec names, found on one machine.
type part struct {
	node        string
	clock       *midiClock
	synthesizer *synthesizerObject
	to          midiPort
}

// place finds the clock that a Sequencer names, and its machine.
func (s *studio) place(item *sequencerObject) (*midiClock, *problem) {
	clock := s.clocks[item.Spec.Clock]
	if clock == nil {
		return nil, &problem{reasonClockNotFound, fmt.Sprintf("No MidiClock has the name %q in spec.clock", item.Spec.Clock)}
	}
	if clock.Status.Node == "" {
		ready, _ := conditions.Find(clock.Status.Conditions, conditionReady)
		return nil, &problem{reasonClockNotReady, fmt.Sprintf("The MidiClock %q has no machine: %s", item.Spec.Clock, ready.Message)}
	}
	return clock, nil
}

// cast finds the instrument that a Sequencer plays on the clock.
func (s *studio) cast(ctx context.Context, item *sequencerObject, clock *midiClock) (part, *problem) {
	found := part{node: clock.Status.Node, clock: clock}
	if name := item.Spec.Plays.Synthesizer; name != "" {
		found.synthesizer = s.synthesizers[name]
		if found.synthesizer == nil {
			return part{}, &problem{reasonSynthesizerNotFound, fmt.Sprintf("No Synthesizer has the name %q in spec.plays.synthesizer", name)}
		}
		has, _ := conditions.Find(found.synthesizer.Status.Conditions, conditionPortsFound)
		at := slices.IndexFunc(s.find.ports, func(port midiPort) bool { return port.Metadata.Name == found.synthesizer.Status.Ports.In })
		if has.Status != conditions.True || at < 0 {
			return part{}, &problem{firstOf(has.Reason, reasonSynthesizerNotFound), fmt.Sprintf("The Synthesizer %q has no port: %s", name, has.Message)}
		}
		found.to = s.find.ports[at]
	} else {
		chosen := s.find.choose(ctx, "plays", destination, connectionEnd{item.Spec.Plays.Selector}, item.Status.Destination)
		if chosen.problem != nil {
			return part{}, chosen.problem
		}
		found.to = *chosen.port
	}
	if other := found.to.Status.Node; other != found.node {
		return part{}, &problem{reasonDifferentMachines, fmt.Sprintf(
			"The MidiClock %q is on the machine %s and the MidiPort %s is on %s, and both must be on one machine", item.Spec.Clock, found.node, found.to.Metadata.Name, other)}
	}
	return found, nil
}

func firstOf(reasons ...string) string {
	return reasons[slices.IndexFunc(reasons, func(reason string) bool { return reason != "" && reason != reasonPortsFound })]
}

func (m *matcher) settleSequencer(ctx context.Context, item *sequencerObject, here *studio) error {
	next := sequencerStatus{Patterns: item.Status.Patterns, Pattern: item.Status.Pattern, Forms: item.Status.Forms, Form: item.Status.Form}
	meta := item.Metadata
	owner := ownerOf(sequencerKind, meta)
	claim, err := m.claims.get(meta.Namespace, meta.Name)
	if err != nil {
		return err
	}
	var found part
	var heard []heardPort
	var unheard []problem
	clock, unplaced := here.place(item)
	trouble := unplaced
	if unplaced == nil {
		found, trouble = here.cast(ctx, item, clock)
		// The names of another spec would be the wrong ones to keep.
		heard, unheard = here.heard(ctx, item, clock.Status.Node, claim.comesFrom(owner.UID, item.wish()))
	}
	missing := trouble
	var running *pod
	var failure error
	var refusedList string
	var files fileList
	if trouble != nil {
		// Nothing that somebody unplugs ends the program. It plays on when
		// the instrument is back.
		var kept bool
		running, kept, failure = m.withdraw(owner.UID, meta.Namespace, meta.Name, item.wish())
		if kept {
			next.Node, next.Port, next.Destination = item.Status.Node, item.Status.Port, item.Status.Destination
			next.Hears = item.Status.Hears
		}
	} else {
		next.Node, next.Port, next.Destination = found.node, item.port(found.node), found.to.Metadata.Name
		next.Hears = heard
		running, trouble, failure = m.runProgram(item, found, heard, item.lastHeard(claim))
	}
	if failure != nil {
		// Nobody knows how the program is, so the status stays as it was.
		return failure
	}
	if running != nil {
		next.Restarts = restartsOf(running)
		played, refused, known := playsOf(running)
		if item.Spec.Files != nil {
			files = listOf(running)
			played, refused, known = files.playlist, files.refused, files.known
		}
		if known {
			next.Patterns, next.Forms, refusedList = played.patterns, played.forms, refused
		}
	}
	if item.Spec.Files == nil || item.Spec.Pattern != "" {
		next.Pattern = ""
	} else if files.known && found.node != "" { // Without a node, nobody knows the clock's meter.
		next.Pattern = firstThatFits(files.patterns, found.clock.nextMeter())
	}
	var instead string
	if clock != nil { // Without a clock, nobody knows its meter.
		next.Form, instead = item.formIn(next, clock.nextMeter())
	}
	if trouble == nil {
		trouble = item.filesTrouble(here.performance(item, &next, found), files, found.clock.nextMeter())
		if refusedList != "" && (trouble == nil || slices.Contains([]string{reasonPatternNotFound, reasonFormNotFound, reasonNothingToPlay}, trouble.reason)) {
			trouble = &problem{reasonPatternsRefused, fmt.Sprintf(
				"The program plays its own default, because the operator can't read the list /sequencer.yaml of the image %s: %s", item.Spec.Image, refusedList)}
		}
	} else if trouble.reason == reasonStarting && running != nil && !here.hasProgram(next.Port) {
		if none := noFreeCable(next.Node, here.free, item.cables()); none != nil {
			trouble = none
		}
	}

	ready := conditions.Condition{Type: conditionReady, Status: conditions.True, Reason: reasonCablesConnected, ObservedGeneration: meta.Generation,
		Message: fmt.Sprintf("The program follows the MidiClock %q and plays %s on channel %d", item.Spec.Clock, next.Destination, item.Spec.Plays.Channel)}
	switch muted := here.muted(next.Port); {
	case muted && item.Spec.Muted:
		ready.Message += ". It's muted, so no instrument gets its notes"
	case muted:
		ready.Message += ". It's muted until the next bar"
	case item.Spec.Muted:
		ready.Message += ". It's muted from the next bar on"
	}
	for _, words := range []string{instead, files.unplayable, files.failing} {
		if words != "" {
			ready.Message += ". " + words
		}
	}
	if trouble != nil {
		ready.Status, ready.Reason, ready.Message = conditions.False, trouble.reason, truncate(trouble.message, maxMessage)
	}
	// The kubelet can refuse one pod after another. The condition stays the
	// same between them, so that each one posts no Event.
	if held, _ := conditions.Find(item.Status.Conditions, conditionReady); held.Reason == reasonPodRefused && ready.Reason == reasonStarting &&
		running != nil && running.Annotations[triesAnnotation] != "" {
		ready.Reason, ready.Message = held.Reason, held.Message
	}
	if unplaced == nil && slices.Equal(heard, next.Hears) {
		missing = nil // The program hears these ports already.
	}
	return m.writeSequencer(item, next, ready, item.hearing(heard, here.refusedToHear(next, unheard), missing))
}

// writeSequencer writes the status. hearing is nil for a Sequencer that hears
// only its clock.
func (m *matcher) writeSequencer(item *sequencerObject, next sequencerStatus, ready conditions.Condition, hearing *conditions.Condition) error {
	meta := item.Metadata
	var transitioned, hears bool
	written, err := informer.SettleStatus[sequencerObject](m.client, m.sequencerWritten, sequencerPath(meta.Namespace, meta.Name), item, func(held *sequencerObject) bool {
		if held.Metadata.UID != meta.UID {
			return false
		}
		status := next
		status.Conditions = slices.Clone(held.Status.Conditions)
		transitioned = conditions.Set(&status.Conditions, ready)
		if hearing != nil {
			hears = conditions.Set(&status.Conditions, *hearing)
		} else {
			status.Conditions = slices.DeleteFunc(status.Conditions, func(each conditions.Condition) bool { return each.Type == conditionHearing })
		}
		if reflect.DeepEqual(held.Status, status) {
			return false
		}
		held.APIVersion, held.Kind, held.Status = apiVersion, sequencerKind, status
		return true
	})
	object := events.ObjectReference{APIVersion: apiVersion, Kind: sequencerKind, Namespace: meta.Namespace, Name: meta.Name, UID: meta.UID}
	if written && transitioned {
		m.recorder.Transition(object, ready, badUnlessStarting(ready))
	}
	if written && hears {
		m.recorder.Transition(object, *hearing, conditions.False)
	}
	return err
}

// wish is a hash of what the claim comes from.
func (s *sequencerObject) wish() string {
	return digestOf(s.withHeard([]any{s.Spec.Clock, s.Spec.Plays}))
}

// runProgram gives the program its claim and its pod. heard has the ports of
// spec.hears, and last the ones until now. A change of them replaces neither.
func (m *matcher) runProgram(item *sequencerObject, found part, heard, last []heardPort) (*pod, *problem, error) {
	image, err := m.ownImage()
	if err != nil {
		return nil, nil, err
	}
	meta, channel := item.Metadata, strconv.Itoa(item.Spec.Plays.Channel)
	clock := midiPort{
		Metadata: metadata{Name: clockPort(found.node, item.Spec.Clock, source)},
		Status:   midiPortStatus{Node: found.node, Direction: source, Port: 1, Clock: item.Spec.Clock},
	}
	requests := []resourceapi.DeviceRequest{deviceRequest(clockRequest, clock), deviceRequest(outRequest, found.to)}
	for _, entry := range item.Spec.Hears {
		// The node connects the cable to the port of the entry.
		requests = append(requests, deviceRequest(entry.Name, clock))
	}
	program := programPod(corev1.Container{
		Image: item.Spec.Image, Env: append([]corev1.EnvVar{{Name: "MIDI_CHANNEL_OUT", Value: channel}}, item.heardChannels()...),
	}, meta.Name, requests)
	if item.Spec.Files != nil {
		item.Spec.Files.addTo(&program, image)
	} else {
		program.InitContainers = []corev1.Container{patternsReader(image)}
		program.Volumes = []corev1.Volume{{Name: "image", VolumeSource: corev1.VolumeSource{Image: &corev1.ImageVolumeSource{Reference: item.Spec.Image}}}}
	}
	running, trouble, err := m.ensure(workload{
		owner: ownerOf(sequencerKind, meta), namespace: meta.Namespace, name: meta.Name,
		wish:             item.wish(),
		claimVersion:     item.claimVersion(found.node, found.to.Metadata.Name, heard),
		lastClaimVersion: item.claimVersion(found.node, found.to.Metadata.Name, last),
		podVersion:       item.podVersion(),
		claim:            resourceapi.ResourceClaimSpec{Devices: resourceapi.DeviceClaim{Requests: requests}},
		annotations:      item.claimAnnotations(heard), pod: program,
	})
	if trouble == nil && running != nil {
		trouble = podTrouble(running)
	}
	return running, trouble, err
}

// hasProgram reports whether the program behind a port has its cable.
func (s *studio) hasProgram(port string) bool {
	return slices.ContainsFunc(s.find.ports, func(each midiPort) bool { return each.Metadata.Name == port && each.Status.HasProgram })
}

// muted reports whether the operator's pod on the machine has muted the
// port, which it does at a bar line.
func (s *studio) muted(port string) bool {
	return slices.ContainsFunc(s.find.ports, func(each midiPort) bool { return each.Metadata.Name == port && each.Status.Muted })
}

// performance returns why nobody hears a program whose pod runs, or why
// it doesn't run yet.
func (s *studio) performance(item *sequencerObject, next *sequencerStatus, found part) *problem {
	at := slices.IndexFunc(s.find.ports, func(port midiPort) bool { return port.Metadata.Name == next.Port })
	if at < 0 {
		return &problem{reasonStarting, fmt.Sprintf("The operator's pod on the machine %s hasn't published the MidiPort %s", next.Node, next.Port)}
	}
	port := s.find.ports[at].Status
	if !port.HasProgram {
		return &problem{reasonStarting, fmt.Sprintf("The operator's pod on the machine %s hasn't reported the cable of the program", next.Node)}
	}
	link := slices.IndexFunc(port.Connections, func(c portConnection) bool { return c.Port == next.Destination })
	channel := item.Spec.Plays.Channel
	switch {
	case link >= 0 && !port.Connections[link].Connected:
		return &problem{reasonConnectFailed, fmt.Sprintf("The kernel on the machine %s refused to connect the program to %s: %s", next.Node, next.Destination, port.Connections[link].Error)}
	case link < 0 && !port.Muted:
		return &problem{reasonStarting, fmt.Sprintf("The operator's pod on the machine %s hasn't reported the connection from %s to %s", next.Node, next.Port, next.Destination)}
	}
	if found.synthesizer != nil {
		if heard := receivedChannels(*found.synthesizer); len(heard) > 0 && !slices.Contains(heard, channel) {
			return &problem{reasonChannelNotReceived, fmt.Sprintf(
				"Nothing in the Synthesizer %q receives channel %d. It's in %s mode and receives %s. Select a Performance with a part on channel %d",
				found.synthesizer.Metadata.Name, channel, found.synthesizer.Status.Mode, channelList(heard), channel)}
		}
	}
	if trouble := patternTrouble(item, next.Patterns, found.clock.nextMeter()); trouble != nil {
		return trouble
	}
	return formTrouble(item, next, found.clock.nextMeter())
}

// receivedChannels returns the channels that something in a synthesizer
// plays, or none when nobody knows.
func receivedChannels(s synthesizerObject) []int {
	if reached, _ := conditions.Find(s.Status.Conditions, conditionReachable); reached.Status != conditions.True {
		return nil
	}
	var channels []int
	for _, each := range s.Status.Parts {
		channels = append(channels, each.Channel)
	}
	if selected := s.Status.Selection; len(channels) == 0 && selected != nil && selected.Channel != 0 {
		channels = append(channels, selected.Channel)
	}
	slices.Sort(channels)
	return slices.Compact(channels)
}

func channelList(channels []int) string {
	var numbers []string
	for _, each := range channels {
		numbers = append(numbers, strconv.Itoa(each))
	}
	if len(numbers) == 1 {
		return "channel " + numbers[0]
	}
	return "the channels " + strings.Join(numbers, ", ")
}

// patternTrouble returns why the image doesn't play spec.pattern. Without
// one, the program chooses.
func patternTrouble(item *sequencerObject, patterns []pattern, in meter) *problem {
	if item.Spec.Pattern == "" {
		return nil
	}
	withPatterns := sequencerObject{Spec: item.Spec, Status: sequencerStatus{Patterns: patterns}}
	selected, has := withPatterns.patternNamed()
	var fitting []string
	owner := "The image"
	if item.Spec.Files != nil {
		owner = "The program"
	}
	for _, each := range patterns {
		if each.fits(in) {
			fitting = append(fitting, each.Name)
		}
	}
	switch {
	case len(patterns) == 0:
		return &problem{reasonPatternNotFound, fmt.Sprintf("spec.pattern is %q, and the image %s has no list of patterns in /sequencer.yaml", item.Spec.Pattern, item.Spec.Image)}
	case !has && len(fitting) == 0:
		return &problem{reasonPatternNotFound, fmt.Sprintf("%s has no pattern %q, and none that fits %d/%d", owner, item.Spec.Pattern, in.Beats, in.Unit)}
	case !has:
		return &problem{reasonPatternNotFound, fmt.Sprintf("%s has no pattern %q. It has %s", owner, item.Spec.Pattern, list(fitting))}
	case selected.fits(in):
		return nil
	case len(fitting) == 0:
		return &problem{reasonMeterNotPlayed, fmt.Sprintf("The pattern %q is in %d/%d and the clock in %d/%d. %s has no pattern that fits",
			selected.Name, selected.Beats, selected.Unit, in.Beats, in.Unit, owner)}
	}
	return &problem{reasonMeterNotPlayed, fmt.Sprintf("The pattern %q is in %d/%d and the clock in %d/%d. These fit: %s",
		selected.Name, selected.Beats, selected.Unit, in.Beats, in.Unit, list(fitting))}
}
