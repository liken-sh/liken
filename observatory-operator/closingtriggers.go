package main

// A closing trigger is a trigger of a device whose run only closes or
// parks: it has a `state: Parked` or a `state: Closed`, and nothing that
// opens, unparks, lights, or cools. It closes the roof for the weather,
// so it differs from every other trigger in four ways.
//
//   - It is in force while a session keeps the device connected, in every
//     phase: before the activation ends, during the deactivation, and
//     while the reservation is Failed.
//   - It is tried until the device's move starts. A driver that
//     reconnects, or a mount that still moves, must not leave the roof
//     open for the night. Once the move has started it is never sent
//     again (moves.go).
//   - It goes before the resource's other runs. An activation or an
//     opening trigger that holds the device gives way to it.
//   - Nothing opens or unparks while it holds (heldClosed).
//
// The run's `attempts` counts the tries, and it is more than zero from
// the first try until the condition reports the opposite status. So the
// record also says whether the condition is over: a station that goes
// from False through Unknown to False again is one spell of bad weather,
// and the trigger that closed the roof does not run again for it.

import (
	"context"
	"fmt"
	"time"

	"github.com/liken-sh/liken/observatory-operator/observatory"
)

// The waits between the tries of a closing trigger. The first is short,
// because the roof is open in the rain.
const (
	closingRetryFirst = 10 * time.Second
	closingRetryLimit = 2 * time.Minute
)

// needsDevice reports whether the action acts on the device. A job and a
// notify do not.
func (a action) needsDevice() bool { return a.Job == nil && a.Notify == "" }

// closes reports whether a trigger with these actions is a closing
// trigger of the resource.
func (r resource) closes(actions []action) bool {
	closing := false
	for _, a := range actions {
		if a.needsDevice() && !a.leavesSafe() {
			return false
		}
		closing = closing || a.closes()
	}
	return r.device != nil && closing
}

// closingPeriod returns since when the closing triggers of a device are
// in force, and false when they are not. They start when the first
// session has configured the device, because a dome without its policies
// must not move, and end at the step that disconnects it.
//
// While the Observatory is Active, its time counts too. The reservation
// that started the site can end before the others, and the period must
// not move to a later start then: each closing trigger would run again.
func (o *operator) closingPeriod(t *tree, d *device) (time.Time, bool) {
	var since time.Time
	for _, res := range t.keepers(d) {
		step := observatory.StepConfigure
		if d.recordedOn.kind == observatory.ObservatoryKind {
			step = observatory.StepStartSite
		}
		s := findStep(res.Status.Steps, step)
		if s == nil || s.StopTime == nil || !ended(s.State) {
			continue
		}
		if since.IsZero() || s.StopTime.Before(since) {
			since = *s.StopTime
		}
	}
	if since.IsZero() {
		return since, false
	}
	if state := o.activity.get(observatoryKey(d.recordedOn.name)); d.recordedOn.kind == observatory.ObservatoryKind && state.active && state.since.Before(since) {
		since = state.since
	}
	return since, true
}

// opposite reports whether a condition that a trigger wants at one
// status says that its reason is over. Unknown is no news for a trigger
// on True or False, and any news is the end of a trigger on Unknown.
func opposite(status, want observatory.ConditionStatus) bool {
	return status != want && (status == observatory.ConditionTrue || status == observatory.ConditionFalse)
}

// underway reports whether a run belongs to the period, and its
// condition has not reported the opposite status since.
func underway(run observatory.ProcedureRun, period time.Time) bool {
	return run.Attempts > 0 && run.Since != nil && (run.StartTime == nil || !run.StartTime.Before(period))
}

// closingTrigger is one closing trigger, resolved.
type closingTrigger struct {
	r    resource
	name string
	when observatory.When
	of   target
	wait time.Duration
}

// closingDue evaluates trigger i of r, a closing trigger.
func (o *operator) closingDue(ctx context.Context, t *tree, k *control, r resource, i int, retry bool) time.Time {
	trigger := r.procedures.Triggers[i]
	c, err := t.closingTrigger(r, i, trigger.When)
	if err != nil {
		if _, inForce := o.closingPeriod(t, r.device); inForce {
			o.refuseTrigger(r, triggerName(i), err)
		}
		return time.Time{}
	}
	return o.evaluateClosing(ctx, t, k, c, trigger.Run, retry)
}

