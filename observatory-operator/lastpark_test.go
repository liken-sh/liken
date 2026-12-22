package main

// The last park state that a mount reported outlives its driver
// (silentmounts.go). Each test unparks a mount from another INDI client,
// lets its driver stop, and then has something ask the dome to park.

import (
	"slices"
	"strings"
	"testing"
	"testing/synctest"
	"time"

	"github.com/liken-sh/liken/observatory-operator/observatory"
)

// unparkInKStars unparks telescope east's mount from another client.
func (w *world) unparkInKStars() {
	w.t.Helper()
	w.indi.ask("east-telescope", scope, mountPark, "PARK=Off", "UNPARK=On")
	if got := w.indi.parked("east-telescope", scope, mountPark); got != "Ok UNPARK" {
		w.t.Fatalf("TELESCOPE_PARK = %q after another client unparked the mount, want %q", got, "Ok UNPARK")
	}
	w.settle()
}

// losesReservation removes east-tonight from the store and waits until
// the mount's driver has stopped.
func (w *world) losesReservation() {
	w.t.Helper()
	w.vanish("east-tonight")
	w.until(10*time.Minute, "the mount's pod is still there", func() bool {
		_, exists := w.api.object(podsCollection, "east-mount")
		return !exists
	})
	w.settle()
}

// The camera still warms after the mount parked. A person unparks the
// mount in that time, so its park is Done and it is unparked when the
// telescope disconnects.
func TestAMountThatWasUnparkedAgainStaysConnected(t *testing.T) {
	t.Parallel()
	synctest.Test(t, func(t *testing.T) {
		w := readyWorld(t)
		w.indi.hold(camera, "CCD_TEMPERATURE")
		w.endIn("east-tonight", "east", time.Minute)
		w.until(5*time.Minute, "the dome does not park", func() bool { return w.indi.parked(site, dome, domePark) == "Ok PARK" })
		w.openDome()
		w.settle()
		w.unparkInKStars()
		w.phase("east-tonight", observatory.ReservationFailed, time.Hour)
		want := "Mount east is unparked, so it stays connected: park it, for example in KStars, and then retry with the annotation observatory.liken.sh/retry=1"
		w.wantFailed("east-tonight", observatory.StepDisconnect, want)
		if got := w.indi.connected("east-telescope"); !slices.Contains(got, scope) || !slices.Contains(got, camera) {
			t.Errorf("connected = %q, want the mount and the camera among them", got)
		}

		w.retry("east-tonight")
		time.Sleep(time.Minute)
		w.wantFailed("east-tonight", observatory.StepDisconnect, want)

		w.indi.ask("east-telescope", scope, mountPark, "PARK=On", "UNPARK=Off")
		w.settle()
		w.retry("east-tonight")
		w.phase("east-tonight", observatory.ReservationReleased, 30*time.Minute)
		if got := w.lastSent(site, dome, domePark); got != " PARK=On UNPARK=Off" {
			t.Errorf("the last change of the dome's park = %q, want PARK=On", got)
		}
	})
}

// The camera takes its time to disconnect, and a person unparks the
// mount meanwhile. The mount's turn comes after the camera's.
func TestAMountThatIsUnparkedWhileTheCameraDisconnectsStaysConnected(t *testing.T) {
	t.Parallel()
	synctest.Test(t, func(t *testing.T) {
		w := readyWorld(t)
		w.indi.hold(camera, "CONNECTION")
		w.endIn("east-tonight", "east", time.Minute)
		w.until(10*time.Minute, "the camera is not asked to disconnect", func() bool {
			r, _ := w.reservation("east-tonight")
			return strings.Contains(stepOf(r, observatory.StepDisconnect).Summary, "Camera")
		})
		w.openDome()
		w.settle()
		w.unparkInKStars()
		w.indi.release(camera, "CONNECTION")
		w.indi.ask("east-telescope", camera, "CONNECTION", "CONNECT=Off", "DISCONNECT=On")
		w.phase("east-tonight", observatory.ReservationFailed, 10*time.Minute)
		w.wantFailed("east-tonight", observatory.StepDisconnect, "Mount east is unparked")
		if got := w.indi.connected("east-telescope"); !slices.Contains(got, scope) {
			t.Errorf("connected = %q, want the mount among them", got)
		}
	})
}

