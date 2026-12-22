package main

// A run of a procedure: the actions of one trigger of one resource,
// run in order. A run records the transition time of the condition
// that started it, so a trigger runs once for each transition. When an
// operator restart interrupts a run, the run resumes from its record
// and runs each action that has not ended. The actions describe target
// states, so running one again changes only what is still needed.
//
// A resource runs one procedure at a time, including its activation
// and deactivation. A run that becomes due while another run of the
// same resource is in progress waits for it, and its record is Pending
// and names the trigger of the run it waits for.

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"strings"
	"sync/atomic"
	"time"

	"github.com/liken-sh/liken/observatory-operator/observatory"
)

// Reasons of a run's Events. The message of reasonProcedureDone says
// whether the run was Done or Skipped.
const (
	reasonProcedureStarted = "ProcedureStarted"
	reasonProcedureDone    = "ProcedureDone"
	reasonProcedureFailed  = "ProcedureFailed"
)

// membership is the trigger, since, and period that find one
// resource's run record for an event. since and period mean the same
// as in procCall.
type membership struct {
	trigger       string
	since, period time.Time
}

// An event groups the runs that one change starts across several
// resources: one lifecycle step, or one transition of one condition.
// An action's `after` waits only for runs of the same event. member
// returns a resource's run for the event, or false when the resource
// has no run in it, and then `after` does not wait for that resource.
type event struct {
	member func(t *tree, key string) (membership, bool)
	// over returns why the event ended, such as a condition that
	// changed back, or nil while it continues. It is nil for a
	// lifecycle step. A run that has not begun when its event ends
	// never begins, so `after` does not wait for it.
	over func(t *tree) error
	// unread returns what the event waits to read again, such as "Dome lab
	// to report Open", and "" while its condition says something. It is nil
	// for a lifecycle step.
	unread func(t *tree) string
}

// procCall is one run of one trigger of one resource.
type procCall struct {
	res     resource
	trigger string
	// condition is the condition of a trigger in spec.triggers, such
	// as "WeatherStation lab Safe=False", and "" for activation and
	// deactivation. Summaries and Events show it, because a trigger's
	// name, such as triggers[0], tells a person nothing.
	condition string
	// when is the condition that starts a trigger in spec.triggers. It has
	// no Type for activation and deactivation.
	when    observatory.When
	actions []action
	// since is the time of the condition transition that started the
	// run.
	since time.Time
	// period is the start of the resource's current activity, or zero.
	// A record of the same transition that started before period
	// belongs to an earlier activity, so the trigger runs again.
	period time.Time
	// rerun starts a Failed run of the same transition again. The
	// Activation step always sets it, because the session decides when
	// the step runs again. A trigger and a late activation set it only when
	// the resource has the retry annotation.
	rerun bool
	// rerunBefore starts a Failed run of the same transition again when
	// it stopped before this time. The Deactivation step sets it to its
	// start (closingRuns).
	rerunBefore time.Time
	// ending makes the run skip each action on a device that the session
	// never connected. Deactivation sets it, because an activation can
	// fail before it connects every device. For a device that the
	// session connected, the action waits until the device is connected
	// again, and fails if it is not.
	ending bool
	// closing is true for the run of a closing trigger
	// (closingtriggers.go). attempts is the number of this try, and
	// afresh runs every action again that is not Done, a failed job
	// included, because a person asked for it.
	closing  bool
	attempts int32
	afresh   bool
	// again is true when an activation goes on after it gave way to a
	// closing trigger.
	again bool
	// on is the server to act through when the device has left it but
	// its driver still runs there (leaves.go). When on is zero, the run
	// acts through the device's own server.
	on    serverRef
	event event
	// move connects the action that runs now to its record (moves.go).
	// runAction sets it.
	move *moveLog
	// left is closed when the run is canceled while its device moves.
	// runProcedure sets it.
	left *leaving
	// waiting is true while the run's action is in a wait that the run
	// gives up (giveway.go). runToEnd sets it.
	waiting *atomic.Bool
	// end ends the run's turn. The run is Skipped with the cause.
	end context.CancelCauseFunc
}

