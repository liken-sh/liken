package main

import (
	"slices"
	"strings"
	"testing"
	"testing/synctest"
	"time"

	"github.com/liken-sh/liken/observatory-operator/observatory"
)

// slowDevice is a device whose driver takes a while to answer the unpark
// that the activation sends.
type slowDevice struct {
	server, device, property string
}

// opens is the property's member for an unpark or an opening.
func (s slowDevice) opens() string {
	if s.property == "DOME_SHUTTER" {
		return "SHUTTER_OPEN"
	}
	return "UNPARK"
}

var (
	slowDome    = slowDevice{site, dome, domePark}
	slowShutter = slowDevice{site, dome, "DOME_SHUTTER"}
	slowMount   = slowDevice{"east-telescope", scope, mountPark}
)

// sendsTheUnpark reserves the telescope, and returns once the operator has
// sent the unpark and stored `moved`, while the driver hasn't answered.
func sendsTheUnpark(t *testing.T, slow slowDevice) *world {
	t.Helper()
	w := startWorld(t)
	w.indi.preset(dome, domePark, "PARK")
	w.indi.preset(scope, mountPark, "PARK")
	w.indi.hold(slow.device, slow.property)
	w.reserve("east-tonight", map[string]any{"telescope": "east", "holder": "desktop"})
	w.until(10*time.Minute, "the operator does not send the unpark", func() bool {
		return w.indi.count(slow.server, slow.device+"."+slow.property) > 0
	})
	w.settle()
	return w
}

// answers makes the slow driver begin the move that it got, and end it 20
// seconds later.
func (w *world) answers(slow slowDevice) {
	w.t.Helper()
	w.indi.release(slow.device, slow.property)
	w.indi.reports(slow.server, slow.device, slow.property, slow.opens(), "Busy")
	sent := w.indi.count(slow.server, slow.device+"."+slow.property)
	time.Sleep(20 * time.Second)
	if n := w.indi.count(slow.server, slow.device+"."+slow.property) - sent; n != 0 {
		w.t.Errorf("%s got %d changes while it unparked, want none", slow.device, n)
	}
	w.indi.setState(slow.server, slow.device, slow.property, "Ok")
}

func (w *world) wantAllParked(limit time.Duration) {
	w.t.Helper()
	w.until(limit, "the mount does not park and the dome does not close", func() bool {
		return w.indi.parked("east-telescope", scope, mountPark) == "Ok PARK" && w.indi.parked(site, dome, domePark) == "Ok PARK"
	})
}

// The operator restarts after it sent an unpark, and it rains. The device
// reports that it is parked, and unparks later all the same. That is the
// operator's own move, so the closing trigger parks the device again.
func TestAnUnparkThatStartsAfterARestartIsClosedInTheRain(t *testing.T) {
	t.Parallel()
	for name, slow := range map[string]slowDevice{"the dome": slowDome, "the mount": slowMount} {
		for _, restarts := range []int{1, 2} {
			for _, late := range []time.Duration{4 * time.Second, 4 * time.Minute} {
				t.Run(name+" "+strings.Repeat("restart ", restarts)+late.String(), func(t *testing.T) {
					t.Parallel()
					synctest.Test(t, func(t *testing.T) {
						w := sendsTheUnpark(t, slow)
						w.weather("Alert")
						for range restarts {
							w.restart()
							time.Sleep(late / time.Duration(restarts))
						}
						w.answers(slow)
						w.wantAllParked(3 * time.Minute)
						time.Sleep(time.Hour)
						w.wantAllParked(time.Second)
						for kind, name := range map[observatory.Kind]string{observatory.DomeKind: "lab", observatory.MountKind: "east"} {
							if got := w.moveStopped(kind, name); strings.HasPrefix(got, "True") {
								t.Errorf("MoveStopped of %s %s = %q, want no stop", kind.Name, name, got)
							}
						}
					})
				})
			}
		}
	}
}

