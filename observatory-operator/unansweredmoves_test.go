package main

import (
	"strings"
	"testing"
	"testing/synctest"
	"time"

	"github.com/liken-sh/liken/observatory-operator/observatory"
)

// The mount's driver hangs before it answers the unpark, whose action has a
// timeout of hours. The rain comes, and the dome doesn't wait for hours. The
// mount gets no second change, because the driver can still get the first.
func TestAHungMountDoesNotKeepTheDomeOpenInTheRain(t *testing.T) {
	t.Parallel()
	for _, c := range []struct {
		name     string
		restarts int
	}{
		{"the operator runs on", 0},
		{"the operator restarts", 1},
		{"the operator restarts every 4 minutes", 5},
	} {
		t.Run(c.name, func(t *testing.T) {
			t.Parallel()
			synctest.Test(t, func(t *testing.T) {
				w := startWorld(t)
				w.amend(observatory.MountKind, "east", func(spec map[string]any) {
					spec["activation"].([]any)[0].(map[string]any)["timeout"] = "2h"
				})
				w.indi.preset(scope, mountPark, "PARK")
				w.indi.hold(scope, mountPark)
				w.reserve("east-tonight", map[string]any{"telescope": "east", "holder": "desktop"})
				w.until(10*time.Minute, "the operator does not send the unpark", func() bool {
					return w.indi.count("east-telescope", scope+"."+mountPark) > 0
				})
				w.settle()
				w.weather("Alert")
				for second := range 11 * 60 {
					if second%240 == 0 && second/240 < c.restarts {
						w.restart()
					}
					if w.indi.parked(site, dome, domePark) == "Ok PARK" {
						t.Logf("the dome closed %v after the rain began", time.Duration(second)*time.Second)
						break
					}
					time.Sleep(time.Second)
				}
				w.domeIs(time.Second, "Ok PARK")
				time.Sleep(time.Hour)
				if n := w.indi.count("east-telescope", scope+"."+mountPark); n != 1 {
					t.Errorf("the mount got %d changes, want only the unpark", n)
				}
			})
		})
	}
}

// A driver that never answered did not move the mount, so nothing stopped.
func TestAMoveWithoutAnAnswerIsNoStop(t *testing.T) {
	t.Parallel()
	synctest.Test(t, func(t *testing.T) {
		w := sendsTheUnpark(t, slowMount)
		time.Sleep(6 * time.Minute)
		run := lastRun(t, w, observatory.MountKind, "east", observatory.TriggerActivation)
		if run.State != observatory.StepFailed || !strings.HasSuffix(run.Summary, "its driver never answered, so the move did not start") {
			t.Errorf("the mount's activation is %s %q, want Failed without an answer", run.State, run.Summary)
		}
		w.wantMoveStopped(observatory.MountKind, "east", "")
	})
}

// A roof can need longer than a driver has for its answer. Once the driver
// has said that the roof moves, the action's whole timeout counts.
func TestASlowRoofHasTheTimeoutOfItsAction(t *testing.T) {
	t.Parallel()
	synctest.Test(t, func(t *testing.T) {
		w := startWorld(t)
		w.amend(observatory.DomeKind, "lab", func(spec map[string]any) {
			spec["activation"].([]any)[0].(map[string]any)["timeout"] = "25m"
		})
		w.indi.preset(dome, domePark, "PARK")
		w.indi.move(dome, domePark)
		w.reserve("east-tonight", map[string]any{"telescope": "east", "holder": "desktop"})
		w.until(10*time.Minute, "the dome does not start to open", func() bool { return w.indi.parked(site, dome, domePark) == "Busy UNPARK" })
		time.Sleep(20 * time.Minute)
		w.indi.setState(site, dome, domePark, "Ok")
		time.Sleep(time.Minute)
		if run := lastRun(t, w, observatory.DomeKind, "lab", observatory.TriggerActivation); run.State != observatory.StepDone {
			t.Errorf("the dome's activation is %s %q, want Done", run.State, run.Summary)
		}
	})
}

// The dome's driver ends without an answer and comes back as it was, so the
// operator sends the unpark again. An interrupted move counts from the last
// send, so the record has that time.
func TestARepeatedSendHasItsOwnTime(t *testing.T) {
	t.Parallel()
	synctest.Test(t, func(t *testing.T) {
		w := sendsTheUnpark(t, slowDome)
		time.Sleep(3 * time.Minute)
		w.api.recreate("lab-dome")
		w.until(time.Minute, "the operator does not send the unpark again", func() bool { return w.indi.count(site, dome+"."+domePark) == 2 })
		w.settle()
		sent := lastRun(t, w, observatory.DomeKind, "lab", observatory.TriggerActivation).Actions[0].SentMove
		if sent == nil || time.Since(sent.Time) > 10*time.Second {
			t.Errorf("sentMove = %+v at %s, want the time of the second send", sent, time.Now().UTC())
		}
	})
}
