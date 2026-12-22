package main

// A mount whose driver reports no park state keeps the dome open only
// while it can be unparked (silentmounts.go). Each test states what the
// dome does in the rain, or when it is asked to park.

import (
	"strings"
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

// losesTheMount takes the pod of telescope east's mount away, and no new
// one starts.
func (w *world) losesTheMount() {
	w.t.Helper()
	w.api.holdPending("east-mount")
	w.api.deleteNamed(podsCollection, "east-mount")
}

// The mount's driver goes away during the session, and then it rains. The
// last report of the mount decides whether the dome closes.
func TestTheLastReportOfASilentMountDecidesInTheRain(t *testing.T) {
	t.Parallel()
	for _, c := range []struct {
		name  string
		last  func(w *world)
		again bool
		shuts bool
	}{
		{"parked", func(w *world) { w.indi.ask("east-telescope", scope, mountPark, "PARK=On", "UNPARK=Off") }, false, true},
		{"parked, and a new operator", func(w *world) { w.indi.ask("east-telescope", scope, mountPark, "PARK=On", "UNPARK=Off") }, true, true},
		{"unparked", func(*world) {}, false, false},
		{"unparked, and a new operator", func(*world) {}, true, false},
	} {
		t.Run(c.name, func(t *testing.T) {
			t.Parallel()
			synctest.Test(t, func(t *testing.T) {
				w := readyWorld(t)
				c.last(w)
				w.settle()
				w.losesTheMount()
				w.settle()
				if c.again {
					w.restart()
				}
				w.weather("Alert")
				time.Sleep(2 * time.Minute)
				if got := w.indi.parked(site, dome, domePark); (got == "Ok PARK") != c.shuts {
					t.Errorf("DOME_PARK = %q after 2 minutes of rain, want it closed: %t", got, c.shuts)
				}
			})
		})
	}
}

// The mount begins to move, and its driver goes away before the operator
// has written that to the API server.
func TestAParkedMountThatBeganToMoveKeepsTheDomeOpen(t *testing.T) {
	t.Parallel()
	synctest.Test(t, func(t *testing.T) {
		w := readyWorld(t)
		w.indi.ask("east-telescope", scope, mountPark, "PARK=On", "UNPARK=Off")
		w.settle()
		w.indi.reports("east-telescope", scope, mountPark, "UNPARK", "Busy")
		synctest.Wait()
		w.losesTheMount()
		w.weather("Alert")
		time.Sleep(20 * time.Minute)
		if got := w.indi.parked(site, dome, domePark); got == "Ok PARK" {
			t.Errorf("DOME_PARK = %q over a mount that began to move, want the dome open", got)
		}
	})
}

// The operator sent the unpark, and the mount's driver went away before it
// answered. The last report says that the mount is parked, and nobody knows
// whether it moved.
func TestAMountWhoseUnparkHadNoAnswerKeepsTheDomeOpen(t *testing.T) {
	t.Parallel()
	for _, c := range []struct {
		name  string
		hangs time.Duration
		again bool
	}{
		{"the same operator", 0, false},
		{"a new operator", 0, true},
		{"after the unpark's timeout", 3 * time.Hour, false},
	} {
		t.Run(c.name, func(t *testing.T) {
			t.Parallel()
			synctest.Test(t, func(t *testing.T) {
				w := sendsTheUnpark(t, slowMount)
				time.Sleep(c.hangs)
				if c.again {
					w.halt()
				}
				w.losesTheMount()
				if c.again {
					time.Sleep(15 * time.Minute)
					w.start()
				}
				w.weather("Alert")
				time.Sleep(20 * time.Minute)
				if got := w.indi.parked(site, dome, domePark); got == "Ok PARK" {
					t.Errorf("DOME_PARK = %q over a mount that may have unparked, want the dome open", got)
				}
			})
		})
	}
}

// Another client unparks the mount while no operator runs. The new
// operator reads the mount before the dome may close.
func TestANewOperatorReadsTheMountBeforeTheDomeCloses(t *testing.T) {
	t.Parallel()
	synctest.Test(t, func(t *testing.T) {
		w := readyWorld(t)
		w.indi.ask("east-telescope", scope, mountPark, "PARK=On", "UNPARK=Off")
		w.settle()
		w.halt()
		w.indi.ask("east-telescope", scope, mountPark, "PARK=Off", "UNPARK=On")
		w.weather("Alert")
		w.indi.listenLate("east-telescope", 8)
		relays := len(w.indi.relays())
		w.start()
		time.Sleep(3 * time.Second)
		for _, r := range w.indi.relays()[relays:] {
			if r == mountsParkedToLab {
				t.Errorf("the operator relayed %q before it had read the mount", r)
			}
		}
	})
}

// The mount went silent parked, somebody moved it, and its driver comes back
// while the dome closes. The dome's move goes to its end, and the summary
// says what happened.
func TestAMountThatComesBackUnparkedWhileTheDomeCloses(t *testing.T) {
	t.Parallel()
	synctest.Test(t, func(t *testing.T) {
		w := readyWorld(t)
		w.indi.ask("east-telescope", scope, mountPark, "PARK=On", "UNPARK=Off")
		w.settle()
		w.losesTheMount()
		w.settle()
		w.indi.move(dome, domePark)
		w.weather("Alert")
		w.until(5*time.Minute, "the dome does not start to close", func() bool { return w.indi.parked(site, dome, domePark) == "Busy PARK" })
		w.indi.preset(scope, mountPark, "UNPARK")
		w.indi.hold(scope, mountPark)
		w.api.setPodReady("east-mount")
		time.Sleep(20 * time.Second)
		sent := w.indi.count(site, dome+"."+domePark)
		w.indi.setState(site, dome, domePark, "Ok")
		w.settle()
		if n := w.indi.count(site, dome+"."+domePark); n != sent || w.indi.parked(site, dome, domePark) != "Ok PARK" {
			t.Errorf("DOME_PARK = %q after %d more changes, want Ok PARK and none", w.indi.parked(site, dome, domePark), n-sent)
		}
		run := lastRun(t, w, observatory.DomeKind, "lab", "triggers[0]")
		if want := "parked Dome lab, but Mount east reported before the end that it is not parked"; run.State != observatory.StepDone || !strings.Contains(run.Summary, want) {
			t.Errorf("the dome's closing run is %s %q, want Done with %q", run.State, run.Summary, want)
		}
	})
}