// The mount's unpark can still start, and only the dome has a closing
// trigger. The dome says what it waits for, and closes when the unpark can
// no longer start.
func TestTheDomeWaitsForAnUnparkThatCanStillStart(t *testing.T) {
	t.Parallel()
	synctest.Test(t, func(t *testing.T) {
		w := startWorld(t)
		w.indi.preset(scope, mountPark, "PARK")
		w.indi.hold(scope, mountPark)
		w.amend(observatory.MountKind, "east", func(spec map[string]any) { delete(spec, "triggers") })
		w.amend(observatory.DomeKind, "lab", func(spec map[string]any) {
			for _, trigger := range spec["triggers"].([]any) {
				for _, action := range trigger.(map[string]any)["run"].([]any) {
					delete(action.(map[string]any), "after")
				}
			}
		})
		w.reserve("east-tonight", map[string]any{"telescope": "east", "holder": "desktop"})
		w.until(10*time.Minute, "the operator does not send the unpark", func() bool {
			return w.indi.count("east-telescope", scope+"."+mountPark) > 0
		})
		w.settle()
		w.weather("Alert")
		w.restart()
		began := time.Now()
		time.Sleep(time.Minute)
		run := lastRun(t, w, observatory.DomeKind, "lab", "triggers[0]")
		if got := run.Actions[0].Summary; !strings.Contains(got, "for Mount east to end the unpark that the operator sent") {
			t.Errorf("the dome's closing action says %q, want that it waits for the mount", got)
		}
		time.Sleep(3 * time.Minute)
		if got := w.indi.parked(site, dome, domePark); got != "Ok UNPARK" {
			t.Errorf("DOME_PARK = %q while the mount can still unpark, want the dome open", got)
		}
		w.domeIs(3*time.Minute, "Ok PARK")
		if took := time.Since(began); took > 6*time.Minute {
			t.Errorf("the dome closed %v after the restart, want at most the 5 minutes of the wait and a try", took)
		}
	})
}

// The driver never got the unpark. When the unpark can no longer start, the
// closing trigger is Done, and a person who opens the roof after that is
// not overruled.
func TestAPersonOpensAfterAnUnparkThatNeverStarted(t *testing.T) {
	t.Parallel()
	synctest.Test(t, func(t *testing.T) {
		w := sendsTheUnpark(t, slowDome)
		w.weather("Alert")
		w.restart()
		time.Sleep(15 * time.Minute)
		if run := lastRun(t, w, observatory.DomeKind, "lab", "triggers[0]"); run.State != observatory.StepDone {
			t.Fatalf("the dome's closing run is %s %q, want Done", run.State, run.Summary)
		}
		w.indi.release(dome, domePark)
		w.openDome()
		time.Sleep(time.Hour)
		if got := w.indi.parked(site, dome, domePark); got != "Ok UNPARK" {
			t.Errorf("DOME_PARK = %q after a person opened the dome, want it open", got)
		}
	})
}

// The reservation ends while an unpark can still start. The deactivation
// parks the device after it has unparked, and only then disconnects it.
func TestADeactivationWaitsForAnUnparkThatCanStillStart(t *testing.T) {
	t.Parallel()
	for name, slow := range map[string]slowDevice{"the dome": slowDome, "the mount": slowMount} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			synctest.Test(t, func(t *testing.T) {
				w := sendsTheUnpark(t, slow)
				w.halt()
				w.api.deleteNamed(kindCollection(observatory.ReservationKind), "east-tonight")
				w.start()
				time.Sleep(4 * time.Minute)
				w.answers(slow)
				w.until(30*time.Minute, "the reservation does not go away", func() bool {
					_, exists := w.reservation("east-tonight")
					return !exists
				})
				last := ""
				for _, change := range w.indi.changes() {
					if strings.HasPrefix(change, slow.server+" "+slow.device+"."+slow.property+" ") {
						last = change
					}
				}
				if !strings.Contains(last, " PARK=On") {
					t.Errorf("the last change of %s = %q, want PARK=On", slow.property, last)
				}
			})
		})
	}
}

// The dome was found closed, but an unpark that an earlier operator sent can
// still start. StopSite waits for it before it switches the power off.
func TestStopSiteWaitsForAnUnparkThatCanStillStart(t *testing.T) {
	t.Parallel()
	synctest.Test(t, func(t *testing.T) {
		w := poweredDome(t)
		w.afterDeactivation(func() {
			w.halt()
			now := stamp()
			w.amendStatus(observatory.DomeKind, "lab", func(status map[string]any) {
				status["procedures"] = []any{map[string]any{"trigger": "activation", "state": "Running", "since": now, "startTime": now,
					"actions": []any{map[string]any{"action": "state: Unparked", "state": "Running", "moved": true, "startTime": now, "summary": "Unparking Dome lab"}}}}
			})
			w.start()
		})
		parks := w.indi.count(site, dome+"."+domePark)
		time.Sleep(3 * time.Minute)
		w.wantDomePower(true)
		w.indi.reports(site, dome, domePark, "UNPARK", "Busy")
		time.Sleep(20 * time.Second)
		w.indi.setState(site, dome, domePark, "Ok")
		w.phase("east-tonight", observatory.ReservationReleased, 30*time.Minute)
		if got := w.indi.count(site, dome+"."+domePark) - parks; got != 1 {
			t.Errorf("DOME_PARK got %d changes after the dome opened, want one park", got)
		}
	})
}