// The mount's driver restarts while the person is on the way to park it.
// The operator connects it again, so that the person can.
func TestAnUnparkedMountIsConnectedAgainAfterDisconnectFailed(t *testing.T) {
	t.Parallel()
	synctest.Test(t, func(t *testing.T) {
		w := readyWorld(t)
		w.indi.hold(camera, "CCD_TEMPERATURE")
		w.endIn("east-tonight", "east", time.Minute)
		w.until(5*time.Minute, "the dome does not park", func() bool { return w.indi.parked(site, dome, domePark) == "Ok PARK" })
		w.openDome()
		w.settle()
		w.unparkInKStars()
		w.phase("east-tonight", observatory.ReservationFailed, time.Hour)
		w.api.deleteNamed(podsCollection, "east-mount")
		w.until(5*time.Minute, "the mount does not connect again", func() bool {
			_, exists := w.api.object(podsCollection, "east-mount")
			return exists && slices.Contains(w.indi.connected("east-telescope"), scope)
		})
	})
}

// A mount that is silent when the telescope disconnects can be in any
// position, unless its last report was that it is parked.
func TestDisconnectAsksForTheLastReportOfASilentMount(t *testing.T) {
	t.Parallel()
	for _, c := range []struct {
		name    string
		unparks bool
		phase   observatory.ReservationPhase
	}{
		{"parked", false, observatory.ReservationReleased},
		{"unparked", true, observatory.ReservationFailed},
	} {
		t.Run(c.name, func(t *testing.T) {
			t.Parallel()
			synctest.Test(t, func(t *testing.T) {
				w := readyWorld(t)
				w.indi.hold(camera, "CCD_TEMPERATURE")
				w.endIn("east-tonight", "east", time.Minute)
				w.until(5*time.Minute, "the dome does not park", func() bool { return w.indi.parked(site, dome, domePark) == "Ok PARK" })
				if c.unparks {
					w.openDome()
					w.settle()
					w.unparkInKStars()
				}
				w.settle()
				w.indi.hold(scope, "CONNECTION")
				w.api.deleteNamed(podsCollection, "east-mount")
				time.Sleep(time.Minute)
				w.indi.release(camera, "CCD_TEMPERATURE")
				w.indi.setState("east-telescope", camera, "CCD_TEMPERATURE", "Ok")
				w.phase("east-tonight", c.phase, time.Hour)
				if c.unparks {
					w.wantFailed("east-tonight", observatory.StepDisconnect, "Mount east is not connected, and its last report was that it is unparked: "+
						"check its driver and park it, or park it by hand, delete the Mount, and remove the finalizer observatory.liken.sh/deactivate from it, and then retry")
					w.api.deleteNamed(kindCollection(observatory.MountKind), "east")
					time.Sleep(time.Minute)
					w.dropFinalizer(observatory.MountKind, "east")
					w.api.deleteNamed(kindCollection(observatory.MountKind), "east")
					w.gone(observatory.MountKind, "east", time.Minute)
					time.Sleep(time.Minute)
					w.retry("east-tonight")
					w.phase("east-tonight", observatory.ReservationReleased, time.Hour)
				}
			})
		})
	}
}

// The driver comes back without its hardware after the mount parked, and
// defines no park property. The mount may have been moved by hand since.
func TestAMountWithNoParkStateStaysConnected(t *testing.T) {
	t.Parallel()
	synctest.Test(t, func(t *testing.T) {
		w := readyWorld(t)
		w.indi.hold(camera, "CCD_TEMPERATURE")
		w.endIn("east-tonight", "east", time.Minute)
		w.until(5*time.Minute, "the dome does not park", func() bool { return w.indi.parked(site, dome, domePark) == "Ok PARK" })
		w.settle()
		w.indi.withhold(scope, mountPark)
		w.api.recreate("east-mount")
		w.wantConnected("east-telescope", scope, 2*time.Minute)
		w.phase("east-tonight", observatory.ReservationFailed, time.Hour)
		w.wantFailed("east-tonight", observatory.StepDisconnect, "Mount east reports no park state, so it stays connected")
		w.wantConnected("east-telescope", scope, time.Second)
	})
}

// The owner of this mount leaves it unparked on purpose.
func TestAMountThatIsNotAskedToParkDisconnectsUnparked(t *testing.T) {
	t.Parallel()
	synctest.Test(t, func(t *testing.T) {
		w := startWorld(t)
		w.amend(observatory.MountKind, "east", func(spec map[string]any) { delete(spec, "deactivation") })
		w.amend(observatory.DomeKind, "lab", func(spec map[string]any) { delete(spec, "deactivation") })
		w.readyTogether("east-tonight")
		w.endIn("east-tonight", "east", time.Minute)
		w.phase("east-tonight", observatory.ReservationReleased, 30*time.Minute)
	})
}

