package main

// The moves that an operator restart interrupted. The operator sent a
// dome its unpark, the driver needed a few seconds to answer, and the
// operator restarted in that time. The dome still reports that it is
// parked, and it opens a moment later. When it rains, a closing trigger
// that takes the report for the truth finds nothing to do, and the roof
// stays open.
//
// So while an interrupted move can still start, a device that did not
// leave its position settles nothing. The next move of the device watches
// it: when the device leaves toward where the interrupted move went, that
// is the operator's own move. The operator waits until it has ended, and
// then sends the next one. A dome that closes waits for the mounts in the
// same way (awaitMounts).
//
// An interrupted move can start for as long after its send as its action's
// timeout. The time counts from the send, because the action can have
// waited hours for a condition before it. An action can also have a timeout
// of hours, so the default timeout is the longest time, and an operator
// waits at most interruptedWait after its own start. After that, the
// driver never got the change, and the position counts. A person who opens
// the roof later is not overruled.
//
// The stored record of the interrupted action keeps `moved` and `sentMove`
// until the move is judged, so an operator that restarts again watches too.
// Then both go away. Another operator would otherwise take the
// position after the next move for a stop that nobody made.

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"time"

	"github.com/liken-sh/liken/observatory-operator/indi"
	"github.com/liken-sh/liken/observatory-operator/observatory"
)

// interruptedWait limits how long after its start an operator waits for an
// interrupted move, and how long a move waits for its driver's first answer
// (settle). It is half of the default timeout, so a park that waits for an
// earlier move still has time for its own.
const interruptedWait = observatory.StateTimeout / 2

// interruptedMove is a move that an earlier operator process may have
// sent. to has the members that the property was going to, opens is true
// for an unpark or an opening, and until is when the move can no longer
// start. trigger is the run that sent it, and sent is when, or the zero
// time for a record without `sentMove`.
type interruptedMove struct {
	to      []string
	opens   bool
	until   time.Time
	trigger string
	sent    time.Time
}

// unjudged reports whether `moved` in a run or an action of this state is
// from a move that nobody has judged. A Pending one gave way before it
// could (pendingMove).
func unjudged(state observatory.StepState) bool {
	return state == observatory.StepRunning || state == observatory.StepPending
}

// addInterrupted adds the moves that a recorded action of d may have sent.
// Two runs can have sent the same property, such as an activation that
// unparked the dome and the closing trigger that then parked it. Only the
// later move can still be under way, because the operator sends nothing
// while an earlier change has no answer. The caller holds s.mu.
func (s *moveStops) addInterrupted(d *device, trigger string, a observatory.ActionRun, until time.Time) {
	key := recordKey(d.kind, d.object.Metadata)
	if s.interrupted[key] == nil {
		s.interrupted[key] = map[string]interruptedMove{}
	}
	for state, target := range interfaces[d.kind].states {
		if a.Action != (action{State: state}).String() {
			continue
		}
		targets := []switchTarget{target}
		if d.kind == observatory.DomeKind && shutterMayHaveMoved(a, handle{d: d}, target) {
			targets = append(targets, shutterTargets[state])
		}
		for _, target := range targets {
			move := interruptedMove{to: []string{target.member}, opens: action{State: state}.opens(), until: until, trigger: trigger}
			if a.SentMove != nil {
				if a.SentMove.Property != target.property {
					continue
				}
				move.sent = a.SentMove.Time
			}
			if other, ok := s.interrupted[key][target.property]; !ok || !move.sent.Before(other.sent) {
				s.interrupted[key][target.property] = move
			}
		}
	}
}

// resumes reports whether a recorded action of the run resumes the move that
// it sent before the operator restarted. When another run moved the device
// after it, the position is that run's work, and the action starts again.
func (s *moveStops) resumes(key, trigger string, kind observatory.Kind, a observatory.ActionRun) bool {
	if a.State != observatory.StepRunning || !a.Moved {
		return false
	}
	was, interrupted := s.interruptedMove(key, moveProperty(kind))
	if a.SentMove == nil {
		return interrupted
	}
	if interrupted && was.trigger != trigger {
		return false
	}
	was, interrupted = s.interruptedMove(key, a.SentMove.Property)
	return interrupted && was.trigger == trigger
}