// leftBehind reports whether cause ends a run that another runner must
// finish: the deactivation of a device that left its server, in the
// steady work of a reservation that ended. A Skipped record would tell
// the runner of another telescope that the device is ready for its
// driver to stop, although a dome can still be on its way to its park.
func (c procCall) leftBehind(cause error) bool {
	return c.on != (serverRef{}) && errors.Is(cause, errEnding)
}

func (c procCall) label() string {
	if c.condition == "" {
		return c.trigger
	}
	return c.trigger + " (" + c.condition + ")"
}

func (c procCall) summary(text string) string {
	if c.condition == "" {
		return sentence(text)
	}
	return "When " + c.condition + ": " + lowerFirst(text)
}

// isRunFor reports whether run is the record of the run for the
// transition at since, in the activity that began at period. A zero
// period matches any activity.
func isRunFor(run observatory.ProcedureRun, since, period time.Time) bool {
	if run.Since == nil || !run.Since.Equal(since) {
		return false
	}
	return period.IsZero() || (run.StartTime != nil && !run.StartTime.Before(period))
}

func ended(state observatory.StepState) bool {
	return state == observatory.StepDone || state == observatory.StepSkipped
}

// sameActions reports whether a run's record lists the actions that the
// spec has now. When the actions changed, a new run starts.
func sameActions(run observatory.ProcedureRun, actions []action) bool {
	return slices.EqualFunc(run.Actions, actions, func(r observatory.ActionRun, a action) bool { return r.Action == a.String() })
}

// settled reports whether the run for the call's transition needs no
// more work: it ended, or it failed and neither rerun nor rerunBefore
// starts it again. For a failed run it returns the failure.
func (o *operator) settled(c procCall) (bool, error) {
	run, found := o.runs.get(c.res.record(), c.trigger)
	if !found || !isRunFor(run, c.since, c.period) || !sameActions(run, c.actions) {
		return false, nil
	}
	switch {
	case ended(run.State):
		return true, nil
	case run.State == observatory.StepFailed && !c.rerun && !(run.StopTime != nil && run.StopTime.Before(c.rerunBefore)):
		return true, fmt.Errorf("%s: %s", c.res, lowerFirst(run.Summary))
	}
	return false, nil
}

// runProcedure runs the actions of one trigger, and returns an error
// that names the resource when an action fails. A run that has begun
// does not stop when its event ends. Only its context stops it, when
// the resource's deactivation begins or the operator stops.
//
// When the context ends while the device moves, runProcedure returns, and
// the run watches the move to its end in the background. It keeps the
// resource until then, so the resource's next run waits for the end of
// the move, and nothing else does.
func (o *operator) runProcedure(ctx context.Context, c procCall) error {
	if len(c.actions) == 0 {
		return nil
	}
	if done, err := o.settled(c); done {
		return err
	}
	c.left = newLeaving()
	ended := make(chan error, 1)
	// The caller is counted in running or is waited for before it, so
	// the count can't start from zero while a stop waits for it.
	o.running.Go(func() { ended <- o.runTurns(ctx, c) })
	select {
	case err := <-ended:
		return err
	case <-c.left.c:
		return context.Cause(ctx)
	}
}

// runTurns runs a procedure, and for an activation again each time it
// gave way to a closing trigger. The step that runs the activation waits
// meanwhile, as it waits for a `requires`.
func (o *operator) runTurns(ctx context.Context, c procCall) error {
	for {
		err := o.runToEnd(ctx, c)
		if !c.goesOn(err) || ctx.Err() != nil {
			return err
		}
		c.again = true
	}
}

