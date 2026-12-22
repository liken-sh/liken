package main

// A mount whose driver reports no park state keeps the dome open only
// while it can be unparked (silentmounts.go). Each test states what the
// dome does in the rain, or when it is asked to park.

import (
	"testing"
	"testing/synctest"
	"time"

	"github.com/liken-sh/liken/observatory-operator/observatory"
)

// The INDI names of the example's dome and mounts, their park
// properties, and the observatory's server.
const (
	dome      = "Dome Simulator"
	domePark  = "DOME_PARK"
	scope     = "Telescope Simulator"
	mountPark = "TELESCOPE_PARK"
	site      = "lab-observatory"
)

// wantParked waits an hour, longer than any step or action has, and
// then checks that a dome or a mount is parked.
func (w *world) wantParked(server, device, property string) {
	w.t.Helper()
	w.parkIs(server, device, property, "Ok PARK")
}

func (w *world) parkIs(server, device, property, want string) {
	w.t.Helper()
	time.Sleep(time.Hour)
	synctest.Wait()
	if got := w.indi.parked(server, device, property); got != want {
		w.t.Errorf("an hour later, %s on %s is %q, want %q", property, server, got, want)
	}
}

// West's reservation holds its telescope and waits for a person, so it
// has started no mount.
func TestTheDomeParksWhileAnotherTelescopeWaitsForAPerson(t *testing.T) {
	t.Parallel()
	synctest.Test(t, func(t *testing.T) {
		w := readyWorld(t)
		w.amend(observatory.TelescopeKind, "west", func(spec map[string]any) {
			spec["requires"] = []any{map[string]any{"kind": "Telescope", "name": "west", "type": "SetUp"}}
		})
		w.reserve("west-tonight", map[string]any{"telescope": "west", "holder": "desktop"})
		w.until(5*time.Minute, "west does not wait in Requires", func() bool {
			r, _ := w.reservation("west-tonight")
			return stepOf(r, observatory.StepRequires).State == observatory.StepRunning
		})
		w.weather("Alert")
		w.wantParked("east-telescope", scope, mountPark)
		w.wantParked(site, dome, domePark)
	})
}

func TestTheDomeParksWhenAnotherTelescopesMountNeverStarted(t *testing.T) {
	t.Parallel()
	synctest.Test(t, func(t *testing.T) {
		w := readyWorld(t)
		w.api.holdPending("west-mount")
		w.reserve("west-tonight", map[string]any{"telescope": "west", "holder": "desktop"})
		w.phase("west-tonight", observatory.ReservationFailed, 30*time.Minute)
		w.weather("Alert")
		w.wantParked("east-telescope", scope, mountPark)
		w.wantParked(site, dome, domePark)
	})
}

// The mount connected before the camera failed the Connect step. Its
// tube can point anywhere, so it keeps the dome open after its driver
// stops reporting, although the step never ended well.
func TestAMountThatConnectedBeforeItsStepFailedKeepsTheDomeOpen(t *testing.T) {
	t.Parallel()
	synctest.Test(t, func(t *testing.T) {
		w := startWorld(t)
		w.indi.refuse("CCD Simulator", "CONNECTION")
		w.reserve("east-tonight", map[string]any{"telescope": "east", "holder": "desktop"})
		w.phase("east-tonight", observatory.ReservationFailed, 30*time.Minute)
		w.api.holdPending("east-mount")
		w.api.deleteNamed(podsCollection, "east-mount")
		w.relayedLast(site, mountPark, mountsUnparkedToLab)
		w.indi.ask(site, dome, domePark, "PARK=On", "UNPARK=Off")
		w.parkIs(site, dome, domePark, "Alert UNPARK")
	})
}

func TestADeletedMountWhoseParkFailedKeepsTheDomeOpen(t *testing.T) {
	t.Parallel()
	synctest.Test(t, func(t *testing.T) {
		w := readyWorld(t)
		w.indi.refuse(scope, mountPark)
		w.api.deleteNamed(kindCollection(observatory.MountKind), "east")
		w.until(20*time.Minute, "the mount's pod is still there", func() bool {
			_, exists := w.api.object(podsCollection, "east-mount")
			return !exists
		})
		w.weather("Alert")
		w.parkIs(site, dome, domePark, "Alert UNPARK")
		if _, exists := w.api.object(kindCollection(observatory.MountKind), "east"); !exists {
			t.Fatal("the Mount east is gone, want it kept by its finalizer until a person removes it")
		}

		// A person has parked the mount by hand, and says so.
		w.dropFinalizer(observatory.MountKind, "east")
		w.api.deleteNamed(kindCollection(observatory.MountKind), "east")
		w.gone(observatory.MountKind, "east", time.Minute)
		w.relayedLast(site, mountPark, mountsParkedToLab)
		w.indi.ask(site, dome, domePark, "PARK=On", "UNPARK=Off")
		w.wantParked(site, dome, domePark)
	})
}

// The reservation is gone, so only the mount's own record says that it
// did not park.
func TestADeletedMountWhoseParkFailedKeepsTheDomeOpenAfterItsReservation(t *testing.T) {
	t.Parallel()
	synctest.Test(t, func(t *testing.T) {
		w := bothReady(t)
		w.indi.refuse(scope, mountPark)
		w.api.deleteNamed(kindCollection(observatory.MountKind), "east")
		w.until(20*time.Minute, "the mount's pod is still there", func() bool {
			_, exists := w.api.object(podsCollection, "east-mount")
			return !exists
		})
		w.dropFinalizer(observatory.ReservationKind, "east-tonight")
		w.api.deleteNamed(kindCollection(observatory.ReservationKind), "east-tonight")
		w.gone(observatory.ReservationKind, "east-tonight", time.Minute)
		w.indi.accept(scope, mountPark)
		w.indi.ask("west-telescope", scope, mountPark, "PARK=On", "UNPARK=Off")
		time.Sleep(time.Minute)
		w.indi.ask(site, dome, domePark, "PARK=On", "UNPARK=Off")
		if got := w.indi.parked(site, dome, domePark); got != "Alert UNPARK" {
			t.Errorf("DOME_PARK is %q after a park, want Alert with UNPARK On", got)
		}
	})
}

func TestADeletedMountThatParkedLeavesTheDomeFree(t *testing.T) {
	t.Parallel()
	synctest.Test(t, func(t *testing.T) {
		w := readyWorld(t)
		w.api.deleteNamed(kindCollection(observatory.MountKind), "east")
		w.gone(observatory.MountKind, "east", 20*time.Minute)
		w.weather("Alert")
		w.wantParked(site, dome, domePark)
	})
}

// A mount whose deactivation never asks for a park stays where it is on
// purpose, so it holds the dome only until its deactivation has ended.
func TestAMountThatIsNeverAskedToParkLeavesTheDomeFreeAtTheEnd(t *testing.T) {
	t.Parallel()
	synctest.Test(t, func(t *testing.T) {
		w := startWorld(t)
		w.amend(observatory.MountKind, "west", func(spec map[string]any) { delete(spec, "deactivation") })
		w.reserve("east-tonight", map[string]any{"telescope": "east", "holder": "desktop"})
		w.reserve("west-tonight", map[string]any{"telescope": "west", "holder": "desktop",
			"end": time.Now().Add(30 * time.Minute).UTC().Format(time.RFC3339)})
		w.phase("east-tonight", observatory.ReservationReady, 10*time.Minute)
		w.phase("west-tonight", observatory.ReservationReleased, time.Hour)
		w.weather("Alert")
		w.wantParked("east-telescope", scope, mountPark)
		w.wantParked(site, dome, domePark)
	})
}