// Nothing in the mount's runs says that it is unparked: the operator
// never unparked it, or its last park ended Done. Only its own report
// does.
func TestTheDomeStaysOpenOverAMountThatAnotherClientUnparked(t *testing.T) {
	t.Parallel()
	for _, c := range []struct {
		name  string
		first func(*world)
	}{
		{"the operator never moved the mount", func(w *world) {}},
		{"the mount's own park failed", func(w *world) {
			w.indi.refuse(scope, mountPark)
			w.endIn("east-tonight", "east", time.Minute)
			w.phase("east-tonight", observatory.ReservationFailed, 30*time.Minute)
			w.indi.accept(scope, mountPark)
		}},
		{"the operator restarted since", func(w *world) {
			w.losesReservation()
			w.halt()
			w.start()
		}},
	} {
		t.Run(c.name, func(t *testing.T) {
			t.Parallel()
			synctest.Test(t, func(t *testing.T) {
				w := startWorld(t)
				w.amend(observatory.MountKind, "east", func(spec map[string]any) { delete(spec, "activation") })
				w.readyTogether("east-tonight", "west-tonight")
				w.unparkInKStars()
				c.first(w)
				if _, exists := w.reservation("east-tonight"); exists {
					w.losesReservation()
				}
				w.endIn("west-tonight", "west", time.Minute)
				w.phase("west-tonight", observatory.ReservationFailed, 30*time.Minute)
				if got := w.indi.parked(site, dome, domePark); got != "Alert UNPARK" {
					t.Errorf("DOME_PARK = %q over a mount that was left unparked, want %q", got, "Alert UNPARK")
				}
			})
		})
	}
}

// The mount closes for the rain and its park ends Done. A person unparks
// it after that.
func TestTheDomeStaysOpenOverAMountThatWasUnparkedAfterTheRain(t *testing.T) {
	t.Parallel()
	synctest.Test(t, func(t *testing.T) {
		w := bothReady(t)
		w.weather("Alert")
		time.Sleep(time.Minute)
		w.weather("Ok")
		w.until(time.Hour, "the dome does not open again", func() bool { return w.indi.parked(site, dome, domePark) == "Ok UNPARK" })
		w.settle()
		w.unparkInKStars()
		w.losesReservation()
		w.endIn("west-tonight", "west", time.Minute)
		w.phase("west-tonight", observatory.ReservationFailed, 30*time.Minute)
		if got := w.indi.parked(site, dome, domePark); got != "Alert UNPARK" {
			t.Errorf("DOME_PARK = %q over a mount that was left unparked, want %q", got, "Alert UNPARK")
		}
	})
}

// A person deletes the mount that keeps the dome open. The object stays,
// so the dome stays open, until the person removes the finalizer.
func TestADeletedMountThatWasLeftUnparkedStillKeepsTheDomeOpen(t *testing.T) {
	t.Parallel()
	synctest.Test(t, func(t *testing.T) {
		w := bothReady(t)
		w.losesReservation()
		w.api.deleteNamed(kindCollection(observatory.MountKind), "east")
		time.Sleep(time.Minute)
		if got := w.siteLocks(); !strings.Contains(got, "park it by hand, and then remove the finalizer") {
			t.Errorf("LocksRelayed = %q, want it to say how to free the dome", got)
		}
		w.endIn("west-tonight", "west", time.Minute)
		w.phase("west-tonight", observatory.ReservationFailed, 30*time.Minute)

		// The person parks the mount by hand.
		time.Sleep(time.Minute)
		w.dropFinalizer(observatory.MountKind, "east")
		w.api.deleteNamed(kindCollection(observatory.MountKind), "east")
		w.gone(observatory.MountKind, "east", time.Minute)
		w.retry("west-tonight")
		w.phase("west-tonight", observatory.ReservationReleased, 30*time.Minute)
	})
}

