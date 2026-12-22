package main

// The last look at the dome. Once StopSite switches the outputs off, an
// open dome can't be closed until a person restores the power. The
// Deactivation step parked the dome in most sessions, but not when a
// person removed the finalizer of the reservation that was about to, or
// opened the dome again since. So StopSite reads each dome first, and
// runs the observatory's deactivation when one is not closed.

import (
	"context"
	"fmt"
	"slices"
	"strconv"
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

// stopsSite reports whether a StopSite step got past the look at the
// domes, so nothing connects the observatory's devices again.
func stopsSite(s *observatory.Step, site string) bool {
	if s == nil {
		return false
	}
	switch s.State {
	case observatory.StepRunning:
		return strings.HasPrefix(s.Summary, siteStopping(site))
	case observatory.StepFailed:
		// The devices are disconnected by then, and some have no power. A
		// retry that finds a dome open removes an empty list (stopSite).
		return s.SwitchedOff != nil
	}
	return ended(s.State)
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
	var domes []*device
	for _, d := range t.deactivatedOn(ref) {
		if d.kind == observatory.DomeKind && d.sessionConnected() && parks(t.ofDevice(d)) {
			domes = append(domes, d)
		}
	}
	r.restorePower(ctx, w, t, ref)
	var out []openDome
	for _, d := range domes {
		for _, h := range r.o.handlesOf(t, ref, []*device{d}) {
			// An earlier try of this step can have disconnected the dome.
			h.changeLink(func(l *link) { l.released = false })
		}
		r.o.structure.notify()
		wait, cancel := context.WithTimeout(ctx, settleWait)
		h, err := r.o.awaitSetUp(wait, w.report, ref, d, handle{})
		cancel()
		if err != nil || h.server == nil {
			out = append(out, openDome{d: d, why: d.kind.Name + " " + d.name() + " does not answer: check its driver, and switch its power on if it is off"})
			continue
		}
		why := notClosed(h)
		if !r.o.detect(ctx, h) {
			if !d.sessionServed() {
				// No driver of a dome ever ran for it, so nothing opened it.
				continue
			}
			why = d.kind.Name + " " + d.name() + " does not say whether it is closed: " + firstNonEmpty(r.o.lackingOf(d), missingInterface(h).Error())
		}
		if why != "" {
			out = append(out, openDome{d: d, h: h, why: why})
		}
	}
	return out
}

// restorePower switches on the outputs that an earlier try of the step
// switched off before it failed, because a dome without power does not
// answer. It leaves every other output as it is: a person can have
// switched off a dome to work on it. A Switch that does not answer is not
// an error here, because the dome's own answer decides.
func (r *runner) restorePower(ctx context.Context, w *stepWork, t *tree, ref serverRef) {
	step := r.step(observatory.StepStopSite)
	if step.SwitchedOff == nil {
		return
	}
	devices := poweredBy(*step.SwitchedOff, t.releasedOn(ref))
	if len(devices) == 0 {
		return
	}
	for _, name := range sortedKeys(outputs(devices)) {
		d, ok := t.device(observatory.SwitchKind, name)
		if !ok {
			continue
		}
		for _, h := range r.o.handlesOf(t, ref, []*device{d}) {
			h.changeLink(func(l *link) { l.released = false })
		}
		r.o.structure.notify()
		wait, cancel := context.WithTimeout(ctx, settleWait)
		_, err := r.o.awaitSetUp(wait, w.report, ref, d, handle{})
		cancel()
		if err != nil {
			r.o.logf("Reservation %s: StopSite: %v", r.name, err)
		}
	}
	// An output that is on again leaves the list, also when the next one
	// fails. A person can switch it off before the step is tried again.
	var left []observatory.Power
	for _, power := range *step.SwitchedOff {
		_, err := r.o.setOutputs(ctx, r.o.snapshot(), poweredBy([]observatory.Power{power}, devices), true)
		if err != nil {
			r.o.logf("Reservation %s: StopSite: switching the outputs on again: %v", r.name, err)
			left = append(left, power)
		}
	}
	step.SwitchedOff = nil
	if len(left) > 0 {
		step.SwitchedOff = &left
	}
	r.save(ctx)
}

// poweredBy returns the devices that one of the outputs powers.
func poweredBy(on []observatory.Power, devices []*device) []*device {
	var out []*device
	for _, d := range devices {
		if p := d.object.Spec.Power; p != nil && slices.Contains(on, *p) {
			out = append(out, d)
		}
	}
	return out
}

// switchedOffBy returns the outputs that a running StopSite step of the
// server's observatory switched off in an earlier try, and false when
// there is no such step. A Switch that connects again during the step
// switches on only these (restore).
func (t *tree) switchedOffBy(ref serverRef) ([]observatory.Power, bool) {
	for _, res := range t.reservations {
		telescope, ok := t.telescopes[res.Spec.Telescope]
		if !ok || ref != (serverRef{observatory.ObservatoryKind, telescope.Spec.Observatory}) {
			continue
		}
		step := findStep(res.Status.Steps, observatory.StepStopSite)
		if step != nil && step.State == observatory.StepRunning && step.SwitchedOff != nil {
			return *step.SwitchedOff, true
		}
	}
	return nil, false
}

// recordOutputs stores the outputs of the devices that are on now, before
// the step switches them off. The API server has the list first, so an
// operator that starts between the two still gives the dome its power
// back.
func (r *runner) recordOutputs(ctx context.Context, w *stepWork, t *tree, ref serverRef, devices []*device) error {
	byswitch := outputs(devices)
	if len(byswitch) == 0 {
		return nil
	}
	list := []observatory.Power{}
	for _, name := range sortedKeys(byswitch) {
		d, ok := t.device(observatory.SwitchKind, name)
		if !ok {
			continue
		}
		for _, h := range r.o.handlesOf(t, ref, []*device{d}) {
			for _, output := range byswitch[name] {
				if p, ok := h.client().Property(h.name, "DIGITAL_OUTPUT_"+strconv.Itoa(int(output))); ok && isOn(p, "ON") {
					list = append(list, observatory.Power{Switch: name, Output: output})
				}
			}
		}
	}
	r.step(observatory.StepStopSite).SwitchedOff = &list
	// The new summary goes into the same write as the list, so
	// `kubectl get -w` prints no line twice.
	w.report(siteStopping(ref.name) + ": switching the outputs off")
	return r.o.send(ctx, w.report, "recording the outputs in the status of the Reservation "+r.name, func() error { return r.save(ctx) })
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
	// A Switch that connects again reads from the store that this step
	// runs (switchedOffBy). The limit is there because an open dome must
	// not wait for a store that is late.
	wait, cancel := context.WithTimeout(ctx, settleWait)
	r.awaitStore(wait, func(res *observatory.Reservation) bool {
		step := findStep(res.Status.Steps, observatory.StepStopSite)
		return step != nil && step.State == observatory.StepRunning
	})
	cancel()
	open := r.openDomes(ctx, w, ref)
	if len(open) == 0 || ctx.Err() != nil {
		return ctx.Err()
	}
	r.o.logf("Reservation %s: StopSite: %s", r.name, whyOpen(open))
	since := r.closesSince(open, site.Metadata.Name)
	t := r.o.snapshot()
	plan := &stepPlan{trigger: observatory.TriggerDeactivation}
	plan.tiers = reversed(siteTiers(t, site, t.deactivatedOn(ref), since))
	runs := &closingRuns{r: r, w: w, plan: plan, ended: map[string]bool{}}
	stop := r.keepPodsToDeactivate(ctx, ref, site.Metadata)
	defer stop()
	runs.runTiers(ctx, 0, len(plan.tiers))
	err := runs.finish()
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
// deactivation runs for. A run of this session that is not Done keeps its
// time, so its actions that are Done stay Done. A dome whose earlier park
// stopped short is safe here: its MoveStopped condition fails the action
// (movestops.go).
func (r *runner) closesSince(open []openDome, site string) time.Time {
	step := r.step(observatory.StepStopSite)
	state := r.o.activity.get(observatoryKey(site))
	since, again := state.since, state.since.IsZero()
	for _, dome := range open {
		run, ok := r.o.runs.get(recordKey(dome.d.kind, dome.d.object.Metadata), observatory.TriggerDeactivation)
		if !ok || run.Since == nil || run.StartTime == nil {
			continue
		}
		if !run.StartTime.Before(*step.StartTime) {
			// This step started the run before an operator restart.
			return *run.Since
		}
		// A run of an earlier night says nothing about this one.
		if state.active || (!run.Since.Equal(state.since) && run.StartTime.Before(r.tookAt())) {
			continue
		}
		since, again = *run.Since, again || ended(run.State)
	}
	switch {
	case state.active:
		return r.o.activity.end(observatoryKey(site), r.tookAt(), stamp(), r.name)
	case again:
		// The run for the recorded time is Done, so only a later time
		// runs the actions again.
		if now := stamp(); now.After(since) {
			return now
		}
		return since.Add(time.Second)
	}
	return since
}