// pendingMove reports whether the record still tells of an interrupted move
// that nobody has judged. A run that gives way keeps it, for an operator
// that restarts before the other run has judged the move.
func (s *moveStops) pendingMove(key, trigger string, a observatory.ActionRun) bool {
	if a.SentMove == nil {
		return false
	}
	was, ok := s.interruptedMove(key, a.SentMove.Property)
	return ok && was.trigger == trigger
}

// mayStartUntil returns when the interrupted move of a recorded action can
// no longer start. A record from an operator that did not write `sentMove`
// has only the start of the action.
func mayStartUntil(a observatory.ActionRun, actions []action) time.Time {
	until := runsUntil(a, actions)
	if a.SentMove != nil {
		until = a.SentMove.Time.Add(min(timeoutOf(a, actions), observatory.StateTimeout))
	}
	if limit := time.Now().Add(interruptedWait); until.After(limit) {
		return limit
	}
	return until
}

// runsUntil returns when a recorded action times out.
func runsUntil(a observatory.ActionRun, actions []action) time.Time {
	if a.StartTime == nil {
		return time.Time{}
	}
	return a.StartTime.Add(timeoutOf(a, actions))
}

// timeoutOf returns the timeout of a recorded action. An action that the
// spec no longer has gets the default timeout.
func timeoutOf(a observatory.ActionRun, actions []action) time.Duration {
	limit := observatory.StateTimeout
	for _, now := range actions {
		if now.String() != a.Action {
			continue
		}
		if own, err := now.timeout(); err == nil {
			limit = own
		}
	}
	return limit
}

// shutterMayHaveMoved reports whether a dome's recorded action can have
// sent the shutter's move, which comes after the dome's own to target. A
// record from an operator that did not write `sentMove` has only the
// summary to tell.
func shutterMayHaveMoved(a observatory.ActionRun, h fmt.Stringer, target switchTarget) bool {
	if a.SentMove != nil {
		return a.SentMove.Property != target.property
	}
	return a.Summary != sentence(target.doing+" "+h.String())
}

// interruptedMove returns the interrupted move of a property that nobody
// has judged yet.
func (s *moveStops) interruptedMove(key, property string) (interruptedMove, bool) {
	s.mu.Lock()
	defer s.mu.Unlock()
	was, ok := s.interrupted[key][property]
	return was, ok
}

// judged ends the interrupted move of a property, and returns whether the
// device has none left.
func (s *moveStops) judged(key, property string) (last bool) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if _, ok := s.interrupted[key][property]; !ok {
		return false
	}
	delete(s.interrupted[key], property)
	return len(s.interrupted[key]) == 0
}

// anyInterrupted reports whether an interrupted move of the device is not
// judged yet.
func (s *moveStops) anyInterrupted(key string) bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	return len(s.interrupted[key]) > 0
}

// mayOpenUntil returns the latest time at which an interrupted unpark or
// opening of the device can still start, and false when the device has no
// interrupted move that nobody has judged.
func (s *moveStops) mayOpenUntil(key string) (until time.Time, ok bool) {
	s.mu.Lock()
	defer s.mu.Unlock()
	for _, was := range s.interrupted[key] {
		ok = true
		if was.opens && was.until.After(until) {
			until = was.until
		}
	}
	return until, ok
}

// judgeInterrupted records that a run learned where the interrupted move
// of the property ended. Call it before the run sends its own change, so
// that one write of the status has both.
func (o *operator) judgeInterrupted(c procCall, property string) {
	key := c.res.record()
	if !o.stops.judged(key, property) {
		return
	}
	for _, run := range o.runs.of(key) {
		o.runs.takeBackMoved(key, run.Trigger)
	}
}

