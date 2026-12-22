package main

// Tests of a telescope whose machine loses its power in the rain. The
// INDI server and the TCP connections can outlast the driver for minutes.

import (
	"strings"
	"testing"
	"testing/synctest"
	"time"

	"github.com/liken-sh/liken/observatory-operator/observatory"
)

// The machine of a mount that tracks loses its power, and it rains. No
// park was sent, so nothing stopped. When the machine is back, the mount
// parks at once and the dome closes with no help from a person.
func TestAMountThatLostItsPowerParksWhenItIsBack(t *testing.T) {
	t.Parallel()
	synctest.Test(t, func(t *testing.T) {
		w := readyWorld(t)
		w.api.holdPending("east-mount")
		w.api.deleteNamed(podsCollection, "east-mount")
		time.Sleep(time.Minute)
		w.weather("Alert")
		time.Sleep(time.Hour)
		w.api.setPodReady("east-mount")
		w.until(20*time.Second, "the mount does not park and the dome does not close", func() bool {
			return w.indi.parked("east-telescope", scope, mountPark) == "Ok PARK" && w.indi.parked(site, dome, domePark) == "Ok PARK"
		})
		if got := w.moveStopped(observatory.MountKind, "east"); strings.HasPrefix(got, "True") {
			t.Errorf("MoveStopped = %q, want no stop, because no move was sent", got)
		}
	})
}

// A mount stopped on its way to its park in the rain, so the dome stays
// open. Once the mount has parked, the dome closes by itself.
func TestTheDomeFollowsAMountThatParksAfterARetry(t *testing.T) {
	t.Parallel()
	synctest.Test(t, func(t *testing.T) {
		w := readyWorld(t)
		w.indi.move(scope, mountPark)
		w.weather("Alert")
		w.until(time.Minute, "the mount does not start to park", func() bool {
			return w.indi.parked("east-telescope", scope, mountPark) == "Busy PARK"
		})
		w.stopHalfway("east-telescope", scope, mountPark)
		w.wantMoveStopped(observatory.MountKind, "east", "True StoppedShort")
		time.Sleep(time.Hour)
		if got := w.indi.parked(site, dome, domePark); !strings.Contains(got, "UNPARK") {
			t.Fatalf("DOME_PARK = %q over a mount that stopped, want it open", got)
		}
		w.indi.still(scope, mountPark)
		w.annotateRetry(observatory.MountKind, "east")
		w.domeIs(time.Minute, "Ok PARK")
	})
}
