package main

// What the operator does for a Recorder with spec.clock. It finds the playback in
// the Studio and the MidiClock, runs the conductor (conductorpod.go), and writes
// status.clock and ClockReady. follow-clock (control/src/follow_clock) starts and
// stops the clock, without the operator.
//
// No session waits for any of it.

import (
	"cmp"
	"errors"
	"fmt"
	"maps"
	"slices"

	"github.com/liken-sh/liken/kubernetes/conditions"
	"github.com/liken-sh/liken/recording-operator/recording"
)

// clockKey is the key of the conductor in what the operator remembers about
// refused creates. The other pods of the Recorder have another one.
func clockKey(r *recording.Recorder) string { return r.Metadata.UID + "-clock" }

// conductorWish is what a conductor needs. sink and node are the Sink's name and
// its machine.
type conductorWish struct {
	sinkWish
	clock      string
	sink, node string
}

// conductorWish finds it in the Studio and among the MidiClocks.
func (o *operator) conductorWish(r *recording.Recorder, c *cluster, wanted *recording.Clock) (conductorWish, *missing) {
	from, unknown := c.studioNamed(r.Metadata.Namespace, r.Spec.Studio)
	if unknown != nil {
		return conductorWish{}, &missing{waiting: *unknown}
	}
	out, _, why := playbackOf(&from, wanted.Playback, "nothing gives the clock its speed")
	if why != nil {
		return conductorWish{}, why
	}
	clock, why := o.midiClockNamed(wanted.Name)
	if why != nil {
		return conductorWish{}, why
	}
	ready, _ := conditions.Find(clock.Status.Conditions, conditionReady)
	switch {
	case clock.Status.Node != "" && out.Node != "" && clock.Status.Node != out.Node:
		return conductorWish{}, &missing{waiting: waiting{reasonClockOnAnotherNode, fmt.Sprintf(
			"The MidiClock %s is on the node %s, and the Sink %s of the playback %s on %s. A program can send a clock only on its own machine. Set spec.nodeName of the MidiClock, or name another one",
			wanted.Name, clock.Status.Node, out.Sink, wanted.Playback, out.Node)}}
	case ready.Status != conditions.True && !clock.sentByItself():
		// With spec.internal, Ready is also about the pod that sends it, and
		// conductorPodState says that.
		said := cmp.Or(ready.Message, "midi-operator hasn't looked at it yet")
		return conductorWish{}, &missing{waiting{reasonMidiClockNotReady, fmt.Sprintf("The MidiClock %s isn't ready: %s", wanted.Name, said)}, true}
	}
	return conductorWish{sinkWish: sinkWish{out.Class, out.Selector}, clock: wanted.Name, sink: out.Sink, node: out.Node}, nil
}

// settleClock takes the conductor of a Recorder one step further, and returns the
// claims for a Sink that it needs.
func (o *operator) settleClock(r *recording.Recorder, c *cluster) ([]string, error) {
	wanted := r.Spec.SendsClock()
	if wanted == nil {
		if err := errors.Join(o.removeConductor(r), o.removeClaims(r, componentConductor)); err != nil {
			return nil, err
		}
		return nil, o.updateRecorder(r, func(s *recording.RecorderStatus) {
			// The last start stays, because a startAt that somebody's keys wrote can too.
			noteStartOf(s)
			s.Clock, s.ConductorAddress = nil, ""
			dropCondition(s, conditionClockReady)
		})
	}
	wish, why := o.conductorWish(r, c, wanted)
	if why == nil && o.images.controlProblem != nil {
		why = &missing{waiting: waiting{reasonControlImageUnknown, sentence(o.images.controlProblem.Error())}}
	}
	used := o.claimsUsedBy(r, conductorName(r))
	if why != nil && (!why.passing || len(used) == 0) {
		if err := errors.Join(o.removeConductor(r), o.removeClaims(r, componentConductor)); err != nil {
			return nil, err
		}
		return nil, o.reportClock(r, wish, nil, "", &why.waiting)
	}
	// A conductor that runs goes on while the answer is on its way.
	needed := used
	var locked *waiting
	if why == nil {
		needed = conductorClaims(r, wish)
		var err error
		locked, err = o.whileNotRefused(clockKey(r), conditionClockReady, func() (*waiting, error) { return o.ensureConductor(r, wish) })
		if err != nil {
			return nil, err
		}
		if locked != nil {
			needed = append(needed, used...)
		} else {
			delete(o.refusals, clockKey(r))
		}
	} else {
		locked = &why.waiting
	}
	if err := o.removeClaims(r, componentConductor, needed...); err != nil {
		return nil, err
	}
	state, address, unready, err := o.conductorPodState(r, c, wanted)
	if err != nil {
		return nil, err
	}
	return needed, o.reportClock(r, wish, state, address, cmp.Or(locked, unready))
}

