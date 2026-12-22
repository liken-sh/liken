package main

// An INDI camera driver takes a cooler setpoint written to
// CCD_TEMPERATURE, cools or warms toward it, and reports the sensor's
// temperature in the same property.

import (
	"context"
	"errors"
	"fmt"
	"math"
	"strings"
	"time"

	"github.com/liken-sh/liken/observatory-operator/indi"
	"github.com/liken-sh/liken/observatory-operator/observatory"
)

// noCoolerOn starts each text that says that a camera has no cooler. The
// record of a skipped cool has it, and cooled looks for it there.
const noCoolerOn = "no cooler on "

// noCooler returns why the operator cannot set the camera's cooler, or
// "" when it can.
func noCooler(ctx context.Context, h handle) string {
	p, ok := h.property(ctx, "CCD_TEMPERATURE")
	switch {
	case !ok:
		return noCoolerOn + h.String() + ": no CCD_TEMPERATURE"
	case p.Perm == indi.ReadOnly:
		return noCoolerOn + h.String() + ": CCD_TEMPERATURE is read-only"
	}
	return ""
}

// unsentSetpoint ends the summary of a cool that has sent the camera no
// setpoint, while it runs and after it ended, such as one that waits for
// its requires. cooled looks for it. The operator removes it from the
// stored record before it sends the setpoint (moveLog.cools), so an operator
// that restarts knows whether the camera can be cold.
const unsentSetpoint = "sent no setpoint"

// unsent adds unsentSetpoint to the text of a cool.
func unsent(message string) string {
	if message == "" {
		return unsentSetpoint
	}
	return message + "; " + unsentSetpoint
}

// noSwitch is in the summary of a cool on a camera whose driver defines no
// CCD_COOLER. warm looks for it (neverHadSwitch).
const noSwitch = "which has no CCD_COOLER"

// storedCool reports whether the API server has the record of a cool that
// is about to send its setpoint.
func storedCool(t *tree, c procCall, run observatory.ProcedureRun, i int) bool {
	return storedAction(t, c, run, i, sentSetpoint)
}

// notCooled adds unsentSetpoint to the error of a cool that certainly sent
// nothing. The text about a camera with no cooler says so already.
func (c procCall) notCooled(a action, err error) error {
	if err == nil || a.Cool == nil || c.move.cooling || strings.HasPrefix(err.Error(), noCoolerOn) {
		return err
	}
	return fmt.Errorf("%w; %s", err, unsentSetpoint)
}

// mayBeCold reports whether the session that has the camera cooled it and
// did not warm it since, by the records of the camera's runs. An operator
// that restarted knows it too, because it loads the runs.
func (o *operator) mayBeCold(d *device) bool {
	return cooled(o.runs.of(recordKey(d.kind, d.object.Metadata)), o.snapshot().sessionStart(d))
}

// neverHadSwitch reports whether each cool of the session that can have
// sent a setpoint found a camera with no CCD_COOLER. One that doesn't say
// so can have seen the switch, before the driver lost it. The records are
// what a restarted operator still has, and the driver itself can't tell:
// one that lost the switch looks the same.
func (o *operator) neverHadSwitch(d *device) bool {
	since := o.snapshot().sessionStart(d)
	never := false
	for _, run := range o.runs.of(recordKey(d.kind, d.object.Metadata)) {
		for _, a := range run.Actions {
			if !isCool(a) || !sentSetpoint(a) || a.StartTime.Before(since) || strings.HasPrefix(a.Summary, sentence(noCoolerOn)) {
				continue
			}
			if !strings.Contains(a.Summary, noSwitch) {
				return false
			}
			never = true
		}
	}
	return never
}

