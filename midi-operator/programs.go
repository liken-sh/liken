package main

// The ports of programs. A MidiClock and a Sequencer have ports like the
// ones of an instrument, but a pod sends on them. The ports exist while
// the object is on this machine, whether or not a pod runs, so that a
// connection can wait for the pod.

import (
	"context"
	"errors"
	"fmt"
	"maps"
	"reflect"
	"slices"
	"time"

	"github.com/liken-sh/liken/kubernetes/conditions"
	"github.com/liken-sh/liken/kubernetes/informer"
)

// programs has the MidiClocks and the Sequencers of one machine.
type programs struct {
	clocks     []midiClock
	sequencers []sequencerObject
	// knowsClocks and knowsSequencers are false for a kind that the operator
	// was never allowed to read, and currentClocks for one that it may not
	// read now. A pass asks once, because the answer can change meanwhile.
	knowsClocks, currentClocks, knowsSequencers bool
}

// programs returns them from the store. For a kind that the operator was
// never allowed to read, it returns what the MidiPorts of this machine say,
// so that the ports and the devices of a program that plays stay. Whether it's
// muted stays too. The caller holds mu.
func (n *node) programs() programs {
	here := programs{knowsClocks: n.midiClocks.known(), knowsSequencers: n.sequencers.known()}
	here.currentClocks = here.knowsClocks && n.midiClocks.Synced()
	for _, port := range informer.CachedList[midiPort](n.ports.View()) {
		switch at := port.Status; {
		case at.Clock != "" && !here.knowsClocks:
			here.clocks = append(here.clocks, midiClock{Metadata: metadata{Name: at.Clock}})
		case at.Sequencer != "" && !here.knowsSequencers:
			here.sequencers = append(here.sequencers, sequencerObject{
				Metadata: metadata{Name: at.Sequencer, Namespace: at.SequencerNamespace},
				Spec:     sequencerSpec{Plays: plays{Channel: at.Channel}, Muted: n.mutes[port.Metadata.Name]},
			})
		}
	}
	for _, each := range informer.CachedList[midiClock](n.midiClocks.View()) {
		if here.knowsClocks && each.Status.Node == n.machine {
			here.clocks = append(here.clocks, each)
		}
	}
	for _, each := range informer.CachedList[sequencerObject](n.sequencers.View()) {
		if here.knowsSequencers && each.Status.Node == n.machine {
			here.sequencers = append(here.sequencers, each)
		}
	}
	return here
}

// devices returns what a claim can ask for: a source for each program, and
// for each clock a destination, where one program sends it. A destination
// isn't a MidiPort, so no MidiConnection can feed a clock.
func (p programs) devices(machine string) map[string]midiPort {
	ports := map[string]midiPort{}
	add := func(name, title string, way direction, status midiPortStatus) {
		status.Node, status.Direction, status.Port, status.PortName, status.DeviceName = machine, way, 1, title, title
		ports[name] = midiPort{Metadata: metadata{Name: name}, Status: status}
	}
	for _, each := range p.clocks {
		name := each.Metadata.Name
		for _, way := range []direction{source, destination} {
			add(clockPort(machine, name, way), name, way, midiPortStatus{Clock: name})
		}
	}
	for _, each := range p.sequencers {
		add(each.port(machine), each.Metadata.Name, source, midiPortStatus{
			Sequencer: each.Metadata.Name, SequencerNamespace: each.Metadata.Namespace, Channel: each.Spec.Plays.Channel,
		})
	}
	return ports
}

// port is the name of the Sequencer's MidiPort.
func (s *sequencerObject) port(machine string) string {
	return sequencerPort(machine, s.Metadata.Namespace, s.Metadata.Name)
}

// selectionMessage is a message that selects what a program plays.
type selectionMessage struct {
	// what is the word for the log.
	what    string
	message []byte
}

// selections returns the messages that select the pattern and the form of a
// Sequencer.
func (s *sequencerObject) selections() []selectionMessage {
	if s.Spec.Files != nil {
		// The next pod can give its files other numbers. Until its list is known,
		// the status has the one of the last pod.
		ready, _ := conditions.Find(s.Status.Conditions, conditionReady)
		if ready.Reason == reasonStarting || ready.Reason == reasonContainerRestarting {
			return nil
		}
	}
	return slices.DeleteFunc([]selectionMessage{{"pattern", s.programChange()}, {"form", s.formChange()}},
		func(each selectionMessage) bool { return each.message == nil })
}

// programChange returns the message that selects the pattern of the spec. When
// the image doesn't have it, the message is for the pattern that status.form
// counts on, or nil for an image without forms.
func (s *sequencerObject) programChange() []byte {
	selected, found := s.patternNamed()
	if !found && len(s.Status.Forms) > 0 {
		// Otherwise a program goes on with the pattern of an earlier choice.
		selected, found = s.playing(s.Status), true
	}
	if !found || selected.Program < 1 || selected.Program > 128 {
		return nil
	}
	return []byte{0xc0 | byte(s.Spec.Plays.Channel-1), byte(selected.Program - 1)}
}

// ports returns the status of each MidiPort of the machine, without its
// connections.
func (r *routed) ports() map[string]midiPortStatus {
	ports := map[string]midiPortStatus{}
	for name, at := range r.found.jacks {
		ports[name] = at.status
	}
	for name, port := range r.programs.devices(r.machine) {
		if port.Status.Direction != source {
			continue
		}
		_, port.Status.HasProgram = r.wired.senders[name]
		port.Status.Muted = r.wired.muted[name]
		ports[name] = port.Status
	}
	return ports
}