func (o *operator) runToEnd(ctx context.Context, c procCall) error {
	key := c.res.record()
	pending := false
	// turn ends when a closing trigger wants the device. ctx ends when
	// nothing wants this run any more.
	turn, end := context.WithCancelCause(ctx)
	defer end(nil)
	c.waiting, c.end = newWaiting(), end
	err := o.runs.acquire(ctx, key, claimOf(c, end), func(holder string) {
		if run, found := o.runs.get(key, c.trigger); found && isRunFor(run, c.since, c.period) &&
			(run.State == observatory.StepRunning || c.again || c.attempts > 1 || run.State == observatory.StepPending && toldOfAMove(run)) {
			// The record says what an earlier turn did: before an
			// operator restart, before a closing trigger went first, or
			// in an earlier try. The run goes on from it.
			return
		}
		pending = true
		o.runs.put(key, pendingRun(c, holder))
	})
	if err != nil {
		if pending && !errors.Is(err, context.Canceled) && !c.leftBehind(err) {
			// The wait ended before the run began, for example because
			// the resource's deactivation began. When the operator is
			// stopping instead, or when another runner takes the run
			// over (leftBehind), the record stays Pending and the run
			// starts later.
			o.runs.put(key, skippedRun(c, err))
		}
		return err
	}
	defer o.runs.release(key)
	if done, err := o.settled(c); done {
		return err
	}
	run, found := o.runs.get(key, c.trigger)
	same := found && isRunFor(run, c.since, c.period) && sameActions(run, c.actions)
	// A run that resumes after a restart has begun already, so it
	// continues even when its event has ended.
	if resumed := same && run.State == observatory.StepRunning; !resumed && c.event.over != nil {
		if why := c.event.over(o.snapshot()); why != nil {
			o.runs.put(key, skippedRun(c, why))
			return nil
		}
	}
	var cooledAt *time.Time
	if found && isRunFor(run, c.since, c.period) {
		cooledAt = coolStart(run)
	}
	switch {
	case same && run.State == observatory.StepRunning:
		// The run resumes after a restart, with no second start Event.
	case same:
		// A Pending or Failed run starts. Actions that ended keep their
		// state and do not run again.
		if now := stamp(); !c.again || run.StartTime == nil {
			run.StartTime = &now
		}
		run.State, run.StopTime, run.Summary = observatory.StepRunning, nil, ""
		for i := range run.Actions {
			if a := &run.Actions[i]; !ended(a.State) && !c.ranOnce(i, *a) {
				a.State, a.StartTime, a.StopTime, a.Summary = observatory.StepPending, nil, nil, ""
			}
		}
		o.procedureStarted(c)
	default:
		now, since := stamp(), c.since
		run = observatory.ProcedureRun{Trigger: c.trigger, Since: &since, State: observatory.StepRunning, StartTime: &now}
		for _, a := range c.actions {
			run.Actions = append(run.Actions, observatory.ActionRun{Action: a.String(), State: observatory.StepPending})
		}
		o.procedureStarted(c)
	}
	run.Attempts = c.attempts
	keepCool(&run, cooledAt)
	o.runs.put(key, run)
	for i := range run.Actions {
		if ended(run.Actions[i].State) || c.ranOnce(i, run.Actions[i]) {
			continue
		}
		if cause := context.Cause(turn); c.goesOn(cause) {
			return o.interrupt(c, &run, i, cause)
		} else if err := c.gaveUp(cause, ""); err != nil {
			return o.failRun(c, &run, i, err)
		}
		err := o.runAction(turn, ctx, c, &run, i)
		if err != nil && c.closing && ctx.Err() == nil && !c.actions[i].needsDevice() {
			// A job that fails must not keep the roof open. The run
			// ends Failed after its other actions.
			run.State, run.StopTime = observatory.StepRunning, nil
			continue
		}
		if err != nil {
			return err
		}
		if cause := context.Cause(turn); c.goesOn(cause) && c.actions[i].opens() {
			// The device opened after the closing trigger asked for it,
			// because a move is watched to its end. It closes next, so
			// this action still has to be done, also when it is the last.
			return o.interrupt(c, &run, i, cause)
		}
	}
	stop := stamp()
	run.State, run.StopTime = observatory.StepDone, &stop
	var did []string
	skippedAll := true
	for _, a := range run.Actions {
		did = append(did, lowerFirst(a.Summary))
		skippedAll = skippedAll && a.State == observatory.StepSkipped
		if a.State == observatory.StepFailed {
			run.State = observatory.StepFailed
		}
	}
	if skippedAll {
		run.State = observatory.StepSkipped
	}
	text := strings.Join(did, "; ")
	run.Summary = c.summary(text)
	o.runs.put(key, run)
	if run.State == observatory.StepFailed {
		// The Event of the failed job names the job. This one says that
		// the device closed all the same.
		o.recorder.Warning(reference(c.res.kind, c.res.meta), reasonProcedureFailed, fmt.Sprintf("Procedure %s ended: %s", c.label(), lowerFirst(text)))
		return fmt.Errorf("%s: %s", c.res, text)
	}
	o.recorder.Normal(reference(c.res.kind, c.res.meta), reasonProcedureDone,
		fmt.Sprintf("Procedure %s %s in %s: %s", c.label(), strings.ToLower(string(run.State)), duration(stop.Sub(*run.StartTime)), lowerFirst(text)))
	return nil
}

