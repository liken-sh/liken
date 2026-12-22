package main

// The last look at the dome. Once StopSite switches the outputs off, an
// open dome can't be closed until a person restores the power. The
// Deactivation step parked the dome in most sessions, but not when a
// person removed the finalizer of the reservation that was about to, or
// opened the dome again since. So StopSite reads each dome first, and
// runs the observatory's deactivation when one is not closed.

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"strings"
	"time"

	"github.com/liken-sh/liken/observatory-operator/observatory"
)

// siteStopLimit limits the part of StopSite that stops the observatory.
// It starts after closeSite, because the timeouts of the dome's own
// actions limit that part.
const siteStopLimit = 5 * time.Minute

// siteStopping starts the summary of a StopSite step that found the
// domes closed and stops the observatory. After an operator restart, it
// tells the new operator that the dome can be disconnected and without
// power because of this step.
func siteStopping(site string) string { return "Stopping Observatory " + site }

// stopsSite reports whether a StopSite step is past the look at the
// domes, so nothing connects the observatory's devices again.
func stopsSite(s *observatory.Step, site string) bool {
	return s != nil && (ended(s.State) || (s.State == observatory.StepRunning && strings.HasPrefix(s.Summary, siteStopping(site))))
}

// openDome is a dome that is not closed, or that does not say so.
type openDome struct {
	d *device
	// h is the zero handle when the dome does not answer.
	h   handle
	why string
}

// openDomes returns the domes of the server that their deactivation
// parks and that are not parked now, that move, that have an open
// shutter, or that do not answer. A dome that the session never
// connected is left out, because nothing can move it.
func (r *runner) openDomes(ctx context.Context, w *stepWork, ref serverRef) []openDome {
	t := r.o.snapshot()
	var out []openDome
	for _, d := range t.deactivatedOn(ref) {
		if d.kind != observatory.DomeKind || !d.sessionConnected() || !parks(t.ofDevice(d)) {
			continue
		}
		for _, h := range r.o.handlesOf(t, ref, []*device{d}) {
			// An earlier try of this step can have disconnected the dome.
			h.changeLink(func(l *link) { l.released = false })
		}
		r.o.structure.notify()
		wait, cancel := context.WithTimeout(ctx, settleWait)
		h, err := r.o.awaitSetUp(wait, w.report, ref, d, handle{})
		cancel()
		if err != nil || h.server == nil {
			out = append(out, openDome{d: d, why: d.kind.Name + " " + d.name() + " does not answer"})
			continue
		}
		if why := notClosed(h); h.serving() && why != "" {
			out = append(out, openDome{d: d, h: h, why: why})
		}
	}
	return out
}

func parks(r resource) bool {
	for _, a := range r.actionsOf(observatory.TriggerDeactivation) {
		if a.State == string(observatory.StateParked) {
			return true
		}
	}
	return false
}

// notClosed returns why a dome is not closed, or "". A roll-off roof has
// no shutter, so it is closed when it is parked.
func notClosed(h handle) string {
	for _, rule := range stateRules[observatory.DomeKind] {
		p, ok := h.client().Property(h.name, rule.property)
		if !ok {
			continue
		}
		want := observatory.ConditionFalse
		if rule.condition == observatory.ConditionParked {
			want = observatory.ConditionTrue
		}
		if c := rule.read(p, h.String()); c.Status != want {
			return c.Message
		}
	}
	return ""
}