// The mount stood under the dome when its driver stopped. A change of the
// objects around it moves nothing, so the dome stays open.
func TestAMountThatWasLeftUnparkedKeepsTheDomeWhereItLastRan(t *testing.T) {
	t.Parallel()
	telescopes, mounts := kindCollection(observatory.TelescopeKind), kindCollection(observatory.MountKind)
	for _, c := range []struct {
		name    string
		changes func(*world)
	}{
		{"the Telescope is deleted", func(w *world) { w.api.deleteNamed(telescopes, "east") }},
		{"the Telescope and the Mount are deleted", func(w *world) {
			w.api.deleteNamed(telescopes, "east")
			w.api.deleteNamed(mounts, "east")
		}},
		{"the Mount names another telescope", func(w *world) {
			w.amend(observatory.MountKind, "east", func(spec map[string]any) { spec["telescope"] = "shed" })
		}},
		{"the Telescope names another observatory", func(w *world) {
			w.amend(observatory.TelescopeKind, "east", func(spec map[string]any) { spec["observatory"] = "field" })
		}},
		{"the Telescope is deleted and the operator restarts", func(w *world) {
			w.api.deleteNamed(telescopes, "east")
			w.restart()
		}},
	} {
		t.Run(c.name, func(t *testing.T) {
			t.Parallel()
			synctest.Test(t, func(t *testing.T) {
				w := bothReady(t)
				w.losesReservation()
				c.changes(w)
				time.Sleep(time.Minute)
				if got := w.siteLocks(); !strings.Contains(got, "Mount east") || !strings.Contains(got, "remove the finalizer") {
					t.Errorf("LocksRelayed = %q, want it to name the mount and the way out", got)
				}
				w.endIn("west-tonight", "west", time.Minute)
				w.phase("west-tonight", observatory.ReservationFailed, time.Hour)
				if got := w.indi.parked(site, dome, domePark); !strings.Contains(got, "UNPARK") {
					t.Errorf("DOME_PARK = %q over a mount that was left unparked, want it unparked", got)
				}

				// The person parks the mount by hand.
				w.api.deleteNamed(mounts, "east")
				time.Sleep(time.Minute)
				w.dropFinalizer(observatory.MountKind, "east")
				w.api.deleteNamed(mounts, "east")
				w.gone(observatory.MountKind, "east", time.Minute)
				w.retry("west-tonight")
				w.phase("west-tonight", observatory.ReservationReleased, 30*time.Minute)
			})
		})
	}
}

// putBarn creates a second Observatory with the place of lab.
func (w *world) putBarn() {
	w.t.Helper()
	lab, _ := w.api.object(kindCollection(observatory.ObservatoryKind), "lab")
	barn := clone(lab)
	barn["metadata"] = map[string]any{"name": "barn"}
	delete(barn, "status")
	w.api.put(kindCollection(observatory.ObservatoryKind), barn)
}

func (w *world) lastObservatory() string {
	w.t.Helper()
	d, _ := decode[deviceObject](w.t, w.api, kindCollection(observatory.MountKind), "east")
	return string(d.Status.LastPark) + " at " + d.Status.LastObservatory
}

// A person edits the Telescope while its mount runs, and then the
// reservation goes away. The mount still stands where its driver started,
// also while its pod takes long to stop.
func TestAnEditDuringTheSessionDoesNotMoveTheMount(t *testing.T) {
	t.Parallel()
	for _, c := range []struct {
		name  string
		loses func(*world)
	}{
		{"the driver stops", func(w *world) { w.losesReservation() }},
		{"the driver's node is lost", func(w *world) {
			w.holdPod("east-mount")
			w.vanish("east-tonight")
			time.Sleep(time.Minute)
		}},
	} {
		t.Run(c.name, func(t *testing.T) {
			t.Parallel()
			synctest.Test(t, func(t *testing.T) {
				w := bothReady(t)
				w.putBarn()
				w.amend(observatory.TelescopeKind, "east", func(spec map[string]any) { spec["observatory"] = "barn" })
				time.Sleep(time.Minute)
				c.loses(w)
				w.settle()
				if got := w.lastObservatory(); got != "Unparked at lab" {
					t.Errorf("the mount's last report is %q, want Unparked at lab", got)
				}
				w.endIn("west-tonight", "west", time.Minute)
				w.phase("west-tonight", observatory.ReservationFailed, time.Hour)
				if got := w.indi.parked(site, dome, domePark); !strings.Contains(got, "UNPARK") {
					t.Errorf("DOME_PARK = %q over an unparked mount, want it unparked", got)
				}
			})
		})
	}
}