// ranOnce reports whether a closing trigger leaves a failed action
// alone when it is tried again: a job or a notify runs once.
func (c procCall) ranOnce(i int, a observatory.ActionRun) bool {
	return c.closing && !c.afresh && a.State == observatory.StepFailed && !c.actions[i].needsDevice()
}

// interrupt records that a run stopped at action i for a cause that is
// not a failure, and returns the cause. A run that another runner
// finishes, or that goes on later, is Pending again. Any other run is
// Skipped.
//
// When an activation gives way to a closing trigger, the device closes
// before the activation goes on, so the actions that opened it have to
// run again.
func (o *operator) interrupt(c procCall, run *observatory.ProcedureRun, i int, cause error) error {
	record, stop := &run.Actions[i], stamp()
	if later := c.goesOn(cause); later || c.leftBehind(cause) {
		if !isCool(*record) || c.move == nil || !c.move.cooling {
			// The start of a cool that sent a setpoint stays, because it
			// says that the camera is cold (cooled).
			record.StartTime = nil
		}
		record.State, record.StopTime, record.Summary = observatory.StepPending, nil, ""
		if later && !o.stops.pendingMove(c.res.record(), c.trigger, *record) {
			record.TakeBackMoved()
		}
		for j := range run.Actions[:i] {
			if a := &run.Actions[j]; later && c.actions[j].opens() {
				*a = observatory.ActionRun{Action: a.Action, State: observatory.StepPending}
			}
		}
		run.State, run.Summary = observatory.StepPending, c.summary("waiting to run again, because the "+cause.Error())
		if later {
			run.Summary = c.summary("waiting to run again, because " + cause.Error())
		}
		o.runs.put(c.res.record(), *run)
		return cause
	}
	record.State, record.Summary = observatory.StepSkipped, sentence(c.notCooled(c.actions[i], cause).Error())
	run.State, run.StopTime, run.Summary = observatory.StepSkipped, &stop, c.summary(cause.Error())
	o.runs.put(c.res.record(), *run)
	return cause
}

// pendingRun returns the record of a run that is waiting for the run of
// another trigger of the same resource to end.
func pendingRun(c procCall, holder string) observatory.ProcedureRun {
	since := c.since
	// The attempts say that a closing trigger is under way (underway). An
	// operator that restarts while the trigger waits for an opening move
	// must not forget it, also when the station no longer reports the rain.
	run := observatory.ProcedureRun{Trigger: c.trigger, Since: &since, State: observatory.StepPending, Attempts: c.attempts,
		Summary: c.summary("waiting for the run of " + holder + " to end")}
	for _, a := range c.actions {
		run.Actions = append(run.Actions, observatory.ActionRun{Action: a.String(), State: observatory.StepPending})
	}
	return run
}

// skippedRun returns the record of a run that never began. why is the
// reason.
func skippedRun(c procCall, why error) observatory.ProcedureRun {
	run := pendingRun(c, "")
	now := stamp()
	run.State, run.StopTime, run.Summary, run.Attempts = observatory.StepSkipped, &now, c.summary(why.Error()+", so the run did not begin"), 0
	for i := range run.Actions {
		run.Actions[i].State = observatory.StepSkipped
	}
	return run
}