// evaluateClosing starts, resumes, or cancels the run of one closing
// trigger. It returns when the trigger has to be evaluated again, or the
// zero time.
func (o *operator) evaluateClosing(ctx context.Context, t *tree, k *control, c closingTrigger, actions []action, retry bool) time.Time {
	key := c.r.record()
	id := key + "/" + c.name
	f := k.inProgress[id]
	period, inForce := o.closingPeriod(t, c.r.device)
	if !inForce {
		if f != nil {
			f.cancel(fmt.Errorf("the session of %s ended", c.r))
		}
		return time.Time{}
	}
	if f != nil {
		return time.Time{}
	}
	want := conditionStatus(c.when.Status)
	conditions, _ := t.conditionsOf(c.of.kind, c.of.name)
	now := conditionOf(conditions, c.when.Type)
	call := procCall{res: c.r, trigger: c.name, condition: conditionText(c.of, c.when), when: c.when, actions: actions,
		period: period, closing: true, rerun: true, attempts: 1}
	start := func(since time.Time) time.Time {
		call.since, call.event = since, o.closingEvent(c, want, since)
		k.inProgress[id] = o.startRun(ctx, call, &k.group)
		return time.Time{}
	}
	run, found := o.runs.get(key, c.name)
	switch {
	case found && run.State == observatory.StepRunning && run.Since != nil && isRunFor(run, *run.Since, period):
		// An operator restart interrupted the run.
		call.attempts = max(run.Attempts, 1)
		return start(*run.Since)
	case found && run.State == observatory.StepPending && underway(run, period):
		// It waited for another run of the device then. closingEvent ends
		// it when the condition reports the opposite by now.
		call.attempts = run.Attempts
		return start(*run.Since)
	case found && underway(run, period):
		if opposite(now.Status, want) {
			run.Attempts = 0
			o.runs.put(key, run)
			return time.Time{}
		}
		if now.Status == want && !run.Since.Equal(now.LastTransitionTime) {
			since := now.LastTransitionTime
			run.Since = &since
			o.runs.put(key, run)
		}
		if run.State != observatory.StepFailed {
			return time.Time{}
		}
		if retry {
			call.afresh = true
			return start(*run.Since)
		}
		at, again := o.nextTry(t, c.r, run, actions)
		if !again || time.Now().Before(at) {
			return at
		}
		call.attempts = run.Attempts + 1
		return start(*run.Since)
	case now.Status != want:
		return time.Time{}
	case found && isRunFor(run, now.LastTransitionTime, period) && ended(run.State):
		return time.Time{}
	}
	if at := now.LastTransitionTime.Add(c.wait); time.Now().Before(at) {
		return at
	}
	return start(now.LastTransitionTime)
}

// nextTry returns when a failed run of a closing trigger is tried again,
// and false when only a person can start it again. That is so after a
// move that started, because somebody may have stopped it, and after a
// job that failed, which runs once.
//
// The wait doubles from closingRetryFirst. It ends early when what the
// run waited for can have changed: the device is Ready again, or a mount
// has parked. A mount whose driver was silent and that comes back parked
// keeps its old transition of Parked, so its Ready counts too.
func (o *operator) nextTry(t *tree, r resource, run observatory.ProcedureRun, actions []action) (time.Time, bool) {
	left := false
	for i, a := range run.Actions {
		if a.State != observatory.StepFailed || i >= len(actions) || !actions[i].needsDevice() {
			continue
		}
		if a.Moved {
			return time.Time{}, false
		}
		left = true
	}
	if !left || run.StopTime == nil || o.mayMove(r.device) != nil {
		return time.Time{}, false
	}
	turned := func(c observatory.Condition) bool {
		return c.Status == observatory.ConditionTrue && c.LastTransitionTime.After(*run.StopTime)
	}
	for _, d := range t.devices {
		ready := conditionOf(d.object.Status.Conditions, observatory.ConditionReady)
		parked := conditionOf(d.object.Status.Conditions, observatory.ConditionParked)
		if (d.key() == r.key() && turned(ready)) ||
			(d.kind == observatory.MountKind && t.observatoryOf(d.kind, d.name()) == r.observatory &&
				(turned(parked) || (parked.Status == observatory.ConditionTrue && turned(ready)))) {
			return time.Now(), true
		}
	}
	wait := closingRetryLimit
	if doublings := run.Attempts - 1; doublings < 5 {
		wait = min(closingRetryFirst<<doublings, closingRetryLimit)
	}
	return run.StopTime.Add(wait), true
}

// closingEvent is conditionEvent for a closing trigger. The event goes on
// while the condition reads Unknown between two reports.
func (o *operator) closingEvent(c closingTrigger, want observatory.ConditionStatus, since time.Time) event {
	ev := o.conditionEvent(c.r, c.of, c.when.Type, want, since)
	ev.over = func(t *tree) error {
		d, ok := t.device(c.r.kind, c.r.name())
		if !ok {
			return fmt.Errorf("%s is gone", c.r)
		}
		if _, inForce := o.closingPeriod(t, d); !inForce {
			return fmt.Errorf("the session of %s ended", c.r)
		}
		conditions, _ := t.conditionsOf(c.of.kind, c.of.name)
		if opposite(conditionOf(conditions, c.when.Type).Status, want) {
			return fmt.Errorf("%s %s is no longer %s", c.of, c.when.Type, want)
		}
		return nil
	}
	return ev
}

