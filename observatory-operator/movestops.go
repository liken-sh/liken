package main

// The MoveStopped condition. A move that started and did not reach its
// target sets it, and while it is True nothing in the operator moves the
// device: no activation, deactivation, or trigger, in this session or in
// the next. A roof that stopped halfway stays there until a person has
// looked.
//
// A person clears it in one of two ways. The retry annotation on the
// device says that the operator can move it again. A move that completes
// from another client, such as KStars, says that the person has the
// device in hand.
//
// The operator keeps the records in memory, and the status writer copies
// them to the condition, as it does with the runs (runs.go). A run that
// fails for a stopped move changes both in one write of the status.

import (
	"errors"
	"maps"
	"slices"
	"strings"
	"sync"

	"github.com/liken-sh/liken/kubernetes/conditions"
	"github.com/liken-sh/liken/observatory-operator/indi"
	"github.com/liken-sh/liken/observatory-operator/observatory"
)

// moveStop is the state of one device's MoveStopped condition.
type moveStop struct {
	stopped         bool
	reason, message string
	// client is the INDI client that the device was last seen on, and
	// after is the client's sequence number then. A move that completed
	// after it clears the stop.
	client *indi.Client
	after  uint64
}

type moveStops struct {
	mu sync.Mutex
	// stops and interrupted are keyed by recordKey.
	stops map[string]moveStop
	// interrupted has the moves that an earlier operator process may
	// have sent and did not see end: the members that each property was
	// going to. The device's next move judges it, because the run that
	// sent it may not resume, such as when the reservation ended while no
	// operator ran.
	interrupted map[string]map[string][]string
	changed     *changeNotifier
}

func newMoveStops(changed *changeNotifier) *moveStops {
	return &moveStops{stops: map[string]moveStop{}, interrupted: map[string]map[string][]string{}, changed: changed}
}

// stop records that a device stopped short. why is the start of the
// condition's message.
func (s *moveStops) stop(key, why string) {
	s.mu.Lock()
	s.stops[key] = moveStop{stopped: true, reason: observatory.ReasonStoppedShort, message: why}
	s.mu.Unlock()
	s.changed.notify()
}

// clear ends a stop, and returns false when the device had none.
func (s *moveStops) clear(key, reason, message string) bool {
	s.mu.Lock()
	delete(s.interrupted, key)
	was := s.stops[key].stopped
	if was {
		s.stops[key] = moveStop{reason: reason, message: message}
	}
	s.mu.Unlock()
	if was {
		s.changed.notify()
	}
	return was
}

// takeInterrupted returns the members that a property was going to when
// an earlier operator process stopped, once.
func (s *moveStops) takeInterrupted(key, property string) []string {
	s.mu.Lock()
	defer s.mu.Unlock()
	to := s.interrupted[key][property]
	delete(s.interrupted[key], property)
	return to
}

// load reads the stored conditions and the moves that the stored runs
// left unfinished.
func (s *moveStops) load(t *tree) {
	s.mu.Lock()
	defer s.mu.Unlock()
	for _, d := range t.devices {
		key := recordKey(d.kind, d.object.Metadata)
		if c, ok := conditions.Find(d.object.Status.Conditions, observatory.ConditionMoveStopped); ok {
			why := strings.TrimSuffix(c.Message, ". "+howToMoveAgain(d))
			s.stops[key] = moveStop{stopped: c.Status == observatory.ConditionTrue, reason: c.Reason, message: why}
		}
		for _, run := range d.object.Status.Procedures {
			for _, a := range run.Actions {
				if run.State != observatory.StepRunning || a.State != observatory.StepRunning || !a.Moved {
					continue
				}
				s.interrupted[key] = map[string][]string{}
				for state, target := range interfaces[d.kind].states {
					if a.Action != (action{State: state}).String() {
						continue
					}
					s.interrupted[key][target.property] = []string{target.member}
					if shutter := shutterTargets[state]; d.kind == observatory.DomeKind {
						s.interrupted[key][shutter.property] = []string{shutter.member}
					}
				}
			}
		}
	}
}

// forget deletes the records of the devices that are gone, as
// runRecords.forget does.
func (s *moveStops) forget(snapshot func() *tree) {
	s.mu.Lock()
	defer s.mu.Unlock()
	live := map[string]bool{}
	for _, d := range snapshot().devices {
		live[recordKey(d.kind, d.object.Metadata)] = true
	}
	gone := func(key string) bool { return !live[key] }
	maps.DeleteFunc(s.stops, func(key string, _ moveStop) bool { return gone(key) })
	maps.DeleteFunc(s.interrupted, func(key string, _ map[string][]string) bool { return gone(key) })
}

