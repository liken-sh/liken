package main

import (
	"slices"
	"strings"
	"testing"
	"testing/synctest"
	"time"

	"github.com/liken-sh/liken/observatory-operator/observatory"
)

const sensor = "CCD_TEMPERATURE"

// warmingWorld ends a reservation and returns while its camera warms.
// The sensor has got to -4 °C, and the driver is Busy. The driver
// completes the next change at once.
func warmingWorld(t *testing.T) *world {
	w := readyWorld(t)
	w.indi.move(camera, sensor)
	w.endIn("east-tonight", "east", time.Minute)
	w.until(20*time.Minute, "the camera does not warm", func() bool { return w.warms() == 1 })
	w.indi.report(camera, sensor, "CCD_TEMPERATURE_VALUE", "-4")
	w.indi.still(camera, sensor)
	w.settle()
	return w
}

// warms returns how many times the operator asked the camera to warm.
func (w *world) warms() int {
	n := 0
	for _, change := range w.indi.changes() {
		if change == warmCamera {
			n++
		}
	}
	return n
}

// The driver of a camera, its server, or the network to them can go away
// while the camera warms. When the camera is back, the warm goes on.
func TestAWarmGoesOnWhenTheCameraReturns(t *testing.T) {
	t.Parallel()
	cases := []struct {
		name string
		lose func(w *world)
	}{
		{"after its driver restarted", func(w *world) { w.api.recreate("east-main-camera") }},
		{"after its server restarted", func(w *world) { w.api.recreate("east-telescope") }},
		{"after the connection dropped", func(w *world) { w.indi.cut("east-telescope") }},
		{"after its driver restarted when it had accepted the setpoint", func(w *world) {
			w.indi.setState("east-telescope", camera, sensor, "Ok")
			w.settle()
			w.api.recreate("east-main-camera")
		}},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			t.Parallel()
			synctest.Test(t, func(t *testing.T) {
				w := warmingWorld(t)
				c.lose(w)
				time.Sleep(5 * time.Minute)
				synctest.Wait()
				w.ranItsDeactivation(observatory.CameraKind, "east-main")
				if n := w.warms(); n != 2 {
					t.Errorf("the camera was asked to warm %d times, want once before the loss and once after it", n)
				}
			})
		})
	}
}

// A camera that stays away, or that returns and can't read its sensor,
// may be cold, so the warm fails at its timeout.
func TestAWarmFailsWhenTheCameraReportsNoTemperature(t *testing.T) {
	t.Parallel()
	const advice = ": repair it and retry, or remove spec.deactivation from Camera east-main and retry"
	cases := []struct {
		name, want string
		lose       func(w *world)
	}{
		{"it does not connect", "no temperature from Camera east-main: waiting for Camera east-main to be connected and set up", func(w *world) {
			w.indi.hold(camera, "CONNECTION")
		}},
		{"it returns with no sensor", "no temperature from Camera east-main: waiting for its driver to report one" + advice, func(w *world) {
			w.indi.withhold(camera, sensor)
		}},
		{"it returns and can't read its sensor", "no temperature from Camera east-main: waiting for its driver to report one" + advice, func(w *world) {
			w.indi.presetText(camera, sensor, "CCD_TEMPERATURE_VALUE", "nan")
		}},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			t.Parallel()
			synctest.Test(t, func(t *testing.T) {
				w := warmingWorld(t)
				c.lose(w)
				w.api.recreate("east-main-camera")
				r := w.phase("east-tonight", observatory.ReservationFailed, 20*time.Minute)
				text := stepText(stepOf(r, observatory.StepDeactivation))
				if !strings.Contains(text, "timed out after 10 min") || !strings.Contains(text, c.want) || !strings.Contains(text, advice) || strings.Contains(text, "NaN") {
					t.Errorf("Deactivation =\n%s\nwant the timeout, %q, and %q", text, c.want, advice)
				}
				if got := w.safeToPowerOff("east-tonight"); got != observatory.ConditionFalse {
					t.Errorf("SafeToPowerOff = %s, want False", got)
				}
			})
		})
	}
}

// coolerOff reports whether the operator switched the camera's cooler off.
func (w *world) coolerOff() bool {
	return slices.ContainsFunc(w.indi.changes(), func(c string) bool { return strings.Contains(c, "COOLER_OFF=On") })
}