// cooled reports whether a cool action after since can have sent a
// setpoint, with no warm that was done after it. A cool that failed, or
// that the end of the session cut short, counts, unless its record says
// that it sent nothing.
//
// The runs keep one record for each trigger, and a trigger's next run
// overwrites the record of the last one. So when the last run of a trigger
// cooled nothing, an earlier one can have, and the camera counts as cold.
// The activation has one record in a session, and its retry keeps the
// start of a cool that sent a setpoint (keepCool).
func cooled(runs []observatory.ProcedureRun, since time.Time) bool {
	var cold, warmed time.Time
	for _, run := range runs {
		for _, a := range run.Actions {
			began := a.StartTime
			if began == nil {
				began = run.Since
			}
			switch {
			case began == nil || began.Before(since):
			case isCool(a):
				if strings.HasPrefix(a.Summary, sentence(noCoolerOn)) || (!sentSetpoint(a) && run.Trigger == observatory.TriggerActivation) {
					continue
				}
				if began.After(cold) {
					cold = *began
				}
			case strings.HasPrefix(a.Action, "warm: "):
				if a.State == observatory.StepDone && began.After(warmed) {
					warmed = *began
				}
			}
		}
	}
	return cold.After(warmed)
}

func isCool(a observatory.ActionRun) bool { return strings.HasPrefix(a.Action, "cool: ") }

// sentSetpoint reports whether a cool can have sent a setpoint.
func sentSetpoint(a observatory.ActionRun) bool {
	return a.StartTime != nil && !strings.HasSuffix(strings.ToLower(a.Summary), unsentSetpoint)
}

// coolStart returns when a cool action of the run started that can have
// sent a setpoint, or nil.
func coolStart(run observatory.ProcedureRun) *time.Time {
	for _, a := range run.Actions {
		if isCool(a) && sentSetpoint(a) && !strings.HasPrefix(a.Summary, sentence(noCoolerOn)) {
			return a.StartTime
		}
	}
	return nil
}

// keepCool gives the cool action of a run that starts again the start of
// its earlier attempt. The new attempt can end before it sends anything,
// and the camera is then still cold from the earlier one.
func keepCool(run *observatory.ProcedureRun, start *time.Time) {
	for i := range run.Actions {
		if a := &run.Actions[i]; isCool(*a) && a.StartTime == nil {
			a.StartTime = start
		}
	}
}

// sessionStart returns when the reservation that has the device took its
// telescope. It returns the zero time for a device of an observatory,
// because several reservations share it, and the one that cooled it can
// be over.
func (t *tree) sessionStart(d *device) time.Time {
	if d.record == nil || d.recordedOn.kind != observatory.TelescopeKind {
		return time.Time{}
	}
	for _, name := range sortedNames(t.reservations) {
		res := t.reservations[name]
		if !holds(res) || res.Spec.Telescope != d.recordedOn.name {
			continue
		}
		if s := findStep(res.Status.Steps, observatory.StepWait); s.StopTime != nil {
			return *s.StopTime
		}
	}
	return time.Time{}
}

// coolerOffLimit is the deadline for switching off the cooler at the
// end of warm. warm can get there after the action's timeout has
// passed, so the switch-off needs a deadline of its own.
const coolerOffLimit = 30 * time.Second

// within returns the tolerance around the setpoint in degrees Celsius.
func within(t observatory.Temperature) float64 {
	if t.Within <= 0 {
		return observatory.DefaultWithin
	}
	return t.Within
}

// errNoTemperature is returned while the camera reports no temperature
// that anybody can read.
var errNoTemperature = errors.New("the camera reports no temperature")

// propertyStore is what a client and its store have in common.
type propertyStore interface {
	Property(device, name string) (indi.Property, bool)
}

// sensorTemperature returns the sensor's temperature in degrees Celsius.
// It returns false when the driver does not define CCD_TEMPERATURE, and
// when it reports a value that is not a number, as a driver can when it
// can't read the sensor.
func sensorTemperature(s propertyStore, device string) (float64, bool) {
	p, ok := s.Property(device, "CCD_TEMPERATURE")
	if !ok {
		return 0, false
	}
	now, ok := number(p, "CCD_TEMPERATURE_VALUE")
	return now, ok && !math.IsNaN(now) && !math.IsInf(now, 0)
}

// lostCamera reports whether err says that the camera went away: its
// driver, its server, or the connection to them.
func lostCamera(err error) bool {
	for _, lost := range []error{errNoTemperature, indi.ErrDisconnected, indi.ErrNotConnected, indi.ErrDeleted, indi.ErrNotDefined} {
		if errors.Is(err, lost) {
			return true
		}
	}
	return false
}