// conductorPodState returns what the conductor said and where it says it, or why it
// says nothing.
func (o *operator) conductorPodState(r *recording.Recorder, c *cluster, wanted *recording.Clock) (*conductorState, string, *waiting, error) {
	p, why, err := o.programPod(r, componentConductor, conductorName(r), followClockContainer, reasonConductorStarting)
	if p != nil && why == nil {
		why = o.cantStart(p, containerStatus(p, conductorContainer))
	}
	if why != nil || err != nil {
		o.conductors.stop(r.Metadata.UID)
		if why != nil && why.reason == reasonUnschedulable {
			why = cmp.Or(o.sentElsewhere(r, c, wanted), why)
		}
		return nil, "", why, err
	}
	address := recorderAddress(p)
	said := o.conductors.read(r.Metadata.UID, address)
	switch {
	case said.failure != nil:
		return nil, address, &waiting{reasonConductorUnreachable, fmt.Sprintf("The conductor in the pod %s doesn't answer the operator: %v", p.Name, said.failure)}, nil
	case said.state == nil:
		return nil, address, &waiting{reasonConductorStarting, fmt.Sprintf("The conductor in the pod %s hasn't answered yet", p.Name)}, nil
	case said.state.State == conductorConnecting:
		return nil, address, &waiting{reasonConductorStarting, fmt.Sprintf("The conductor in the pod %s is starting: %s", p.Name, said.state.Message)}, nil
	}
	return said.state, address, nil, nil
}

// sentElsewhere returns who sends the MidiClock when this conductor can't have
// it, or nil. Only one claim can have its Destination.
func (o *operator) sentElsewhere(r *recording.Recorder, c *cluster, wanted *recording.Clock) *waiting {
	because := func(who string) *waiting {
		return &waiting{reasonClockSentElsewhere, fmt.Sprintf("%s sends the MidiClock %s, and only one program can. Stop it, or name another MidiClock", who, wanted.Name)}
	}
	for _, key := range slices.Sorted(maps.Keys(c.recorders)) {
		other := c.recorders[key]
		if clock := other.Spec.SendsClock(); other.Metadata.UID != r.Metadata.UID && clock != nil && clock.Name == wanted.Name {
			return because("The Recorder " + key)
		}
	}
	clock, _ := o.midiClockNamed(wanted.Name)
	switch {
	case clock == nil:
		return nil
	case clock.sentByItself():
		return because("midi-operator itself, because spec.internal.running is true,")
	case clock.Status.Running:
		return because("Another pod")
	}
	return nil
}

// reportClock writes status.clock, status.lastStart, and ClockReady.
func (o *operator) reportClock(r *recording.Recorder, wish conductorWish, state *conductorState, address string, why *waiting) error {
	next := conditions.Condition{Type: conditionClockReady, Status: conditions.True, Reason: reasonClockReady,
		Message: fmt.Sprintf("The conductor can send the MidiClock %s at the speed of the Sink %s", wish.clock, wish.sink)}
	if why != nil {
		next.Status, next.Reason, next.Message = conditions.False, why.reason, why.message
	}
	return o.updateRecorder(r, func(s *recording.RecorderStatus) {
		// An older operator wrote only status.clock, and this version's first pass can
		// be the one that takes it away.
		noteStartOf(s)
		s.Clock, s.ConductorAddress = nil, address
		if state != nil {
			s.Clock = state.status()
			if state.Run != "" {
				s.LastStart = &recording.LastStart{StartAt: state.Run, Running: state.isBusy(), Reason: state.Reason, Message: state.Message}
			}
		}
	}, next)
}

// noteStartOf keeps the start of status.clock in status.lastStart, unless it is there.
func noteStartOf(s *recording.RecorderStatus) {
	held := s.Clock
	if held != nil && held.StartAt != "" && (s.LastStart == nil || s.LastStart.StartAt != held.StartAt) {
		s.LastStart = &recording.LastStart{StartAt: held.StartAt, Running: held.Running, Reason: held.Reason, Message: held.Message}
	}
}