// The operator restarts while the activation opens the dome in the rain,
// and again after the closing trigger has closed it. Every move arrived, so
// nobody stopped the dome, and it opens after the rain.
func TestTwoRestartsInOneRainAreNoStop(t *testing.T) {
	t.Parallel()
	synctest.Test(t, func(t *testing.T) {
		w := startWorld(t)
		w.indi.preset(dome, domePark, "PARK")
		w.indi.preset(scope, mountPark, "PARK")
		w.indi.move(dome, domePark)
		w.reserve("east-tonight", map[string]any{"telescope": "east", "holder": "desktop"})
		w.until(10*time.Minute, "the dome does not start to open", func() bool { return w.indi.parked(site, dome, domePark) == "Busy UNPARK" })
		w.settle()
		w.weather("Alert")
		w.settle()
		w.restart()
		time.Sleep(10 * time.Second)
		w.indi.still(dome, domePark)
		w.indi.setState(site, dome, domePark, "Ok")
		w.domeIs(time.Minute, "Ok PARK")
		w.settle()
		w.restart()
		time.Sleep(time.Minute)
		w.weather("Ok")
		w.domeIs(30*time.Minute, "Ok UNPARK")
		if got := w.moveStopped(observatory.DomeKind, "lab"); strings.HasPrefix(got, "True") {
			t.Errorf("MoveStopped = %q, want no stop", got)
		}
	})
}

// It rains while the dome opens, so the closing trigger waits. Then the
// station falls silent and the operator restarts. The rain still counts.
func TestAClosingTriggerThatWaitsOutlastsARestart(t *testing.T) {
	t.Parallel()
	synctest.Test(t, func(t *testing.T) {
		w := startWorld(t)
		for kind, name := range map[observatory.Kind]string{observatory.DomeKind: "lab", observatory.MountKind: "east"} {
			w.amend(kind, name, func(spec map[string]any) { spec["triggers"] = spec["triggers"].([]any)[:1] })
		}
		w.indi.preset(dome, domePark, "PARK")
		w.indi.preset(scope, mountPark, "PARK")
		w.indi.move(dome, domePark)
		w.reserve("east-tonight", map[string]any{"telescope": "east", "holder": "desktop"})
		w.until(10*time.Minute, "the dome does not start to open", func() bool { return w.indi.parked(site, dome, domePark) == "Busy UNPARK" })
		w.weather("Alert")
		w.settle()
		w.weather("Idle")
		w.indi.presetState("Weather Simulator", "SAFETY_STATUS", "Idle")
		w.settle()
		w.restart()
		w.settle()
		w.indi.still(dome, domePark)
		w.indi.setState(site, dome, domePark, "Ok")
		w.wantAllParked(3 * time.Minute)
	})
}

// The activation waits for Safe for almost its whole timeout before it
// sends the dome's unpark. After a restart the unpark can still start for
// as long as any other.
func TestAnInterruptedMoveCountsFromItsSend(t *testing.T) {
	t.Parallel()
	for _, late := range []time.Duration{15 * time.Second, 2 * time.Minute} {
		t.Run(late.String(), func(t *testing.T) {
			t.Parallel()
			synctest.Test(t, func(t *testing.T) {
				w := startWorld(t)
				w.indi.preset(dome, domePark, "PARK")
				w.indi.preset(scope, mountPark, "PARK")
				w.indi.presetState("Weather Simulator", "SAFETY_STATUS", "Alert")
				w.indi.hold(dome, domePark)
				w.reserve("east-tonight", map[string]any{"telescope": "east", "holder": "desktop"})
				w.until(time.Minute, "the dome's activation does not start", func() bool {
					return lastRun(t, w, observatory.DomeKind, "lab", observatory.TriggerActivation).State == observatory.StepRunning
				})
				time.Sleep(9*time.Minute + 45*time.Second)
				w.weather("Ok")
				w.until(10*time.Second, "the operator does not send the unpark", func() bool { return w.indi.count(site, dome+"."+domePark) > 0 })
				w.settle()
				w.restart()
				w.weather("Alert")
				time.Sleep(late)
				w.answers(slowDome)
				w.domeIs(3*time.Minute, "Ok PARK")
				if got := w.moveStopped(observatory.DomeKind, "lab"); strings.HasPrefix(got, "True") {
					t.Errorf("MoveStopped = %q, want no stop", got)
				}
			})
		})
	}
}