// throughLosses runs a cool on the camera, and runs it again on the camera
// that returns each time the camera goes away, until ctx ends. A driver
// that restarts has lost its setpoint, and so has a camera that lost its
// power, so work must send the setpoint again and can't only wait for the
// temperature. ctx has the action's deadline.
func (o *operator) throughLosses(ctx context.Context, c procCall, h handle, report func(string), work func(handle) (string, error)) (string, error) {
	for {
		summary, err := work(h)
		if !lostCamera(err) || ctx.Err() != nil {
			return summary, err
		}
		h, err = o.cameraAgain(ctx, c, h, report)
		if err != nil {
			// Nobody knows how cold the sensor is, so at the end of a
			// session the failure says how a person can go on.
			c.move.unreachable = c.ending
			return "", err
		}
	}
}

// warmUps limits how long a warm goes on with a camera that comes and
// goes: this many times its timeout.
const warmUps = 3

// errCutShort ends a warm-up that had less than its full timeout.
var errCutShort = errors.New("the warm-up was cut short")

// warmError is an error of a warm whose text already says what happened, so
// runAction doesn't call it a timeout when the action's deadline has
// passed.
type warmError struct{ error }

func (e warmError) Unwrap() error { return e.error }

func timedOutAfter(limit time.Duration, why string) error {
	return warmError{fmt.Errorf("%s after %s: %s", strings.ToLower(timedOut), duration(limit), why)}
}

// saysWhy reports whether err is a warmError.
func saysWhy(err error) bool {
	var own warmError
	return errors.As(err, &own)
}

// warmUp warms the camera, and starts again on the camera that returns
// each time the camera goes away.
//
// Each warm-up has the action's full timeout, counted from when the camera
// is there. A camera whose driver went away can keep its cooler on, so it
// can come back as cold as it was. With only the rest of the timeout, warm
// would switch the cooler off over a cold sensor. For the same reason a
// warm-up that the last deadline cuts short leaves the cooler on and
// fails. That deadline is there because a camera that comes and goes would
// otherwise keep the session from ending.
//
// wait has the action's deadline, which started before the action waited
// for its requires and for the camera.
func (o *operator) warmUp(ctx, wait context.Context, c procCall, h handle, a action, report func(string)) (string, error) {
	limit, err := a.timeout()
	if err != nil {
		return "", err
	}
	last := time.Now().Add(warmUps * limit)
	if deadline, ok := wait.Deadline(); ok {
		last = deadline.Add((warmUps - 1) * limit)
	}
	doing := ""
	tell := func(message string) {
		doing = message
		report(message)
	}
	// Nobody knows how cold the sensor is after a failure, so at the end
	// of a session the text says how a person can go on.
	failed := func(try context.Context, err error) error {
		c.move.unreachable = c.ending
		switch {
		case ctx.Err() != nil || try.Err() == nil || saysWhy(err):
			return err
		case errors.Is(context.Cause(try), errCutShort):
			return timedOutAfter(warmUps*limit, fmt.Sprintf("%s went away during its warm-ups, and none of them had the full %s, so the operator left its cooler on", h, duration(limit)))
		}
		return timedOutAfter(limit, lowerFirst(firstNonEmpty(doing, err.Error())))
	}
	// next returns a context that ends after the full timeout, or at the
	// last deadline with the cause errCutShort.
	next := func() (context.Context, context.CancelFunc) {
		full := time.Now().Add(limit)
		if full.After(last) {
			return context.WithDeadlineCause(ctx, last, errCutShort)
		}
		return context.WithDeadline(ctx, full)
	}
	hadSwitch := false
	for {
		try, cancel := next()
		_, has := h.client().Property(h.name, "CCD_COOLER")
		hadSwitch = hadSwitch || has
		cold := o.mayBeCold(h.d)
		summary, err := warm(ctx, try, h, *a.Warm, cold, hadSwitch || (cold && !o.neverHadSwitch(h.d)), tell)
		if err != nil && (!lostCamera(err) || try.Err() != nil) {
			if try.Err() != nil || saysWhy(err) {
				err = failed(try, err)
			}
			cancel()
			return "", err
		}
		cancel()
		if err == nil {
			return summary, nil
		}
		try, cancel = next()
		h, err = o.cameraAgain(try, c, h, tell)
		if err != nil {
			err = failed(try, err)
			cancel()
			return "", err
		}
		cancel()
	}
}