// procedureStarted posts the Event of a run's start. A run that goes on,
// or that is tried again, posts none, because a roof that waits for its
// driver would post one every two minutes.
func (o *operator) procedureStarted(c procCall) {
	if c.again || c.attempts > 1 {
		return
	}
	var described []string
	for _, a := range c.actions {
		described = append(described, a.String())
	}
	o.recorder.Normal(reference(c.res.kind, c.res.meta), reasonProcedureStarted,
		fmt.Sprintf("Procedure %s started: %s", c.label(), strings.Join(described, ", ")))
}

// runAction runs action i of a run, and writes the action's progress
// into run's record. ctx is the run's turn, which a closing trigger can
// end, and whole is the context of the whole run.
func (o *operator) runAction(ctx, whole context.Context, c procCall, run *observatory.ProcedureRun, i int) error {
	key, a := c.res.record(), c.actions[i]
	record := &run.Actions[i]
	// When a closing trigger moved the device before this run resumed, it
	// has already judged where the interrupted move ended.
	mayHaveMoved := o.stops.resumes(key, c.trigger, c.res.kind, *record)
	earlier := *record
	mayHaveCooled := isCool(*record) && sentSetpoint(*record)
	now := stamp()
	if !mayHaveMoved || record.StartTime == nil {
		// The action goes on when its move was interrupted, so it keeps
		// its start.
		record.StartTime = &now
	}
	// Without an interrupted move, `moved` is left from one that another
	// run has judged. Kept, it would look like a stop to the next operator.
	if !mayHaveMoved && !o.stops.anyInterrupted(key) {
		record.TakeBackMoved()
	}
	record.State, record.StopTime, record.Summary = observatory.StepRunning, nil, ""
	if a.Cool != nil && !mayHaveCooled {
		record.Summary = sentence(unsentSetpoint)
	}
	o.runs.put(key, *run)
	last := ""
	report := func(message string) {
		last = message
		if a.Cool != nil && !c.move.cooling {
			message = unsent(message)
		}
		if record.Summary != sentence(message) {
			record.Summary = sentence(message)
			o.runs.put(key, *run)
		}
	}
	limit, err := a.timeout()
	summary := ""
	var short stoppedShort
	stopped := false
	c.move = &moveLog{sent: mayHaveMoved, resumed: mayHaveMoved, stored: mayHaveMoved, closes: a.leavesSafe(), earlier: earlier, opens: a.opens(), cooling: mayHaveCooled, run: whole, left: c.left}
	c.move.store = func(ctx context.Context, doing string) error {
		record.Moved, record.Summary = true, sentence(doing)
		record.SentMove = &observatory.SentMove{Property: c.move.property, Time: stamp()}
		o.runs.put(key, *run)
		return o.waitFor(ctx, nil, func(t *tree) (bool, string, error) { return storedMove(t, c, *run, i), "", nil })
	}
	c.move.cools = func(ctx context.Context) error {
		if c.move.cooling {
			return nil
		}
		c.move.cooling = true
		report(last)
		err := o.waitFor(ctx, nil, func(t *tree) (bool, string, error) { return storedCool(t, c, *run, i), "", nil })
		c.move.cooling = err == nil
		return err
	}
	c.move.takeBack = func() {
		record.TakeBackMoved()
		o.runs.put(key, *run)
	}
	if err == nil {
		wait, cancel := context.WithTimeout(ctx, limit)
		watch, stop := context.WithTimeout(o.life, limit)
		defer stop()
		c.move.watch = watch
		summary, err = o.perform(ctx, wait, c, a, place{index: i, start: *run.StartTime, limit: limit}, report)
		stopped = errors.As(err, &short)
		if err != nil && !stopped && !saysWhy(err) && ctx.Err() == nil && errors.Is(wait.Err(), context.DeadlineExceeded) {
			err = fmt.Errorf("%s after %s: %s", strings.ToLower(timedOut), duration(limit), lowerFirst(firstNonEmpty(last, err.Error())))
		}
		cancel()
		if err != nil && c.move.unreachable && ctx.Err() == nil {
			err = fmt.Errorf("%w: %s", err, repairOrGiveUp(c.res.kind, c.res.name()))
		}
	}
	err = c.notCooled(a, err)
	var gaveUp error
	if err != nil && !stopped && !isSkip(err) && o.life.Err() == nil {
		gaveUp = c.gaveUp(context.Cause(ctx), last)
	}
	stop := stamp()
	record.StopTime = &stop
	switch {
	case o.life.Err() != nil && err != nil:
		// The operator is stopping. The run stays Running, and the next
		// operator process resumes it. A move that was sent keeps
		// `moved` and `sentMove`.
		return o.life.Err()
	case stopped:
		o.stops.stop(key, c.move.property, short.why)
	case err != nil && c.goesOn(context.Cause(ctx)):
		// interrupt decides about `moved`.
	case err != nil || !c.move.changed:
		record.TakeBackMoved()
	default:
		record.Moved = true
	}
	switch {
	case gaveUp != nil:
		return o.failRun(c, run, i, gaveUp)
	case err == nil:
		record.State, record.Summary = observatory.StepDone, sentence(summary)
	case isSkip(err):
		record.State, record.Summary = observatory.StepSkipped, sentence(err.Error())
	case !stopped && ctx.Err() != nil && errors.Is(context.Cause(ctx), context.Canceled):
		// The operator is stopping. The run stays Running, and the
		// next operator process resumes it.
		return ctx.Err()
	case !stopped && ctx.Err() != nil:
		// The run's context ended for a reason that is not a failure,
		// such as a reservation that ended during its Activation step,
		// or the resource's deactivation starting during a trigger's
		// run. The run is Skipped with that reason.
		return o.interrupt(c, run, i, context.Cause(ctx))
	default:
		return o.failRun(c, run, i, err)
	}
	o.runs.put(key, *run)
	return nil
}