// A person carries the telescope to another observatory and reserves it
// there. The mount counts there from the start of its driver.
func TestAMountCountsWhereItsDriverStartsNext(t *testing.T) {
	t.Parallel()
	synctest.Test(t, func(t *testing.T) {
		w := bothReady(t)
		w.losesReservation()
		w.putBarn()
		w.amend(observatory.TelescopeKind, "east", func(spec map[string]any) { spec["observatory"] = "barn" })
		w.settle()
		if got := w.siteLocks(); !strings.Contains(got, "Mount east") {
			t.Errorf("LocksRelayed = %q before the driver starts at barn, want it to name the mount", got)
		}
		w.reserve("east-again", map[string]any{"telescope": "east", "holder": "desktop"})
		w.phase("east-again", observatory.ReservationReady, 10*time.Minute)
		w.settle()
		if got := w.lastObservatory(); got != "Unparked at barn" {
			t.Errorf("the mount's last report is %q, want Unparked at barn", got)
		}
		if got := w.siteLocks(); strings.Contains(got, "Mount east") {
			t.Errorf("LocksRelayed of lab = %q, want it without the mount", got)
		}
		w.endIn("west-tonight", "west", time.Minute)
		w.phase("west-tonight", observatory.ReservationReleased, time.Hour)
	})
}

// A person removes the Telescope with its finalizer, so it is gone while
// the mount's driver still runs.
func TestAMountOfADeletedTelescopeKeepsTheDomeOpen(t *testing.T) {
	t.Parallel()
	synctest.Test(t, func(t *testing.T) {
		w := bothReady(t)
		w.api.deleteNamed(kindCollection(observatory.TelescopeKind), "east")
		w.dropFinalizer(observatory.TelescopeKind, "east")
		w.api.deleteNamed(kindCollection(observatory.TelescopeKind), "east")
		w.losesReservation()
		if got := w.siteLocks(); !strings.Contains(got, "Mount east") {
			t.Errorf("LocksRelayed = %q, want Mount east in it", got)
		}
	})
}

// The mount can't park through any reservation of its telescope. The
// Observatory says so, and following its message frees the dome.
func TestTheWayOutOfAMountThatNoReservationCanPark(t *testing.T) {
	t.Parallel()
	for _, c := range []struct {
		name, holder string
		fails        func(*world)
	}{
		{"its pod is stuck on a lost node", "Reservation east-again holds Telescope east", func(w *world) {
			w.holdPod("east-mount")
			w.vanish("east-tonight")
			time.Sleep(time.Minute)
			w.reserve("east-again", map[string]any{"telescope": "east", "holder": "desktop"})
			w.phase("east-again", observatory.ReservationFailed, time.Hour)
		}},
		{"it moved to a telescope that is reserved", "Reservation west-tonight holds Telescope west", func(w *world) {
			w.losesReservation()
			w.amend(observatory.MountKind, "east", func(spec map[string]any) { spec["telescope"] = "west" })
			time.Sleep(time.Minute)
		}},
	} {
		t.Run(c.name, func(t *testing.T) {
			t.Parallel()
			synctest.Test(t, func(t *testing.T) {
				w := bothReady(t)
				c.fails(w)
				w.settle()
				if got := w.siteLocks(); !strings.Contains(got, c.holder+": if the mount's driver doesn't start, park the mount by hand, and then delete the Mount") {
					t.Errorf("LocksRelayed = %q, want it to name the way out", got)
				}
				w.api.deleteNamed(kindCollection(observatory.MountKind), "east")
				w.settle()
				w.dropFinalizer(observatory.MountKind, "east")
				w.api.deleteNamed(kindCollection(observatory.MountKind), "east")
				w.settle()
				w.weather("Alert")
				w.domeIs(5*time.Minute, "Ok PARK")
			})
		})
	}
}

// A person deletes the whole observatory at once. The dome still doesn't
// close on the mount that was left unparked, and everything goes once the
// person has parked it.
func TestDeletingEverythingDoesNotCloseTheDomeOnAMount(t *testing.T) {
	t.Parallel()
	synctest.Test(t, func(t *testing.T) {
		w := bothReady(t)
		w.losesReservation()
		w.api.deleteNamed(kindCollection(observatory.ReservationKind), "west-tonight")
		for _, kind := range observatory.Kinds {
			for _, name := range w.api.names(kindCollection(kind)) {
				if kind != observatory.ReservationKind {
					w.api.deleteNamed(kindCollection(kind), name)
				}
			}
		}
		w.phase("west-tonight", observatory.ReservationFailed, time.Hour)
		if got := w.indi.parked(site, dome, domePark); !strings.Contains(got, "UNPARK") {
			t.Errorf("DOME_PARK = %q over a mount that was left unparked, want it unparked", got)
		}
		w.dropFinalizer(observatory.MountKind, "east")
		w.api.deleteNamed(kindCollection(observatory.MountKind), "east")
		w.gone(observatory.MountKind, "east", time.Minute)
		time.Sleep(time.Minute)
		w.retry("west-tonight")
		time.Sleep(time.Hour)
		synctest.Wait()
		for _, kind := range observatory.Kinds {
			if left := w.api.names(kindCollection(kind)); len(left) > 0 {
				t.Errorf("%s %q still exist, want none", kind.Name, left)
			}
		}
	})
}