// A camera that is away for most of the timeout comes back cold, because
// its cooler ran on. Its warm-up then has the full timeout again.
func TestAWarmHasItsFullTimeoutAfterTheCameraReturns(t *testing.T) {
	t.Parallel()
	cases := []struct {
		name, want string
		// warms is what the sensor does before the timeout.
		warms func(w *world)
	}{
		{"and the sensor reaches the setpoint", "Warmed Camera east-main to 5 °C; switched off", func(w *world) {
			w.indi.report(camera, sensor, "CCD_TEMPERATURE_VALUE", "5")
			w.indi.setState("east-telescope", camera, sensor, "Ok")
		}},
		{"and on a cold night it does not", "Warmed Camera east-main to -2 °C by the timeout; switched off", func(w *world) {
			w.indi.report(camera, sensor, "CCD_TEMPERATURE_VALUE", "-2")
		}},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			t.Parallel()
			synctest.Test(t, func(t *testing.T) {
				w := warmingWorld(t)
				w.indi.move(camera, sensor)
				w.indi.preset(camera, "CCD_COOLER", "COOLER_ON")
				w.indi.presetText(camera, sensor, "CCD_TEMPERATURE_VALUE", "-9")
				w.api.holdPending("east-main-camera")
				w.api.deleteNamed(podsCollection, "east-main-camera")
				time.Sleep(9*time.Minute + 40*time.Second)
				w.api.setPodReady("east-main-camera")
				time.Sleep(7 * time.Minute)
				if w.coolerOff() {
					t.Error("the operator switched the cooler off before the sensor was warm")
				}
				c.warms(w)
				w.phase("east-tonight", observatory.ReservationReleased, 5*time.Minute)
				w.settle()
				r, _ := w.reservation("east-tonight")
				if text := stepText(stepOf(r, observatory.StepDeactivation)); !strings.Contains(text, c.want) || strings.Contains(text, "Running") {
					t.Errorf("Deactivation =\n%s\nwant %q in it, and no action that is Running", text, c.want)
				}
				if got := lastRun(t, w, observatory.CameraKind, "east-main", observatory.TriggerDeactivation).Summary; !strings.Contains(got, c.want) || !w.coolerOff() {
					t.Errorf("the run is %q and the cooler is off: %t, want %q and the cooler off", got, w.coolerOff(), c.want)
				}
			})
		})
	}
}

// A camera that keeps going away must not keep the session from ending,
// and its cooler must stay on.
func TestAWarmFailsWhenTheCameraKeepsGoingAway(t *testing.T) {
	t.Parallel()
	synctest.Test(t, func(t *testing.T) {
		w := warmingWorld(t)
		w.indi.move(camera, sensor)
		w.indi.preset(camera, "CCD_COOLER", "COOLER_ON")
		w.indi.presetText(camera, sensor, "CCD_TEMPERATURE_VALUE", "-9")
		for range 7 {
			if _, ok := w.api.object(podsCollection, "east-main-camera"); !ok {
				t.Fatal("the session ended while the camera came and went")
			}
			w.api.recreate("east-main-camera")
			time.Sleep(4 * time.Minute)
		}
		r := w.phase("east-tonight", observatory.ReservationFailed, 5*time.Minute)
		const want = "timed out after 30 min: Camera east-main went away during its warm-ups, and none of them had the full 10 min, so the operator left its cooler on: " +
			"repair it and retry, or remove spec.deactivation from Camera east-main and retry"
		if text := stepText(stepOf(r, observatory.StepDeactivation)); !strings.Contains(text, want) {
			t.Errorf("Deactivation =\n%s\nwant %q", text, want)
		}
		if got := w.safeToPowerOff("east-tonight"); got != observatory.ConditionFalse || w.coolerOff() {
			t.Errorf("SafeToPowerOff = %s and the cooler is off: %t, want False and the cooler on", got, w.coolerOff())
		}
	})
}

// A camera that goes away while the activation cools it is cooled when it
// is back, and the reservation becomes Ready.
func TestACoolGoesOnWhenTheCameraReturns(t *testing.T) {
	t.Parallel()
	synctest.Test(t, func(t *testing.T) {
		w := startWorld(t)
		w.indi.move(camera, sensor)
		w.reserve("east-tonight", map[string]any{"telescope": "east", "holder": "desktop"})
		cools := func() int { return w.indi.count("east-telescope", camera+"."+sensor) }
		w.until(10*time.Minute, "the camera does not cool", func() bool { return cools() == 1 })
		w.indi.still(camera, sensor)
		w.api.recreate("east-main-camera")
		w.phase("east-tonight", observatory.ReservationReady, 5*time.Minute)
	})
}