// failRun records that action i of a run failed, and the run with it.
func (o *operator) failRun(c procCall, run *observatory.ProcedureRun, i int, err error) error {
	record, stop := &run.Actions[i], stamp()
	record.State, record.StopTime, record.Summary = observatory.StepFailed, &stop, sentence(err.Error())
	run.State, run.StopTime = observatory.StepFailed, &stop
	// The summary starts with the action as the YAML spells it, such as
	// "state: Parked", so it is not capitalized.
	text := c.actions[i].String() + ": " + err.Error()
	run.Summary = text
	if c.condition != "" {
		run.Summary = c.summary(text)
	}
	o.runs.put(c.res.record(), *run)
	if c.attempts <= 1 {
		o.recorder.Warning(reference(c.res.kind, c.res.meta), reasonProcedureFailed,
			fmt.Sprintf("Procedure %s failed: %s", c.label(), lowerFirst(text)))
	}
	return fmt.Errorf("%s: %s", c.res, text)
}

// place locates an action within its run, for runJob. index is the
// action's position in the run, and runJob puts it in the Job's name.
// start is the time the run started: a Job with that name created
// before start belongs to an earlier run, so runJob deletes it. limit
// is the action's deadline, and runJob sets it on the Job.
type place struct {
	index int
	start time.Time
	limit time.Duration
}

// perform waits for the action's `requires` and `after`, and then
// performs the action. wait is ctx with the action's deadline.
func (o *operator) perform(ctx, wait context.Context, c procCall, a action, at place, report func(string)) (string, error) {
	c.move.turn, c.move.action = wait, a
	if c.move.sent {
		// The move may have started before the operator restarted, so
		// its waits are over.
		wait = c.move.watch
	} else if err := c.waits(!c.keepsWaiting(a), func() error {
		if err := o.requirements(wait, c, a, report); err != nil {
			return err
		}
		return o.predecessors(wait, c, a, report)
	}); err != nil {
		return "", err
	}
	if a.Job != nil {
		// A job needs no device, so any resource can run one.
		return o.runJob(wait, c, *a.Job, at, report)
	}
	if a.Notify != "" {
		// A notify action needs no device either. It is done once the
		// run records it, and the status writer sets AttentionNeeded
		// from the record (attention.go).
		return "notified: " + a.Notify, nil
	}
	if c.res.device == nil {
		return "", fmt.Errorf("a %s has no %s", c.res.kind.Name, a)
	}
	h, err := o.deviceHandle(wait, c, a, report)
	if err != nil {
		c.move.unreachable = c.ending && a.leavesSafe() && o.sessionServed(c)
		if isSkip(err) && c.move.unreachable {
			// A Skipped action ends the step well, and the reservation
			// would report SafeToPowerOff with a mount unparked or a
			// sensor cold.
			err = fmt.Errorf("not done: %s", err.Error())
		}
		return "", err
	}
	summary, err := o.act(ctx, wait, c, h, a, report)
	return summary, o.explainRefusal(c, h, a, err)
}

