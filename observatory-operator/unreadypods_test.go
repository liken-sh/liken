package main

import (
	"strings"
	"testing"
	"testing/synctest"
	"time"

	"github.com/liken-sh/liken/observatory-operator/observatory"
)

// A pod that is not Ready takes the state of its device out of the status
// for a while (status.go). The closing triggers must come through that.

// The node of the dome or of the mount does not report while it rains.
// Nothing moves without an answer from the driver, and once the pod is
// Ready again, the mount parks and the dome closes.
func TestTheRoofClosesWhenAPodIsReadyAgain(t *testing.T) {
	t.Parallel()
	for _, c := range []struct{ pod, server, device, property string }{
		{"lab-dome", site, dome, domePark},
		{"east-mount", "east-telescope", scope, mountPark},
	} {
		t.Run(c.pod, func(t *testing.T) {
			t.Parallel()
			synctest.Test(t, func(t *testing.T) {
				w := readyWorld(t)
				w.indi.hold(c.device, c.property)
				w.api.setPodUnready(c.pod)
				w.settle()
				w.weather("Alert")
				time.Sleep(20 * time.Minute)
				if got := w.indi.parked(site, dome, domePark); got == "Ok PARK" {
					t.Fatalf("DOME_PARK = %q, want the dome open while %s does not answer", got, c.pod)
				}
				w.indi.release(c.device, c.property)
				w.api.recreate(c.pod)
				w.until(time.Minute, "the mount does not park and the dome does not close", func() bool {
					return w.indi.parked("east-telescope", scope, mountPark) == "Ok PARK" && w.indi.parked(site, dome, domePark) == "Ok PARK"
				})
			})
		})
	}
}

// The rain closed the dome, and then the dome's pod and the station's stop
// being Ready for an hour. That is no new rain, so the dome is not parked
// again, and it opens when the station reports 20 minutes of dry weather.
func TestAClosedDomeStaysClosedWhileItsPodIsNotReady(t *testing.T) {
	t.Parallel()
	synctest.Test(t, func(t *testing.T) {
		w := readyWorld(t)
		w.weather("Alert")
		w.domeIs(5*time.Minute, "Ok PARK")
		sent := w.indi.count(site, dome+"."+domePark)
		// The drivers come back to the same weather and the same dome.
		w.indi.preset(dome, domePark, "PARK")
		w.indi.presetState("Weather Simulator", "SAFETY_STATUS", "Alert")
		pods := []string{"lab-dome", "lab-weatherstation"}
		for _, pod := range pods {
			w.api.setPodUnready(pod)
		}
		time.Sleep(time.Hour)
		for _, pod := range pods {
			w.api.setPodReady(pod)
		}
		time.Sleep(time.Hour)
		if n := w.indi.count(site, dome+"."+domePark) - sent; n != 0 {
			t.Errorf("the dome got %d changes in the same rain, want none", n)
		}
		if got := w.moveStopped(observatory.DomeKind, "lab"); strings.HasPrefix(got, "True") {
			t.Errorf("MoveStopped = %q, want no stop", got)
		}
		w.weather("Ok")
		w.domeIs(25*time.Minute, "Ok UNPARK")
	})
}