// The activation finds the dome unparked, and the operator restarts after
// it sent only the shutter's opening. The shutter opens later, in the rain,
// and the operator closes it again, however often it restarted.
func TestAShutterThatOpensAfterRestartsIsClosedInTheRain(t *testing.T) {
	t.Parallel()
	for _, c := range []struct {
		name     string
		restarts int
		change   func(run map[string]any)
	}{
		{"one restart", 1, func(map[string]any) {}},
		{"two restarts", 2, func(map[string]any) {}},
		{"three restarts", 3, func(map[string]any) {}},
		{"a record without sentMove", 1, func(action map[string]any) { delete(action, "sentMove") }},
	} {
		t.Run(c.name, func(t *testing.T) {
			t.Parallel()
			synctest.Test(t, func(t *testing.T) {
				w := startWorld(t)
				w.indi.preset(dome, domePark, "UNPARK")
				w.indi.preset(dome, "DOME_SHUTTER", "SHUTTER_CLOSE")
				w.indi.preset(scope, mountPark, "PARK")
				w.indi.hold(dome, "DOME_SHUTTER")
				w.reserve("east-tonight", map[string]any{"telescope": "east", "holder": "desktop"})
				w.until(time.Minute, "the operator does not open the shutter", func() bool { return w.indi.count(site, dome+".DOME_SHUTTER") == 1 })
				w.settle()
				w.weather("Alert")
				w.settle()
				for range c.restarts {
					w.halt()
					w.amendStatus(observatory.DomeKind, "lab", func(status map[string]any) {
						for _, run := range status["procedures"].([]any) {
							c.change(run.(map[string]any)["actions"].([]any)[0].(map[string]any))
						}
					})
					w.start()
					time.Sleep(time.Minute)
				}
				w.answers(slowShutter)
				w.until(3*time.Minute, "the shutter does not close", func() bool {
					return w.indi.parked(site, dome, "DOME_SHUTTER") == "Ok SHUTTER_CLOSE"
				})
				w.domeIs(time.Minute, "Ok PARK")
				if got := w.moveStopped(observatory.DomeKind, "lab"); strings.HasPrefix(got, "True") {
					t.Errorf("MoveStopped = %q, want no stop", got)
				}
			})
		})
	}
}