// A camera that the session cooled can come back with no sensor before
// its warm starts. It is still cold, so the warm fails, and so does a
// retry.
func TestACooledCameraWithNoSensorIsNotTakenForOneWithNoCooler(t *testing.T) {
	t.Parallel()
	synctest.Test(t, func(t *testing.T) {
		w := readyWorld(t)
		w.indi.withhold(camera, sensor)
		w.api.recreate("east-main-camera")
		w.wantConnected("east-telescope", camera, 2*time.Minute)
		w.endIn("east-tonight", "east", time.Minute)
		const want = "no temperature from Camera east-main: waiting for its driver to report one"
		failed := func(when string) {
			t.Helper()
			r := w.phase("east-tonight", observatory.ReservationFailed, 30*time.Minute)
			if text := stepText(stepOf(r, observatory.StepDeactivation)); !strings.Contains(text, want) {
				t.Errorf("%s, Deactivation =\n%s\nwant %q", when, text, want)
			}
			if got := w.safeToPowerOff("east-tonight"); got != observatory.ConditionFalse {
				t.Errorf("%s, SafeToPowerOff = %s, want False", when, got)
			}
		}
		failed("at the end")
		time.Sleep(time.Minute)
		w.retry("east-tonight")
		w.phase("east-tonight", observatory.ReservationDeactivating, time.Minute)
		failed("after a retry")
		w.indi.reveal(camera, sensor)
		time.Sleep(time.Minute)
		w.retry("east-tonight")
		w.phase("east-tonight", observatory.ReservationReleased, 30*time.Minute)
	})
}

// The session can end while the camera's cool still waits for its
// requires. A camera with no cooler then has nothing to warm.
func TestACoolThatNeverReachedTheCameraLeavesNothingToWarm(t *testing.T) {
	t.Parallel()
	synctest.Test(t, func(t *testing.T) {
		w := startWorld(t)
		w.indi.withhold(camera, sensor)
		w.amend(observatory.CameraKind, "east-main", func(spec map[string]any) {
			spec["activation"].([]any)[0].(map[string]any)["requires"] = []any{map[string]any{"kind": "Observatory", "name": "lab", "type": "SetUp"}}
		})
		w.reserve("east-tonight", map[string]any{"telescope": "east", "holder": "desktop"})
		w.phase("east-tonight", observatory.ReservationActivating, time.Minute)
		time.Sleep(3 * time.Minute)
		w.endIn("east-tonight", "east", time.Minute)
		w.phase("east-tonight", observatory.ReservationReleased, 5*time.Minute)
		if got := w.safeToPowerOff("east-tonight"); got != observatory.ConditionTrue {
			t.Errorf("SafeToPowerOff = %s, want True", got)
		}
	})
}

// The retry of a failed activation runs the cool again. When the retry
// waits for a requires and sends nothing, the camera is still as cold as
// the first cool left it.
func TestARetriedCoolThatWaitsLeavesTheCameraCold(t *testing.T) {
	t.Parallel()
	synctest.Test(t, func(t *testing.T) {
		w := startWorld(t)
		w.indi.move(camera, sensor)
		w.reserve("east-tonight", map[string]any{"telescope": "east", "holder": "desktop"})
		w.phase("east-tonight", observatory.ReservationFailed, 40*time.Minute)
		w.amend(observatory.CameraKind, "east-main", func(spec map[string]any) {
			spec["activation"].([]any)[0].(map[string]any)["requires"] = []any{map[string]any{"kind": "Observatory", "name": "lab", "type": "SetUp"}}
		})
		w.settle()
		w.retry("east-tonight")
		w.phase("east-tonight", observatory.ReservationActivating, time.Minute)
		time.Sleep(time.Minute)
		w.indi.withhold(camera, sensor)
		w.api.recreate("east-main-camera")
		w.wantConnected("east-telescope", camera, 2*time.Minute)
		w.endIn("east-tonight", "east", time.Minute)
		w.phase("east-tonight", observatory.ReservationFailed, 30*time.Minute)
		if got := w.safeToPowerOff("east-tonight"); got != observatory.ConditionFalse {
			t.Errorf("SafeToPowerOff = %s, want False", got)
		}
	})
}