// moveProperties returns the switch properties that move a kind of
// device.
func moveProperties(kind observatory.Kind) []string {
	properties := map[string]bool{}
	for state, target := range interfaces[kind].states {
		if (action{State: state}).moves(kind) {
			properties[target.property] = true
		}
	}
	if kind == observatory.DomeKind {
		properties[shutterTargets[string(observatory.StateParked)].property] = true
	}
	return slices.Sorted(maps.Keys(properties))
}

// stopOf returns the record of a device's stop. It first clears a stop
// whose device has completed a move since: the operator sends no move to
// a stopped device, so a person sent it, or the move that ran out of time
// reached its target after all.
func (o *operator) stopOf(t *tree, d *device) (moveStop, bool) {
	key := recordKey(d.kind, d.object.Metadata)
	o.stops.mu.Lock()
	s, ok := o.stops.stops[key]
	o.stops.mu.Unlock()
	if !s.stopped {
		return s, ok
	}
	ref, placed := t.server(d)
	if !placed {
		ref, placed = t.runningOn(d)
	}
	if !placed {
		return s, ok
	}
	for _, h := range o.handlesOf(t, ref, []*device{d}) {
		if s.client != h.client() {
			// The sequence numbers of another client say nothing about
			// this one.
			s.client, s.after = h.client(), h.client().Sequence()
			o.stops.mu.Lock()
			if now := o.stops.stops[key]; now.stopped {
				o.stops.stops[key] = s
			}
			o.stops.mu.Unlock()
			continue
		}
		for _, property := range moveProperties(d.kind) {
			if h.client().CompletedAt(h.name, property) > s.after {
				o.stops.clear(key, observatory.ReasonMoveComplete, "Another INDI client moved "+h.String()+", and the move ended well")
				return o.stopOf(t, d)
			}
		}
	}
	return s, ok
}

// howToMoveAgain ends the message of a stop.
func howToMoveAgain(d *device) string {
	return "Look at the equipment first. Then set the annotation " + annotationRetry + "=1 on " + d.kind.Name + " " + d.name() +
		", or complete a move from another INDI client. Until then, the operator does not move it"
}

// moveStopped returns the MoveStopped condition of a device, and false
// for a device that never stopped short.
func (o *operator) moveStopped(t *tree, d *device) (observatory.Condition, bool) {
	s, ok := o.stopOf(t, d)
	switch {
	case !ok:
		return observatory.Condition{}, false
	case s.stopped:
		return condition(observatory.ConditionMoveStopped, observatory.ConditionTrue, s.reason, sentence(s.message)+". "+howToMoveAgain(d)), true
	}
	return condition(observatory.ConditionMoveStopped, observatory.ConditionFalse, s.reason, s.message), true
}

// mayMove returns why the operator must not send the device a move, or
// nil.
func (o *operator) mayMove(d *device) error {
	if s, ok := o.stopOf(o.snapshot(), d); ok && s.stopped {
		return errors.New(d.kind.Name + " " + d.name() + " is not moved while its condition " + observatory.ConditionMoveStopped + " is True: " + s.message)
	}
	return nil
}

// stoppedDevices returns the reservation's MoveStopped condition: the
// devices of its telescope and its observatory that stopped short. A
// person who watches only the reservation learns there that the roof can
// be open. It returns nil until a device stops.
func (r *runner) stoppedDevices(t *tree) *observatory.Condition {
	if r.status.Session == nil || r.status.Phase == observatory.ReservationReleased {
		return nil
	}
	refs := []serverRef{{observatory.TelescopeKind, r.res.Spec.Telescope}, {observatory.ObservatoryKind, observatoryOf(t.telescopes[r.res.Spec.Telescope])}}
	var stopped []string
	for _, ref := range refs {
		for _, d := range t.releasedOn(ref) {
			if conditionOf(d.object.Status.Conditions, observatory.ConditionMoveStopped).Status == observatory.ConditionTrue {
				stopped = append(stopped, d.kind.Name+" "+d.name())
			}
		}
	}
	switch {
	case len(stopped) > 0:
		c := condition(observatory.ConditionMoveStopped, observatory.ConditionTrue, observatory.ReasonStoppedShort,
			"Stopped before the end of a move: "+strings.Join(stopped, ", ")+". The MoveStopped condition of each device says what to do")
		return &c
	case r.stopped != nil:
		c := condition(observatory.ConditionMoveStopped, observatory.ConditionFalse, reasonNoneStopped, "No device is stopped in the middle of a move")
		return &c
	}
	return nil
}

const reasonNoneStopped = "NoneStopped"

// storedStop returns the MoveStopped condition in a status, or nil, for
// a new runner to start from.
func storedStop(status observatory.ReservationStatus) *observatory.Condition {
	if c, ok := conditions.Find(status.Conditions, observatory.ConditionMoveStopped); ok {
		return &c
	}
	return nil
}
