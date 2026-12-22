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

// mayBeCold reports whether the session that has the camera cooled it and
// did not warm it since, by the records of the camera's runs. An operator
// that restarted knows it too, because it loads the runs.
func (o *operator) mayBeCold(d *device) bool {
	return cooled(o.runs.of(recordKey(d.kind, d.object.Metadata)), o.snapshot().sessionStart(d))
}

// cooled reports whether the last cool action that started after since
// can have sent a setpoint, with no warm that was done after it. A cool
// that failed, or that the end of the session cut short, counts, because
// its record does not say how far it got.
func cooled(runs []observatory.ProcedureRun, since time.Time) bool {
	var cold, warmed time.Time
	for _, run := range runs {
		for _, a := range run.Actions {
			switch {
			case a.StartTime == nil || a.StartTime.Before(since):
			case strings.HasPrefix(a.Action, "cool: "):
				if !strings.HasPrefix(a.Summary, sentence(noCoolerOn)) && a.StartTime.After(cold) {
					cold = *a.StartTime
				}
			case strings.HasPrefix(a.Action, "warm: "):
				if a.State == observatory.StepDone && a.StartTime.After(warmed) {
					warmed = *a.StartTime
				}
			}
		}
	}
	return cold.After(warmed)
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

// sensorTemperature returns the sensor's temperature in degrees Celsius.
// It returns false when the driver does not define CCD_TEMPERATURE, and
// when it reports a value that is not a number, as a driver can when it
// can't read the sensor.
func sensorTemperature(s interface {
	Property(device, name string) (indi.Property, bool)
}, device string) (float64, bool) {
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

// throughLosses runs work on the camera, and runs it again on the camera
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
func setTemperature(ctx context.Context, h handle, target, tolerance float64, report func(string)) error {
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
func cool(ctx context.Context, h handle, t observatory.Temperature, report func(string)) (string, error) {
	if why := noCooler(ctx, h); why != "" {
		return "", skip(why)
	}
	report(fmt.Sprintf("cooling %s to %s", h, quantity(t.Celsius, 1, "°C")))
	if err := setTemperature(ctx, h, t.Celsius, within(t), report); err != nil {
		return "", err
	}
	return fmt.Sprintf("cooled %s to %s", h, quantity(t.Celsius, 1, "°C")), nil
}

// warm raises the setpoint to t.Celsius and then switches the cooler
// off. A cold sensor whose cooler switches off warms by tens of degrees
// in seconds, and that thermal stress can crack it, so the cooler
// brings it up to the setpoint first. A cooler cannot warm a sensor above the air
// temperature, so on a cold night the sensor may never reach the
// setpoint, and the end of wait does not fail the action. wait has
// the action's deadline and ctx does not, so the cooler is still
// switched off after wait ends.
//
// cold is true when the session cooled the camera. Its driver can come
// back without CCD_TEMPERATURE, such as when it can't read the sensor,
// and that must not pass for a camera with no cooler.
func warm(ctx, wait context.Context, h handle, t observatory.Temperature, cold bool, report func(string)) (string, error) {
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
		err := setTemperature(wait, h, t.Celsius, within(t), report)
		switch {
		case err == nil:
			note = fmt.Sprintf("warmed %s to %s", h, quantity(t.Celsius, 1, "°C"))
		case ctx.Err() != nil:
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
	if _, ok := h.client().Property(h.name, "CCD_COOLER"); ok {
		off, cancel := context.WithTimeout(ctx, coolerOffLimit)
		defer cancel()
		changed, err := h.switchOn(off, "CCD_COOLER", "COOLER_OFF")
		if err != nil {
			return "", err
		}
		if changed {
			note += "; switched off the cooler of " + h.String()
		} else {
			note += "; found the cooler of " + h.String() + " off"
		}
	}
	return note, nil
}
