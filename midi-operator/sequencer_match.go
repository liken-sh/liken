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
	// hears has a port for each entry of spec.hears.
	hears []midiPort
}

// cast finds the clock and the ports that a Sequencer names.
func (s *studio) cast(ctx context.Context, item *sequencerObject) (part, *problem) {
	clock := s.clocks[item.Spec.Clock]
	if clock == nil {
		return part{}, &problem{reasonClockNotFound, fmt.Sprintf("No MidiClock has the name %q in spec.clock", item.Spec.Clock)}
	}
	found := part{node: clock.Status.Node, clock: clock}
	if found.node == "" {
		ready, _ := conditions.Find(clock.Status.Conditions, conditionReady)
		return part{}, &problem{reasonClockNotReady, fmt.Sprintf("The MidiClock %q has no machine: %s", item.Spec.Clock, ready.Message)}
	}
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
	var trouble *problem
	if found.hears, trouble = s.heard(ctx, item, found.node); trouble != nil {
		return part{}, trouble
	}
	return found, nil
}

func firstOf(reasons ...string) string {
	return reasons[slices.IndexFunc(reasons, func(reason string) bool { return reason != "" && reason != reasonPortsFound })]
}

func (m *matcher) settleSequencer(ctx context.Context, item *sequencerObject, here *studio) error {
	next := sequencerStatus{Patterns: item.Status.Patterns, Pattern: item.Status.Pattern}
	meta := item.Metadata
	owner := ownerOf(sequencerKind, meta)
	found, trouble := here.cast(ctx, item)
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
		next.Hears = item.heardPorts(found.hears)
		running, trouble, failure = m.runProgram(item, found)
	}
	if failure != nil {
		// Nobody knows how the program is, so the status stays as it was.
		return failure
	}
	if running != nil {
		next.Restarts = restartsOf(running)
		patterns, refused, known := patternsOf(running)
		if item.Spec.Files != nil {
			files = listOf(running)
			patterns, refused, known = files.patterns, files.refused, files.known
		}
		if known {
			next.Patterns, refusedList = patterns, refused
		}
	}
	if item.Spec.Files == nil || item.Spec.Pattern != "" {
		next.Pattern = ""
	} else if files.known && found.node != "" { // Without a node, nobody knows the clock's meter.
		next.Pattern = firstThatFits(files.patterns, found.clock.Status.meter)
	}
	if trouble == nil {
		trouble = item.filesTrouble(here.performance(item, &next, found), files, found.clock.Status.meter)
		if refusedList != "" && (trouble == nil || trouble.reason == reasonPatternNotFound || trouble.reason == reasonNothingToPlay) {
			trouble = &problem{reasonPatternsRefused, fmt.Sprintf(
				"The program plays its own default, because the operator can't read the list /sequencer.yaml of the image %s: %s", item.Spec.Image, refusedList)}
		}
	} else if trouble.reason == reasonStarting && running != nil && !here.hasProgram(next.Port) {
		if none := noFreeCable(next.Node, here.free, item.cables()); none != nil {
			trouble = none
		}
	}

	ready := conditions.Condition{Type: conditionReady, Status: conditions.True, Reason: reasonCablesConnected, ObservedGeneration: meta.Generation,
		Message: fmt.Sprintf("The program follows the MidiClock %q and plays %s on channel %d", item.Spec.Clock, next.Destination, item.Spec.Plays.Channel) + hearing(next.Hears)}
	switch muted := here.muted(next.Port); {
	case muted && item.Spec.Muted:
		ready.Message += ". It's muted, so no instrument gets its notes"
	case muted:
		ready.Message += ". It's muted until the next bar"
	case item.Spec.Muted:
		ready.Message += ". It's muted from the next bar on"
	}
	for _, words := range []string{files.unplayable, files.failing} {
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
	return m.writeSequencer(item, next, ready)
}

func (m *matcher) writeSequencer(item *sequencerObject, next sequencerStatus, ready conditions.Condition) error {
	meta := item.Metadata
	var transitioned bool
	written, err := informer.SettleStatus[sequencerObject](m.client, m.sequencerWritten, sequencerPath(meta.Namespace, meta.Name), item, func(held *sequencerObject) bool {
		if held.Metadata.UID != meta.UID {
			return false
		}
		status := next
		status.Conditions = slices.Clone(held.Status.Conditions)
		transitioned = conditions.Set(&status.Conditions, ready)
		if reflect.DeepEqual(held.Status, status) {
			return false
		}
		held.APIVersion, held.Kind, held.Status = apiVersion, sequencerKind, status
		return true
	})
	if written && transitioned {
		m.recorder.Transition(events.ObjectReference{
			APIVersion: apiVersion, Kind: sequencerKind, Namespace: meta.Namespace, Name: meta.Name, UID: meta.UID,
		}, ready, badUnlessStarting(ready))
	}
	return err
}

// wish is a hash of what the claim comes from.
func (s *sequencerObject) wish() string {
	return digestOf(s.withHeard([]any{s.Spec.Clock, s.Spec.Plays}))
}

// runProgram gives the program its claim and its pod.
func (m *matcher) runProgram(item *sequencerObject, found part) (*pod, *problem, error) {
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
	for index, port := range found.hears {
		requests = append(requests, deviceRequest(item.Spec.Hears[index].Name, port))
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
		wish:         item.wish(),
		claimVersion: digestOf(item.withHeard([]any{found.node, item.Spec.Clock, found.to.Metadata.Name, item.Spec.Plays.Channel}, item.heardPorts(found.hears))),
		podVersion:   item.podVersion(),
		claim:        resourceapi.ResourceClaimSpec{Devices: resourceapi.DeviceClaim{Requests: requests}},
		annotations:  map[string]string{channelAnnotation: channel}, pod: program,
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
	for _, heard := range port.Hears {
		if !heard.Connected {
			return &problem{reasonConnectFailed, fmt.Sprintf("The kernel on the machine %s refused to connect %s to the program: %s", next.Node, heard.Port, heard.Error)}
		}
	}
	if found.synthesizer != nil {
		if heard := receivedChannels(*found.synthesizer); len(heard) > 0 && !slices.Contains(heard, channel) {
			return &problem{reasonChannelNotReceived, fmt.Sprintf(
				"Nothing in the Synthesizer %q receives channel %d. It's in %s mode and receives %s. Select a Performance with a part on channel %d",
				found.synthesizer.Metadata.Name, channel, found.synthesizer.Status.Mode, channelList(heard), channel)}
		}
	}
	return patternTrouble(item, next.Patterns, found.clock.Status.meter)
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