// The mount's driver stops during the park, so nobody knows where the
// mount is.
func TestAMountWhoseDriverStoppedDuringItsParkKeepsTheDomeOpen(t *testing.T) {
	t.Parallel()
	synctest.Test(t, func(t *testing.T) {
		w := bothReady(t)
		w.indi.move(scope, mountPark)
		w.indi.ask("east-telescope", scope, mountPark, "PARK=On", "UNPARK=Off")
		w.settle()
		w.losesReservation()
		if got := w.siteLocks(); !strings.Contains(got, "Mount east") {
			t.Errorf("LocksRelayed = %q, want Mount east in it", got)
		}
	})
}

// The telescope of the unparked mount is reserved again and waits for a
// person, so its new session has not connected the mount yet.
func TestAMountThatWasLeftUnparkedKeepsTheDomeOpenWhileItsNextSessionWaits(t *testing.T) {
	t.Parallel()
	synctest.Test(t, func(t *testing.T) {
		w := bothReady(t)
		w.losesReservation()
		w.amend(observatory.TelescopeKind, "east", func(spec map[string]any) {
			spec["requires"] = []any{map[string]any{"kind": "Telescope", "name": "east", "type": "SetUp"}}
		})
		w.reserve("east-later", map[string]any{"telescope": "east", "holder": "desktop"})
		time.Sleep(time.Minute)
		w.indi.ask("west-telescope", scope, mountPark, "PARK=On", "UNPARK=Off")
		time.Sleep(time.Minute)
		w.indi.ask(site, dome, domePark, "PARK=On", "UNPARK=Off")
		if got := w.indi.parked(site, dome, domePark); got != "Alert UNPARK" {
			t.Errorf("DOME_PARK = %q over a mount that was left unparked, want %q", got, "Alert UNPARK")
		}
	})
}

// The operator stopped after the mount parked and before it stored the
// end of the park's run. A person opens the dome after that, and the new
// operator closes it, because the mount reported that it was parked.
func TestAParkedMountFreesTheDomeAlthoughItsRunNeverEnded(t *testing.T) {
	t.Parallel()
	synctest.Test(t, func(t *testing.T) {
		w := readyWorld(t)
		w.holdPod("east-focuser")
		w.endIn("east-tonight", "east", time.Minute)
		w.until(20*time.Minute, "the telescope's drivers do not stop", func() bool {
			r, _ := w.reservation("east-tonight")
			return stepOf(r, observatory.StepStopDevices).State == observatory.StepRunning
		})
		w.settle()
		w.halt()
		w.unfinish(observatory.MountKind, "east", observatory.TriggerDeactivation)
		w.start()
		w.openDome()
		w.releasePod("east-focuser")
		w.phase("east-tonight", observatory.ReservationReleased, 30*time.Minute)
		if got := w.lastSent(site, dome, domePark); got != " PARK=On UNPARK=Off" {
			t.Errorf("the last change of the dome's park = %q, want PARK=On", got)
		}
	})
}

// unfinish sets a stored run and its actions back to Running.
func (w *world) unfinish(kind observatory.Kind, name, trigger string) {
	w.t.Helper()
	object, _ := w.api.object(kindCollection(kind), name)
	for _, p := range object["status"].(map[string]any)["procedures"].([]any) {
		run := p.(map[string]any)
		if run["trigger"] != trigger {
			continue
		}
		run["state"] = string(observatory.StepRunning)
		for _, a := range run["actions"].([]any) {
			a.(map[string]any)["state"] = string(observatory.StepRunning)
		}
	}
	w.api.mu.Lock()
	w.api.store(kindCollection(kind), name, object, "MODIFIED")
	w.api.mu.Unlock()
}
