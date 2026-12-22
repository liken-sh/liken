package main

// What the operator keeps when something restarts in the middle of a
// session: the marks in the session's record, and the outputs of a
// Switch.

import (
	"context"
	"errors"
	"testing"
	"testing/synctest"
	"time"

	"github.com/liken-sh/liken/observatory-operator/observatory"
)

// The status was written by an operator that marked no device as
// connected. The Connect step is Done, so every device connected then.
func TestARecordWithoutMarksCountsAsConnectedAfterItsStep(t *testing.T) {
	t.Parallel()
	synctest.Test(t, func(t *testing.T) {
		w := readyWorld(t)
		w.halt()
		w.unmark("east-tonight")
		w.indi.ask("east-telescope", scope, "CONNECTION", "CONNECT=Off", "DISCONNECT=On")
		w.start()
		w.wantConnected("east-telescope", scope, 3*time.Minute)
	})
}

// unmark removes the marks of the devices from a reservation's record.
func (w *world) unmark(name string) {
	w.t.Helper()
	collection := kindCollection(observatory.ReservationKind)
	object, _ := w.api.object(collection, name)
	session := object["status"].(map[string]any)["session"].(map[string]any)
	for _, part := range []string{"site", "devices"} {
		for _, d := range session[part].(map[string]any) {
			delete(d.(map[string]any), "connected")
			delete(d.(map[string]any), "served")
		}
	}
	w.api.mu.Lock()
	w.api.store(collection, name, object, "MODIFIED")
	w.api.mu.Unlock()
}

// The mount connected, the camera did not, and a person retries. The
// mount's driver never comes back, or it comes back without its hardware.
// The first try used the mount, so its park can't be skipped at the end.
func TestARetryRemembersTheDevicesThatConnectedBeforeIt(t *testing.T) {
	t.Parallel()
	for _, c := range []struct {
		name string
		dies func(*world)
	}{
		{"the driver does not connect", func(w *world) { w.indi.hold(scope, "CONNECTION") }},
		{"the driver no longer serves a mount", func(w *world) {
			for _, p := range observatory.Standards[observatory.MountKind].Detect {
				w.indi.withhold(scope, p)
			}
		}},
	} {
		t.Run(c.name, func(t *testing.T) {
			t.Parallel()
			synctest.Test(t, func(t *testing.T) {
				w := startWorld(t)
				w.indi.refuse(camera, "CONNECTION")
				w.reserve("east-tonight", map[string]any{"telescope": "east", "holder": "desktop"})
				w.phase("east-tonight", observatory.ReservationFailed, 30*time.Minute)
				c.dies(w)
				w.api.recreate("east-mount")
				time.Sleep(time.Minute)
				w.retry("east-tonight")
				time.Sleep(10 * time.Minute)
				w.phase("east-tonight", observatory.ReservationFailed, 30*time.Minute)
				w.endIn("east-tonight", "east", time.Minute)
				time.Sleep(time.Hour)
				w.wantFailed("east-tonight", observatory.StepDeactivation, "Mount east: state: Parked")
				if got := w.safeToPowerOff("east-tonight"); got != observatory.ConditionFalse {
					t.Errorf("SafeToPowerOff = %q, want False", got)
				}
			})
		})
	}
}

// A Switch's driver starts with its outputs off. The operator switches
// them on again, because the dome needs its power to close.
func TestASwitchThatRestartedPowersTheDomeAgain(t *testing.T) {
	t.Parallel()
	synctest.Test(t, func(t *testing.T) {
		w := poweredDome(t)
		w.api.recreate("lab-switch")
		w.until(5*time.Minute, "the dome's output stays off", func() bool {
			return w.indi.count(site, "Simulator IO.DIGITAL_OUTPUT_1") > 1 && w.indi.parked(site, "Simulator IO", "DIGITAL_OUTPUT_1") == "Ok ON"
		})
	})
}

// The loop that keeps devices connected can hold a snapshot from before
// the Disconnect step. A try that starts from it after the step
// disconnected the device leaves the device alone.
func TestATryFromBeforeTheDisconnectDoesNotConnectAgain(t *testing.T) {
	t.Parallel()
	synctest.Test(t, func(t *testing.T) {
		w := readyWorld(t)
		o := w.operator()
		before := o.snapshot()
		ref := serverRef{observatory.TelescopeKind, "east"}
		mount, _ := before.device(observatory.MountKind, "east")
		group := o.handlesOf(before, ref, []*device{mount})
		if err := group[0].disconnect(context.Background()); err != nil {
			t.Fatal(err)
		}
		if err := o.setUp(context.Background(), before, ref, group, group); !errors.Is(err, errReleased) {
			t.Errorf("setUp = %v, want %v", err, errReleased)
		}
		if group[0].connected() {
			t.Error("the mount is connected again, want it left as the step left it")
		}
	})
}

// A person deletes the unparked mount after the session failed, and
// retries. The retry leaves the mount out of its record and stops its
// driver, and the mount still keeps the dome open.
func TestARetryAfterTheMountWasDeletedKeepsTheDomeOpen(t *testing.T) {
	t.Parallel()
	synctest.Test(t, func(t *testing.T) {
		w := startWorld(t)
		w.indi.refuse(camera, "CONNECTION")
		w.reserve("east-tonight", map[string]any{"telescope": "east", "holder": "desktop"})
		w.phase("east-tonight", observatory.ReservationFailed, 30*time.Minute)
		w.indi.accept(camera, "CONNECTION")
		w.unparkInKStars()
		w.indi.refuse(scope, mountPark)
		w.api.deleteNamed(kindCollection(observatory.MountKind), "east")
		w.retry("east-tonight")
		w.until(20*time.Minute, "the mount's pod is still there", func() bool {
			_, exists := w.api.object(podsCollection, "east-mount")
			return !exists
		})
		w.settle()
		w.indi.ask(site, dome, domePark, "PARK=On", "UNPARK=Off")
		if got := w.indi.parked(site, dome, domePark); got != "Alert UNPARK" {
			t.Errorf("DOME_PARK = %q over a mount that was left unparked, want %q", got, "Alert UNPARK")
		}
	})
}