// The operator sent the dome's unpark, which the driver is slow to answer,
// and it restarts before the shutter's turn. The record names only the
// dome's own move, so the opening was never sent and can go out, after any
// number of restarts. Rain holds it back, and the dome closes.
func TestAShutterThatWasNeverSentOpensAfterRestarts(t *testing.T) {
	t.Parallel()
	arrives := func(w *world) {
		w.halt()
		w.indi.reports(site, dome, domePark, "UNPARK", "Ok")
		w.start()
	}
	restart := func(w *world) {
		w.restart()
		time.Sleep(20 * time.Second)
	}
	rain := func(w *world) { w.weather("Alert") }
	for _, c := range []struct {
		name          string
		then          []func(*world)
		opened        int
		park, shutter string
	}{
		{"one restart", []func(*world){arrives}, 1, "Ok UNPARK", "Ok SHUTTER_OPEN"},
		{"two restarts", []func(*world){restart, arrives}, 1, "Ok UNPARK", "Ok SHUTTER_OPEN"},
		{"three restarts", []func(*world){restart, restart, arrives}, 1, "Ok UNPARK", "Ok SHUTTER_OPEN"},
		{"rain between two restarts", []func(*world){restart, rain, arrives}, 0, "Ok PARK", "Ok SHUTTER_CLOSE"},
		{"rain while the dome unparks", []func(*world){restart, restart, func(w *world) {
			w.indi.reports(site, dome, domePark, "UNPARK", "Busy")
			w.settle()
			w.weather("Alert")
			time.Sleep(20 * time.Second)
			w.indi.setState(site, dome, domePark, "Ok")
		}}, 0, "Ok PARK", "Ok SHUTTER_CLOSE"},
	} {
		t.Run(c.name, func(t *testing.T) {
			t.Parallel()
			synctest.Test(t, func(t *testing.T) {
				w := startWorld(t)
				w.indi.preset(dome, domePark, "PARK")
				w.indi.preset(dome, "DOME_SHUTTER", "SHUTTER_CLOSE")
				w.indi.preset(scope, mountPark, "PARK")
				w.indi.hold(dome, domePark)
				w.reserve("east-tonight", map[string]any{"telescope": "east", "holder": "desktop"})
				w.until(10*time.Minute, "the operator does not send the unpark", func() bool { return w.indi.count(site, dome+"."+domePark) > 0 })
				w.settle()
				w.indi.release(dome, domePark)
				for _, then := range c.then {
					then(w)
				}
				time.Sleep(3 * time.Minute)
				opened := 0
				for _, change := range w.indi.changes() {
					if strings.Contains(change, "DOME_SHUTTER ") && strings.Contains(change, "SHUTTER_OPEN=On") {
						opened++
					}
				}
				if opened != c.opened {
					t.Errorf("the shutter was sent %d openings, want %d", opened, c.opened)
				}
				if park, shutter := w.indi.parked(site, dome, domePark), w.indi.parked(site, dome, "DOME_SHUTTER"); park != c.park || shutter != c.shutter {
					t.Errorf("DOME_PARK = %q and DOME_SHUTTER = %q, want %q and %q", park, shutter, c.park, c.shutter)
				}
				if got := w.moveStopped(observatory.DomeKind, "lab"); strings.HasPrefix(got, "True") {
					t.Errorf("MoveStopped = %q, want no stop", got)
				}
			})
		})
	}
}

// It rained when the operator restarted after it sent the shutter's opening,
// and the closing trigger parked the dome before the activation went on. The
// operator restarts again. The dome's position is the trigger's own work, so
// the activation takes it for no stop, and the trigger still watches the
// shutter, also after one more restart.
func TestAClosingRunThatWentFirstIsNoStop(t *testing.T) {
	t.Parallel()
	for _, more := range []int{0, 1, 2} {
		t.Run(strings.Repeat("restart ", more+1), func(t *testing.T) {
			t.Parallel()
			synctest.Test(t, func(t *testing.T) {
				w := startWorld(t)
				w.indi.preset(dome, domePark, "UNPARK")
				w.indi.preset(dome, "DOME_SHUTTER", "SHUTTER_CLOSE")
				w.indi.preset(scope, mountPark, "PARK")
				w.indi.hold(dome, "DOME_SHUTTER")
				w.reserve("east-tonight", map[string]any{"telescope": "east", "holder": "desktop"})
				w.until(time.Minute, "the operator does not open the shutter", func() bool { return w.indi.count(site, dome+".DOME_SHUTTER") == 1 })
				w.settle()
				w.weather("Alert")
				w.settle()
				w.halt()
				w.indi.reports(site, dome, domePark, "PARK", "Ok")
				w.amendStatus(observatory.DomeKind, "lab", func(status map[string]any) {
					now := stamp()
					runs := status["procedures"].([]any)
					run := runs[slices.IndexFunc(runs, func(run any) bool { return run.(map[string]any)["trigger"] == "triggers[0]" })].(map[string]any)
					run["state"], run["startTime"], run["attempts"] = "Running", now, 1
					run["actions"] = []any{map[string]any{"action": "state: Parked", "state": "Running", "moved": true, "startTime": now, "summary": "Parking Dome lab",
						"sentMove": map[string]any{"property": domePark, "time": now}}}
				})
				w.start()
				for range more {
					time.Sleep(time.Minute)
					w.restart()
				}
				time.Sleep(time.Minute)
				w.answers(slowShutter)
				w.until(3*time.Minute, "the shutter does not close", func() bool {
					return w.indi.parked(site, dome, "DOME_SHUTTER") == "Ok SHUTTER_CLOSE" && w.indi.count(site, dome+".DOME_SHUTTER") == 2
				})
				if got := w.moveStopped(observatory.DomeKind, "lab"); strings.HasPrefix(got, "True") {
					t.Errorf("MoveStopped = %q, want no stop", got)
				}
			})
		})
	}
}