// repairOrGiveUp says how a person ends a session with a device that can't
// park, close, or warm. A mount keeps the dome open until the Mount is
// gone, because removing its deactivation would let the dome close on it.
func repairOrGiveUp(kind observatory.Kind, name string) string {
	const repair = "repair it and retry, or "
	switch kind {
	case observatory.MountKind:
		return repair + "park it by hand, delete the Mount, remove the finalizer " + observatory.Finalizer + " from it, and retry"
	case observatory.DomeKind, observatory.DustCapKind:
		return repair + "close it by hand, remove spec.deactivation from " + kind.Name + " " + name + ", and retry"
	}
	return repair + "remove spec.deactivation from " + kind.Name + " " + name + " and retry"
}

// sessionServed reports whether the call's device can have moved,
// opened, or cooled in this session.
func (o *operator) sessionServed(c procCall) bool {
	d, ok := o.snapshot().device(c.res.kind, c.res.name())
	return ok && d.sessionServed()
}

// asNow returns the call's resource from the current tree, so that
// `requires` and `after` resolve against the current specs. A call with
// `on` set keeps the resource as it was, because the device has left
// its server and the run still acts there.
func asNow(t *tree, c procCall) resource {
	if c.on != (serverRef{}) {
		return c.res
	}
	if r, ok := t.resource(c.res.kind, c.res.name()); ok {
		return r
	}
	return c.res
}

// conditionStatus returns the status that a reference requires. It
// defaults to True.
func conditionStatus(s observatory.ConditionStatus) observatory.ConditionStatus {
	if s == "" {
		return observatory.ConditionTrue
	}
	return s
}

// requirements waits until each condition in the action's `requires` holds.
func (o *operator) requirements(ctx context.Context, c procCall, a action, report func(string)) error {
	if len(a.Requires) == 0 {
		return nil
	}
	return o.waitFor(ctx, report, func(t *tree) (bool, string, error) {
		from := asNow(t, c)
		for i, req := range a.Requires {
			targets, err := t.resolve(from, fmt.Sprintf("requires[%d]", i), req.Kind, req.Name, false)
			if err != nil {
				return false, "", err
			}
			conditions, _ := t.conditionsOf(targets[0].kind, targets[0].name)
			want := conditionStatus(req.Status)
			held := conditionOf(conditions, req.Type)
			ended, why := false, ""
			if c.needsTonight(a) {
				ended, _, why = o.setUpEnded(t, targets[0], held)
			}
			if held.Status != want || ended {
				return false, fmt.Sprintf("waiting for %s %s=%s%s", targets[0], req.Type, want, why), nil
			}
		}
		return true, "", nil
	})
}

// predecessors waits until the run of each resource in the action's
// `after` has ended, for the same event. It skips the resource itself
// and each resource with no run for the event, and fails the action
// when one of those runs failed, except in a deactivation.
func (o *operator) predecessors(ctx context.Context, c procCall, a action, report func(string)) error {
	if len(a.After) == 0 || c.event.member == nil {
		return nil
	}
	return o.waitFor(ctx, report, func(t *tree) (bool, string, error) {
		from := asNow(t, c)
		for i, ref := range a.After {
			targets, err := t.resolve(from, fmt.Sprintf("after[%d]", i), ref.Kind, ref.Name, true)
			if err != nil {
				return false, "", err
			}
			for _, g := range targets {
				m, ok := c.event.member(t, g.key())
				if !ok || g.key() == from.key() {
					continue
				}
				x, _ := t.resource(g.kind, g.name)
				run, found := o.runs.get(x.record(), m.trigger)
				recorded := found && isRunFor(run, m.since, m.period)
				switch {
				case recorded && run.State == observatory.StepFailed && (c.ending || c.closing):
					// The order holds here too, but a dust cap that sticks
					// must not keep the mount from its park. The dome's
					// lock judges whether it can close over a mount that
					// failed to park.
					continue
				case recorded && run.State == observatory.StepFailed:
					return false, "", fmt.Errorf("after[%d]: %s failed: %s", i, g, lowerFirst(run.Summary))
				case recorded && ended(run.State):
					continue
				case c.closing && g.kind == observatory.MountKind && o.silentAndParked(t, g.name):
					// The mount's own run waits for its driver until its
					// timeout, and the rain must not wait for that.
					continue
				case !recorded && c.event.over != nil && c.event.over(t) != nil:
					// The event ended before this resource's run began,
					// so that run never begins.
					continue
				}
				return false, "waiting for " + g.String(), nil
			}
		}
		return true, "", nil
	})
}