// takeBackMoved removes `moved` from the actions of a run that did not end,
// or that gave way.
func (r *runRecords) takeBackMoved(key, trigger string) {
	run, ok := r.get(key, trigger)
	if !ok || !unjudged(run.State) {
		return
	}
	for i := range run.Actions {
		if unjudged(run.Actions[i].State) {
			run.Actions[i].TakeBackMoved()
		}
	}
	r.put(key, run)
}

// toldOfAMove reports whether a Pending run gave way with an interrupted
// move in its record (pendingMove).
func toldOfAMove(run observatory.ProcedureRun) bool {
	return slices.ContainsFunc(run.Actions, func(a observatory.ActionRun) bool { return a.Moved && a.State == observatory.StepPending })
}

// watch waits until the property leaves the position p, or the
// interrupted move can no longer start.
func (was interruptedMove) watch(ctx context.Context, h handle, p indi.Property, report func(string)) {
	going := indi.Property{Name: p.Name}
	for _, member := range was.to {
		going.Members = append(going.Members, indi.Member{Name: member, Switch: true})
	}
	report("waiting until " + was.until.UTC().Format(time.RFC3339) + " to see whether " + h.String() + " starts the move to " +
		movingTo(h.d.kind, going) + " that was sent before the operator restarted")
	ctx, cancel := context.WithDeadline(ctx, was.until)
	defer cancel()
	_ = h.client().WaitFor(ctx, func(s *indi.Store) bool {
		now, ok := s.Property(h.name, p.Name)
		return !ok || now.State == indi.Busy || !slices.Equal(now.On(), p.On())
	})
}

// opening returns when the unpark or the opening that the operator sent to
// a device can no longer start, and false when no such move is under way.
// For a move that an earlier operator process sent, that is the time of
// interruptedMove. A move of this process ends with its action.
func (o *operator) opening(t *tree, d *device) (time.Time, bool) {
	r := t.ofDevice(d)
	if until, ok := o.stops.mayOpenUntil(r.record()); ok {
		return until, time.Now().Before(until)
	}
	for _, run := range o.runs.of(r.record()) {
		if run.State != observatory.StepRunning {
			continue
		}
		actions := r.actionsOf(run.Trigger)
		for _, a := range run.Actions {
			opens := a.Action == action{State: string(observatory.StateUnparked)}.String() || a.Action == action{State: string(observatory.StateOpen)}.String()
			if until := runsUntil(a, actions); opens && a.Moved && a.State == observatory.StepRunning && time.Now().Before(until) {
				return until, true
			}
		}
	}
	return time.Time{}, false
}

// awaitMounts waits before a dome closes until no mount of its observatory
// has an unpark under way. Such a mount can still report that it is parked,
// and the dome's own lock then lets the dome close over it.
func (o *operator) awaitMounts(ctx context.Context, c procCall, dome *device, report func(string)) error {
	for {
		t := o.snapshot()
		var mount *device
		var until time.Time
		for _, d := range t.devices {
			if d.kind != observatory.MountKind || t.observatoryOf(d.kind, d.name()) != c.res.observatory {
				continue
			}
			if at, ok := o.opening(t, d); ok {
				mount, until = d, at
				break
			}
		}
		if mount == nil {
			return nil
		}
		wait, cancel := context.WithDeadline(ctx, until)
		err := o.waitFor(wait, report, func(t *tree) (bool, string, error) {
			d, ok := t.device(mount.kind, mount.name())
			if !ok {
				return true, "", nil
			}
			_, still := o.opening(t, d)
			return !still, "waiting until " + until.UTC().Format(time.RFC3339) + " for " + mount.kind.Name + " " + mount.name() +
				" to end the unpark that the operator sent, before " + dome.kind.Name + " " + dome.name() + " closes over it", nil
		})
		cancel()
		if err != nil && (ctx.Err() != nil || !errors.Is(err, context.DeadlineExceeded)) {
			return err
		}
	}
}