// A trigger can cool a camera too, and a camera that was warmed after it
// was cooled is not cold.
func TestCooled(t *testing.T) {
	t.Parallel()
	night := time.Date(2026, 12, 22, 20, 0, 0, 0, time.UTC)
	run := func(trigger, action string, state observatory.StepState, summary string, after time.Duration) observatory.ProcedureRun {
		start, stop := night.Add(after), night.Add(after+time.Minute)
		return observatory.ProcedureRun{Trigger: trigger, Actions: []observatory.ActionRun{
			{Action: action, State: state, Summary: summary, StartTime: &start, StopTime: &stop}}}
	}
	const cool, warm = "cool: -10 °C within 0.5 °C", "warm: 5 °C within 0.5 °C"
	// notBegun is the record of a run that waits, or that never began.
	notBegun := func(trigger string, state observatory.StepState, since time.Duration) observatory.ProcedureRun {
		transition := night.Add(since)
		return observatory.ProcedureRun{Trigger: trigger, Since: &transition, State: state,
			Actions: []observatory.ActionRun{{Action: cool, State: state}}}
	}
	const unsent = "Reservation ended" + unsentSetpoint
	cases := []struct {
		name string
		runs []observatory.ProcedureRun
		want bool
	}{
		{"no run", nil, false},
		{"the activation cooled it", []observatory.ProcedureRun{run("activation", cool, observatory.StepDone, "", time.Hour)}, true},
		{"a trigger cooled it", []observatory.ProcedureRun{run("triggers[0]", cool, observatory.StepDone, "", time.Hour)}, true},
		{"a cool that timed out", []observatory.ProcedureRun{run("activation", cool, observatory.StepFailed, "Timed out", time.Hour)}, true},
		{"a cool that the end of the session cut short", []observatory.ProcedureRun{run("activation", cool, observatory.StepSkipped, "Reservation ended", time.Hour)}, true},
		{"it has no cooler", []observatory.ProcedureRun{run("activation", cool, observatory.StepSkipped, "No cooler on Camera east-main: no CCD_TEMPERATURE", time.Hour)}, false},
		{"a cool of the activation that never started", []observatory.ProcedureRun{notBegun("activation", observatory.StepPending, time.Hour)}, false},
		{"a cool of the activation that sent no setpoint", []observatory.ProcedureRun{run("activation", cool, observatory.StepSkipped, unsent, time.Hour)}, false},
		{"a trigger whose run waits can have cooled it before", []observatory.ProcedureRun{notBegun("triggers[0]", observatory.StepPending, time.Hour)}, true},
		{"a trigger whose run never began can have cooled it before", []observatory.ProcedureRun{notBegun("triggers[0]", observatory.StepSkipped, time.Hour)}, true},
		{"a trigger whose run sent no setpoint can have cooled it before", []observatory.ProcedureRun{run("triggers[0]", cool, observatory.StepSkipped, unsent, time.Hour)}, true},
		{"a trigger whose run never began in an earlier session", []observatory.ProcedureRun{notBegun("triggers[0]", observatory.StepSkipped, -time.Hour)}, false},
		{"a warm after a trigger's run that never began", []observatory.ProcedureRun{notBegun("triggers[0]", observatory.StepSkipped, time.Hour), run("triggers[1]", warm, observatory.StepDone, "", 2*time.Hour)}, false},
		{"a cool of an earlier session", []observatory.ProcedureRun{run("activation", cool, observatory.StepDone, "", -time.Hour)}, false},
		{"a warm after the cool", []observatory.ProcedureRun{run("activation", cool, observatory.StepDone, "", time.Hour), run("triggers[0]", warm, observatory.StepDone, "", 2*time.Hour)}, false},
		{"a cool after the warm", []observatory.ProcedureRun{run("triggers[0]", warm, observatory.StepDone, "", time.Hour), run("triggers[1]", cool, observatory.StepDone, "", 2*time.Hour)}, true},
		{"a warm that failed", []observatory.ProcedureRun{run("activation", cool, observatory.StepDone, "", time.Hour), run("deactivation", warm, observatory.StepFailed, "Timed out", 2*time.Hour)}, true},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			if got := cooled(c.runs, night); got != c.want {
				t.Errorf("cooled = %t, want %t", got, c.want)
			}
		})
	}
}

// The session can end while another telescope's reservation still keeps
// the device's server, and the cool then waits for its next turn.
func TestACoolThatIsLeftBehindAfterItsSetpointStaysCold(t *testing.T) {
	t.Parallel()
	night := time.Date(2026, 12, 22, 20, 0, 0, 0, time.UTC)
	start := night.Add(time.Hour)
	camera := resource{kind: observatory.CameraKind, meta: observatory.ObjectMeta{Name: "all-sky", UID: "all-sky"}}
	o := &operator{runs: newRunRecords(newChangeNotifier(nil))}
	call := procCall{res: camera, trigger: observatory.TriggerActivation, on: serverRef{observatory.ObservatoryKind, "lab"},
		actions: []action{{Cool: &observatory.Temperature{Celsius: -10}}}, move: &moveLog{cooling: true}}
	run := observatory.ProcedureRun{Trigger: observatory.TriggerActivation, State: observatory.StepRunning,
		Actions: []observatory.ActionRun{{Action: "cool: -10 °C within 0.5 °C", State: observatory.StepRunning, StartTime: &start}}}

	_ = o.interrupt(call, &run, 0, errEnding)

	if !cooled(o.runs.of(camera.record()), night) {
		t.Error("the camera got its setpoint and does not count as cold")
	}
}