// closingMember returns the run of a closing trigger in the event of a
// transition at since. A trigger that already ran for the same spell of
// weather keeps the run that it has.
func (o *operator) closingMember(t *tree, x resource, name string, since time.Time) (membership, bool) {
	period, inForce := o.closingPeriod(t, x.device)
	if !inForce {
		return membership{}, false
	}
	if run, ok := o.runs.get(x.record(), name); ok && underway(run, period) {
		since = *run.Since
	}
	return membership{trigger: name, since: since, period: period}, true
}

// heldClosed returns why a device must not open or unpark now, or "".
// The device's own closing triggers count, and those of each dome of its
// observatory, because a mount that unparks under a dome that must close
// keeps the dome open. A dome that stopped in the middle of a move counts
// too: nobody knows whether the mount clears it.
func (o *operator) heldClosed(t *tree, r resource) string {
	if !o.read.Load() {
		return "the devices to be read after the operator started"
	}
	if r.device == nil {
		return ""
	}
	held := []*device{r.device}
	if site, ok := t.observatories[r.observatory]; ok {
		for _, dome := range domesOf(t, site) {
			if dome.key() != r.key() {
				held = append(held, dome)
			}
		}
	}
	for _, d := range held {
		if s, ok := o.stopOf(t, d); ok && s.stopped {
			return d.kind.Name + " " + d.name() + " to be looked at, because its condition " + observatory.ConditionMoveStopped + " is True"
		}
		x := t.ofDevice(d)
		for i, trigger := range x.procedures.Triggers {
			if !x.closes(trigger.Run) {
				continue
			}
			c, err := t.closingTrigger(x, i, trigger.When)
			if err == nil && o.closingHolds(t, c) {
				return conditionText(c.of, c.when) + " to end, because it closes " + x.String()
			}
		}
	}
	return ""
}

// closingTrigger resolves the condition of trigger i of x.
func (t *tree) closingTrigger(x resource, i int, when observatory.When) (closingTrigger, error) {
	targets, err := t.resolve(x, triggerName(i)+".when", when.Kind, when.Name, false)
	if err != nil {
		return closingTrigger{}, err
	}
	wait, err := triggerWait(triggerName(i), when)
	return closingTrigger{r: x, name: triggerName(i), when: when, of: targets[0], wait: wait}, err
}

// closingHolds reports whether a closing trigger's condition holds, or
// has not ended since the trigger closed for it. It also reads what the
// driver reports now, because the status that the triggers read is
// written up to a second later (statusWindow), and an activation that
// starts in the rain would open the roof in that second.
func (o *operator) closingHolds(t *tree, c closingTrigger) bool {
	period, inForce := o.closingPeriod(t, c.r.device)
	if !inForce {
		return false
	}
	want := conditionStatus(c.when.Status)
	conditions, _ := t.conditionsOf(c.of.kind, c.of.name)
	stored := conditionOf(conditions, c.when.Type)
	if run, ok := o.runs.get(c.r.record(), c.name); ok && underway(run, period) && !opposite(stored.Status, want) {
		return true
	}
	if stored.Status == want && !time.Now().Before(stored.LastTransitionTime.Add(c.wait)) {
		return true
	}
	if d, ok := t.device(c.of.kind, c.of.name); ok && c.wait == 0 {
		live, _ := o.deviceStatus(t, d)
		return conditionOf(live.Conditions, c.when.Type).Status == want
	}
	return false
}

// holdsBack returns why the run's move, which opens or unparks, must not
// be sent now, or "". Beside what holds the device closed, that is the
// condition of the run's own trigger while nobody can read it: a mount
// must not unpark for a dome that nobody sees.
func (o *operator) holdsBack(t *tree, c procCall) string {
	if why := o.heldClosed(t, asNow(t, c)); why != "" || c.event.unread == nil {
		return why
	}
	return c.event.unread(t)
}

// awaitOpening waits until nothing holds the run's move back, and then
// until the action's `requires` hold again. They held before that wait, but
// the dome that a mount requires to be open can have closed since.
//
// A run that can't read its own condition ends Skipped when the event is
// over, such as for a dome that comes back closed. Any other run goes on
// whatever its condition does, but this one has not begun to move, and it
// waits because it does not know whether the dome is still open.
func (o *operator) awaitOpening(ctx context.Context, c procCall, report func(string)) error {
	return c.waits(true, func() error {
		blind := false
		err := o.waitFor(ctx, report, func(t *tree) (bool, string, error) {
			blind = blind || (c.event.unread != nil && c.event.unread(t) != "")
			if blind {
				if over := c.event.over(t); over != nil {
					over = fmt.Errorf("the run stopped, because %w", over)
					c.end(over)
					return false, "", over
				}
			}
			why := o.holdsBack(t, c)
			return why == "", "waiting for " + why, nil
		})
		if err != nil {
			return err
		}
		return o.requirements(ctx, c, c.move.action, report)
	})
}