// cameraAgain waits until a camera that went away is connected again and
// reports a temperature, and returns its new handle.
func (o *operator) cameraAgain(ctx context.Context, c procCall, h handle, report func(string)) (handle, error) {
	missing := "no temperature from " + h.String()
	waiting := func(message string) { report(missing + ": " + message) }
	for {
		ref, placed := o.actsThrough(o.snapshot(), c, h.d)
		if !placed {
			return h, fmt.Errorf("%s: it has no server any more", missing)
		}
		back, err := o.awaitSetUp(ctx, waiting, ref, h.d, handle{})
		if err != nil {
			return h, fmt.Errorf("%s: %w", missing, err)
		}
		if back.server == nil {
			return h, fmt.Errorf("%s: the session disconnected it", missing)
		}
		readable := false
		err = o.waitFor(ctx, waiting, func(*tree) (bool, string, error) {
			_, readable = sensorTemperature(back.client(), back.name)
			// The camera can go away again during this wait.
			return readable || !back.ready(), "waiting for its driver to report one", nil
		})
		if err != nil {
			return h, fmt.Errorf("%s: %w", missing, err)
		}
		if readable {
			return back, nil
		}
	}
}

// setTemperature sends a cooler setpoint and waits until the sensor is
// within tolerance of it, the driver replies Alert, the camera goes away
// (lostCamera), or ctx ends. Only the reply to this setpoint can fail it,
// so an Alert state left from an earlier setpoint does not fail a retry.
//
// look gets the driver's properties at each change during the wait.
func setTemperature(ctx context.Context, h handle, target, tolerance float64, look func(propertyStore), report func(string)) error {
	sent, err := h.client().SetNumbers(h.name, "CCD_TEMPERATURE", map[string]float64{"CCD_TEMPERATURE_VALUE": target})
	if err != nil {
		return fmt.Errorf("%s: %w", h, err)
	}
	_, err = h.client().Answered(ctx, sent)
	var alert *indi.AlertError
	if errors.As(err, &alert) {
		return fmt.Errorf("%s: %w", h, err)
	}
	if err == nil {
		gone := false
		err = h.client().WaitFor(ctx, func(s *indi.Store) bool {
			look(s)
			_, defined := s.Property(h.name, "CCD_TEMPERATURE")
			gone = !defined
			now, ok := sensorTemperature(s, h.name)
			return gone || (ok && math.Abs(now-target) <= tolerance)
		})
		if err == nil && gone {
			err = errNoTemperature
		}
	}
	if err != nil {
		now, ok := sensorTemperature(h.client(), h.name)
		if !ok {
			return fmt.Errorf("no temperature from %s before it reached %s: %w", h, quantity(target, 1, "°C"), err)
		}
		return fmt.Errorf("%s stopped at %s before reaching %s: %w", h, quantity(now, 1, "°C"), quantity(target, 1, "°C"), err)
	}
	report(fmt.Sprintf("reached %s on %s", quantity(target, 1, "°C"), h))
	return nil
}

// cool skips a camera whose cooler the operator cannot set.
// sending is called before the camera can get a setpoint, and an error of
// it keeps the setpoint from being sent.
//
// The summary says when the driver defined no CCD_COOLER in the whole
// action. sawSwitch is true from when it did, and stays true when the
// camera goes away and comes back without the switch: its cooler can be
// on, and nobody can switch it off.
func cool(ctx context.Context, h handle, t observatory.Temperature, sending func(context.Context) error, sawSwitch *bool, report func(string)) (string, error) {
	if why := noCooler(ctx, h); why != "" {
		return "", skip(why)
	}
	report(fmt.Sprintf("cooling %s to %s", h, quantity(t.Celsius, 1, "°C")))
	if err := sending(ctx); err != nil {
		return "", err
	}
	look := func(s propertyStore) {
		_, has := s.Property(h.name, "CCD_COOLER")
		*sawSwitch = *sawSwitch || has
	}
	look(h.client())
	err := setTemperature(ctx, h, t.Celsius, within(t), look, report)
	look(h.client())
	name := h.String()
	if _, readable := sensorTemperature(h.client(), h.name); readable && !*sawSwitch {
		name += ", " + noSwitch + ","
	}
	if err != nil {
		// The last report is in the summary of a cool that timed out.
		report(fmt.Sprintf("cooling %s to %s", name, quantity(t.Celsius, 1, "°C")))
		return "", err
	}
	return fmt.Sprintf("cooled %s to %s", name, quantity(t.Celsius, 1, "°C")), nil
}