// longestMuteWait is for a clock whose program sends no Bar Marker, and for
// a long bar of a slow one. Two bars of 4/4 at 120 take this long.
const longestMuteWait = 4 * time.Second

// mute applies spec.muted, and at a bar line when the clock runs, so that
// no bar is cut. The caller holds mu.
func (n *node) mute(here programs, bar string) error {
	runs := map[string]bool{}
	senders := wiringOf(n.machine, n.holds, nil).senders
	for _, each := range here.clocks {
		name := each.Metadata.Name
		var known bool
		if runs[name], known = n.clocks.running(name); !known {
			// This is the first pass after a restart.
			_, sent := senders[clockPort(n.machine, name, source)]
			runs[name] = each.Status.Running && sent
		}
	}
	now, waits := map[string]bool{}, map[string]time.Time{}
	for _, each := range here.sequencers {
		name := each.port(n.machine)
		applied, known := n.mutes[name]
		if !known || each.Spec.Clock == bar || !runs[each.Spec.Clock] {
			applied = each.Spec.Muted
		}
		if applied != each.Spec.Muted {
			since, waiting := n.muteWaits[name]
			if !waiting {
				since = time.Now()
				time.AfterFunc(longestMuteWait, n.wake.signal)
			}
			if time.Since(since) >= longestMuteWait {
				applied = each.Spec.Muted
			} else {
				waits[name] = since
			}
		}
		now[name] = applied
	}
	// The program of a Sequencer that was deleted, or that lost its machine,
	// plays until the kubelet has ended the pod, and its claim still asks
	// for the instrument. So it stays muted. When nothing says whether it
	// was, a program that has to end can as well be silent.
	for _, holds := range n.holds {
		for _, h := range holds {
			name := sequencerPort(n.machine, h.Claim.Namespace, h.Sequencer)
			if _, declared := now[name]; h.Sequencer == "" || declared {
				continue
			}
			muted, known := n.mutes[name]
			now[name] = muted || !known && here.knowsSequencers
			if here.knowsSequencers {
				delete(n.publishedMutes, name) // The MidiPort goes too.
			}
		}
	}
	n.mutes, n.muteWaits = now, waits
	return n.recordMutes()
}

// recordMutes writes each mute that the status of a MidiPort doesn't have to
// the file of its claim, and takes it out again once the status has it. The
// caller holds mu.
func (n *node) recordMutes() error {
	var problems []error
	for claim, holds := range n.holds {
		next := slices.Clone(holds)
		changed := false
		for index, h := range next {
			if h.Sequencer == "" {
				continue
			}
			name := sequencerPort(n.machine, h.Claim.Namespace, h.Sequencer)
			muted := n.mutes[name]
			var record *bool
			if published, known := n.publishedMutes[name]; !known || published != muted {
				record = &muted
			}
			if !reflect.DeepEqual(record, h.UnpublishedMute) {
				next[index].UnpublishedMute, changed = record, true
			}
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

// endOfRestarted ends the notes of each program whose container ended
// since the last pass. Its claim stays, so the router sees nothing. The
// caller holds mu.
func (n *node) endOfRestarted(here programs, current map[link]bool) error {
	if !here.knowsSequencers {
		return nil // Nobody knows the restarts.
	}
	restarts := map[claimName]int{}
	for _, each := range here.sequencers {
		restarts[claimName{each.Metadata.Namespace, each.Metadata.Name}] = each.Status.Restarts
	}
	var problems []error
	for claim, holds := range n.holds {
		// The driver can still read what prepare returned.
		holds, changed := slices.Clone(holds), false
		for index, h := range holds {
			count, known := restarts[claimName{h.Claim.Namespace, h.Sequencer}]
			if h.Sequencer == "" || !known || count == h.Restarts {
				continue
			}
			for l := range current {
				if l.from == h.Cable.end() && count > h.Restarts {
					n.ring(l.to, endingOf(midiPortStatus{Channel: h.Channel}))
				}
			}
			holds[index].Restarts, changed = count, true
		}
		if changed {
			n.holds[claim] = holds
			// Without the file, a restart of this program silences the
			// channel once more.
			if err := writeHolds(n.cdi, claim, holds); err != nil {
				problems = append(problems, fmt.Errorf("writing the CDI file: %w", err))
			}
		}
	}
	return errors.Join(problems...)
}

// telling is one kind of message to the program of one port.
type telling struct{ port, what string }

// tellSelections selects the pattern and the form of each Sequencer when one
// changed, or when the program is new. The messages go into the cable of its
// clock and nowhere else, so the synthesizer keeps its own sounds. The caller
// holds mu.
func (n *node) tellSelections(ctx context.Context, now *routed) error {
	told := maps.Clone(n.told)
	n.told = map[telling]string{}
	var problems []error
	for _, each := range now.programs.sequencers {
		name := each.port(n.machine)
		cable := now.wired.readers[name]
		at, there := now.found.ends[destination][cable]
		if !there {
			continue
		}
		ready, _ := conditions.Find(each.Status.Conditions, conditionReady)
		for _, selected := range each.selections() {
			key, mark := telling{name, selected.what}, fmt.Sprintf("%x %s %d %s", selected.message, cable, each.Status.Restarts, ready.Status)
			if told[key] != mark {
				if err := n.router.Send(ctx, at, selected.message); err != nil {
					problems = append(problems, fmt.Errorf("selecting the %s of the Sequencer %s/%s: %w", selected.what, each.Metadata.Namespace, each.Metadata.Name, err))
					continue
				}
			}
			n.told[key] = mark
		}
	}
	return errors.Join(problems...)
}