// closeSite runs the observatory's deactivation when a dome is not
// closed, and returns an error when a dome is still not closed after
// it. The step then fails, and the observatory keeps its power. The
// caller holds the site's lock.
func (r *runner) closeSite(ctx context.Context, w *stepWork, site *observatory.Observatory) error {
	ref := serverRef{observatory.ObservatoryKind, site.Metadata.Name}
	open := r.openDomes(ctx, w, ref)
	if len(open) == 0 || ctx.Err() != nil {
		return ctx.Err()
	}
	r.o.logf("Reservation %s: StopSite: %s", r.name, whyOpen(open))
	since, err := r.closesSince(open, site.Metadata.Name)
	if err != nil {
		return fmt.Errorf("%s: %w", whyOpen(open), err)
	}
	t := r.o.snapshot()
	plan := &stepPlan{trigger: observatory.TriggerDeactivation}
	plan.tiers = reversed(siteTiers(t, site, t.deactivatedOn(ref), since))
	runs := &closingRuns{r: r, w: w, plan: plan, ended: map[string]bool{}}
	stop := r.keepPodsToDeactivate(ctx, ref, site.Metadata)
	defer stop()
	runs.runTiers(ctx, 0, len(plan.tiers))
	err = runs.finish()
	if ctx.Err() != nil {
		return ctx.Err()
	}
	if err != nil {
		return fmt.Errorf("%s: %w", whyOpen(open), err)
	}
	if open = r.openDomes(ctx, w, ref); len(open) > 0 && ctx.Err() == nil {
		return fmt.Errorf("%s after its deactivation", whyOpen(open))
	}
	return ctx.Err()
}

func whyOpen(open []openDome) string {
	var why []string
	for _, dome := range open {
		why = append(why, dome.why)
	}
	return strings.Join(why, "; ")
}

// closesSince returns the time of the transition that the observatory's
// deactivation runs for. It returns an error, and leaves the domes as
// they are, when a park of an open dome started before this step and did
// not end well. A person may have stopped it, and may still be beside
// the dome, so only a person's retry sends that park again.
//
// The step's own record keeps what stopped it, because the record
// outlasts an operator restart. A failed action in the record of a step
// that starts now tells that a person retried it.
func (r *runner) closesSince(open []openDome, site string) (time.Time, error) {
	step := r.step(observatory.StepStopSite)
	retried := slices.ContainsFunc(step.Actions, func(a observatory.StepAction) bool { return a.State == observatory.StepFailed })
	state := r.o.activity.get(observatoryKey(site))
	since, again := state.since, state.since.IsZero()
	var stopped []string
	for _, dome := range open {
		run, ok := r.o.runs.get(recordKey(dome.d.kind, dome.d.object.Metadata), observatory.TriggerDeactivation)
		if !ok || run.Since == nil || run.StartTime == nil {
			continue
		}
		if !run.StartTime.Before(*step.StartTime) {
			// This step started the run before an operator restart.
			return *run.Since, nil
		}
		// A run of an earlier night says nothing about this one.
		if state.active || (!run.Since.Equal(state.since) && run.StartTime.Before(r.tookAt())) {
			continue
		}
		if !retried && r.o.parkStoppedShort(dome, run) {
			why := "an earlier park did not finish: " + lowerFirst(firstNonEmpty(run.Summary, "interrupted"))
			stopped = append(stopped, why)
			now := stamp()
			step.Actions = append(step.Actions, observatory.StepAction{Kind: dome.d.kind.Name, Name: dome.d.name(),
				ActionRun: observatory.ActionRun{Action: parkAction, State: observatory.StepFailed, StopTime: &now, Summary: sentence(why)}})
		}
		since, again = *run.Since, again || ended(run.State)
	}
	switch {
	case len(stopped) > 0:
		return time.Time{}, errors.New(strings.Join(stopped, "; "))
	case state.active:
		return r.o.activity.end(observatoryKey(site), r.tookAt(), stamp(), r.name), nil
	case again:
		// The run for the recorded time is Done, so only a later time
		// runs the actions again.
		if now := stamp(); now.After(since) {
			return now, nil
		}
		return since.Add(time.Second), nil
	}
	return since, nil
}

// parkStoppedShort reports whether a run that is not Done may have sent
// the dome its park. A dome that still moves to its park has not stopped.
func (o *operator) parkStoppedShort(dome openDome, run observatory.ProcedureRun) bool {
	if run.State == observatory.StepFailed {
		return true
	}
	if run.State != observatory.StepRunning || dome.h.server == nil {
		// deviceHandle judges an interrupted run once the dome answers.
		return false
	}
	for _, a := range run.Actions {
		if a.Action == parkAction && a.State == observatory.StepRunning && !strings.HasPrefix(a.Summary, waitingFor) {
			return !o.atOrMovingTo(dome.h, action{State: string(observatory.StateParked)})
		}
	}
	return false
}