// warm raises the setpoint to t.Celsius and then switches the cooler
// off. A cold sensor whose cooler switches off warms by tens of degrees
// in seconds, and that thermal stress can crack it, so the cooler
// brings it up to the setpoint first. A cooler cannot warm a sensor above the air
// temperature, so on a cold night the sensor may never reach the
// setpoint, and the end of wait does not fail the action, except when its
// cause is errCutShort (warmUp). wait has the deadline of the warm-up and
// ctx has none, so the cooler is still switched off after wait ends.
//
// cold is true when the session cooled the camera. Its driver can come
// back without CCD_TEMPERATURE, such as when it can't read the sensor,
// and that must not pass for a camera with no cooler.
//
// coolerOn is true when the cooler can be on although the driver defines no
// CCD_COOLER now. When such a camera doesn't reach the setpoint, warm
// fails, because nothing switches the cooler off. A camera that never had
// the switch is then only as cold as the night, and its warm is Done.
func warm(ctx, wait context.Context, h handle, t observatory.Temperature, cold, coolerOn bool, report func(string)) (string, error) {
	began := time.Now()
	why := noCooler(wait, h)
	now, ok := sensorTemperature(h.client(), h.name)
	if why != "" && (ok || !cold) {
		// With no cooler, the sensor is as warm as warm can make it. That
		// is Done and not Skipped, because Skipped says that nobody knows
		// the device's state.
		return why, nil
	}
	if !ok {
		// The sensor can be cold, and switching the cooler off could
		// crack it.
		return "", fmt.Errorf("%s: %w", h, errNoTemperature)
	}
	note := fmt.Sprintf("found %s at %s", h, quantity(now, 1, "°C"))
	if now < t.Celsius-within(t) {
		report(fmt.Sprintf("warming %s from %s to %s", h, quantity(now, 1, "°C"), quantity(t.Celsius, 1, "°C")))
		err := setTemperature(wait, h, t.Celsius, within(t), func(propertyStore) {}, report)
		switch {
		case err == nil:
			note = fmt.Sprintf("warmed %s to %s", h, quantity(t.Celsius, 1, "°C"))
		case ctx.Err() != nil || errors.Is(context.Cause(wait), errCutShort):
			return "", err
		case wait.Err() != nil:
			now, ok := sensorTemperature(h.client(), h.name)
			if !ok {
				return "", err
			}
			note = fmt.Sprintf("warmed %s to %s by the timeout", h, quantity(now, 1, "°C"))
		default:
			return "", err
		}
	}
	_, has := h.client().Property(h.name, "CCD_COOLER")
	if now, ok := sensorTemperature(h.client(), h.name); !has && coolerOn && ok && now < t.Celsius-within(t) {
		return "", warmError{fmt.Errorf("%s is at %s after %s, and its driver defines no CCD_COOLER, so its cooler can still be on", h, quantity(now, 1, "°C"), duration(time.Since(began)))}
	}
	if has {
		off, cancel := context.WithTimeout(ctx, coolerOffLimit)
		defer cancel()
		changed, err := h.switchOn(off, "CCD_COOLER", "COOLER_OFF")
		if err != nil {
			if ctx.Err() == nil && off.Err() != nil {
				err = fmt.Errorf("no answer within %s", duration(coolerOffLimit))
			}
			return "", warmError{fmt.Errorf("%s, but its cooler did not switch off: %w", note, err)}
		}
		if changed {
			note += "; switched off the cooler of " + h.String()
		} else {
			note += "; found the cooler of " + h.String() + " off"
		}
	}
	return note, nil
}