// podReady reports whether the pod that runs the device's driver is
// ready.
func (t *tree) podReady(d *device) bool {
	_, p, ok := t.podOf(d)
	return ok && p.ready()
}

// actsThrough returns the server that a run reaches its device through.
func (o *operator) actsThrough(t *tree, c procCall, d *device) (serverRef, bool) {
	if c.on != (serverRef{}) {
		return c.on, true
	}
	ref, placed := t.server(d)
	if !placed && c.ending {
		// A device that a person deleted, or whose OpticalTrain a
		// person deleted, has no server, but its driver still runs on
		// the server it left, and deactivation acts through it.
		return t.runningOn(d)
	}
	return ref, placed
}

// deviceHandle returns the connected INDI device that serves the
// call's resource. It skips the action when the operator refuses to
// serve the resource, when the resource has no server, and when the
// device does not have the resource's INDI interface. A refusal and a
// missing interface already show as Error in the resource's status,
// so a skip lets the rest of the telescope continue. When the device
// is not connected, a run with `ending` set waits for it, or skips the
// action when the session never connected the device. Any other run
// fails the action.
func (o *operator) deviceHandle(ctx context.Context, c procCall, a action, report func(string)) (handle, error) {
	t := o.snapshot()
	d, ok := t.device(c.res.kind, c.res.name())
	if !ok {
		return handle{}, fmt.Errorf("%s is gone", c.res)
	}
	if refusal := t.ownershipOf(d).refusal; refusal != "" && c.on == (serverRef{}) {
		return handle{}, skip(fmt.Sprintf("%s is not served: %s", c.res, refusal))
	}
	ref, placed := o.actsThrough(t, c, d)
	if !placed {
		return handle{}, skip(fmt.Sprintf("%s is not installed", c.res))
	}
	var h handle
	// A move that may have started is not over because the connection
	// is, so its action waits for the device too.
	if c.ending || c.move.sent {
		live, _ := o.connectedHandles(ctx, report, t, ref, []*device{d})
		switch {
		case len(live) > 0:
			h = live[0]
		case !d.sessionConnected():
			return handle{}, skip(fmt.Sprintf("the session never connected %s", c.res))
		case c.on != (serverRef{}) && !t.podReady(d):
			// A person deleted the device and its pod does not run, so
			// nothing will start its driver again.
			return handle{}, fmt.Errorf("%s is not connected, and its pod does not run", c.res)
		}
	} else {
		byKey, err := o.waitDefined(ctx, report, nil, ref, []*device{d})
		if err != nil {
			return handle{}, err
		}
		h = byKey[d.key()]
		if !h.connected() {
			return handle{}, fmt.Errorf("%s is not connected", c.res)
		}
	}
	// A driver that has just restarted may be connected and still lack
	// the policies that keep a roof off a telescope.
	h, err := o.awaitSetUp(ctx, report, ref, d, h)
	if err != nil {
		return handle{}, err
	}
	if h.server == nil {
		return handle{}, fmt.Errorf("%s is not connected", c.res)
	}
	// After an operator restart, the server sends each device's
	// definitions again, and an interface's properties can arrive after
	// CONNECTION, so detect waits for them.
	if !o.detect(ctx, h) {
		return handle{}, skip(firstNonEmpty(o.lackingOf(h.d), missingInterface(h).Error()))
	}
	return h, nil
}
