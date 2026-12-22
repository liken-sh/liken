package main

import (
	"slices"
	"testing"
	"testing/synctest"
	"time"

	"github.com/liken-sh/liken/observatory-operator/observatory"
)

const (
	camera = "CCD Simulator"
)

// wantConnected waits until an INDI device is connected.
func (w *world) wantConnected(server, device string, within time.Duration) {
	w.t.Helper()
	w.until(within, device+" is not connected on "+server, func() bool { return slices.Contains(w.indi.connected(server), device) })
}

// A driver that starts can lose the CONNECT that arrives too early. The
// dome gets its policies too, because without MOUNT_POLICY it would
// close over a mount that is not parked.
func TestADriverThatMissesAConnectIsAskedAgain(t *testing.T) {
	t.Parallel()
	synctest.Test(t, func(t *testing.T) {
		w := readyWorld(t)
		w.indi.hold(dome, "CONNECTION")
		w.api.deleteNamed(podsCollection, "lab-dome")
		time.Sleep(20 * time.Second)
		w.indi.release(dome, "CONNECTION")
		w.wantConnected(site, dome, 2*time.Minute)
		w.settle()
		if got, want := w.indi.parked(site, dome, "MOUNT_POLICY"), "Ok MOUNT_LOCKS"; got != want {
			t.Errorf("MOUNT_POLICY = %q, want %q", got, want)
		}
	})
}

// A driver whose hardware stays away is asked with a wait that grows to
// two minutes, not on every change.
func TestADriverThatNeverConnectsIsAskedLessOften(t *testing.T) {
	t.Parallel()
	synctest.Test(t, func(t *testing.T) {
		w := readyWorld(t)
		w.indi.refuse(dome, "CONNECTION")
		before := w.indi.count(site, dome+".CONNECTION")
		w.api.deleteNamed(podsCollection, "lab-dome")
		time.Sleep(time.Hour)
		synctest.Wait()
		// One hour has 30 waits of two minutes, and the first waits are
		// shorter.
		if asked := w.indi.count(site, dome+".CONNECTION") - before; asked < 28 || asked > 36 {
			t.Errorf("CONNECTION was sent %d times in an hour, want about 32", asked)
		}
	})
}

// A camera that does not answer holds up neither the mount on the same
// server nor the dome.
func TestAStuckDeviceHoldsUpNoOther(t *testing.T) {
	t.Parallel()
	synctest.Test(t, func(t *testing.T) {
		w := readyWorld(t)
		w.indi.hold(camera, "CONNECTION")
		w.api.deleteNamed(podsCollection, "east-telescope")
		w.wantConnected("east-telescope", scope, 20*time.Second)
	})
}

// The connections are kept in every phase that comes before the step
// that disconnects the devices.
func TestADisconnectedDeviceIsConnectedAgainInEveryPhase(t *testing.T) {
	t.Parallel()
	cases := []struct {
		name  string
		reach func(w *world)
	}{
		{"while activation waits for a person", func(w *world) {
			w.amend(observatory.TelescopeKind, "east", func(spec map[string]any) { spec["requires"] = []any{map[string]any{"type": "SetUp"}} })
			w.reserve("east-tonight", map[string]any{"telescope": "east", "holder": "desktop"})
			w.until(10*time.Minute, "activation does not wait", func() bool {
				r, _ := w.reservation("east-tonight")
				return stepOf(r, observatory.StepRequires).State == observatory.StepRunning
			})
		}},
		{"after a failed activation", func(w *world) {
			w.api.holdPending("east-guider")
			w.reserve("east-tonight", map[string]any{"telescope": "east", "holder": "desktop"})
			w.phase("east-tonight", observatory.ReservationFailed, 20*time.Minute)
		}},
		{"after a failed deactivation", func(w *world) {
			w.reserve("east-tonight", map[string]any{"telescope": "east", "holder": "desktop"})
			w.phase("east-tonight", observatory.ReservationReady, 10*time.Minute)
			w.indi.refuse("Dust Cover Simulator", "CAP_PARK")
			w.endIn("east-tonight", "east", time.Minute)
			w.phase("east-tonight", observatory.ReservationFailed, 30*time.Minute)
		}},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			t.Parallel()
			synctest.Test(t, func(t *testing.T) {
				w := startWorld(t)
				c.reach(w)
				w.indi.ask(site, dome, "CONNECTION", "CONNECT=Off", "DISCONNECT=On")
				w.settle()
				w.wantConnected(site, dome, time.Minute)
			})
		})
	}
}

// The dome's driver restarts, and the mount policy cannot be written
// yet. Rain then must not send the dome its park: without the policy the
// dome closes whatever the mount does.
func TestADomeWithoutItsPolicyDoesNotMove(t *testing.T) {
	t.Parallel()
	synctest.Test(t, func(t *testing.T) {
		w := readyWorld(t)
		w.indi.hold(dome, "MOUNT_POLICY")
		w.api.deleteNamed(podsCollection, "lab-dome")
		w.wantConnected(site, dome, time.Minute)
		w.weather("Alert")
		time.Sleep(time.Minute)
		synctest.Wait()
		if n := w.indi.count(site, dome+"."+domePark); n != 0 {
			t.Errorf("DOME_PARK was sent %d times, want none yet", n)
		}
		w.indi.release(dome, "MOUNT_POLICY")
		w.wantParked(site, dome, domePark)
	})
}

// A restarted operator finds the devices connected and leaves the
// settings that the holder changed.
func TestANewOperatorLeavesTheHoldersSettings(t *testing.T) {
	t.Parallel()
	synctest.Test(t, func(t *testing.T) {
		w := readyWorld(t)
		gains := w.indi.count("east-telescope", camera+".CCD_GAIN")
		w.restart()
		time.Sleep(10 * time.Minute)
		synctest.Wait()
		if n := w.indi.count("east-telescope", camera+".CCD_GAIN"); n != gains {
			t.Errorf("the new operator wrote CCD_GAIN %d times, want none", n-gains)
		}
	})
}

// An operator that stops between the DISCONNECT of the devices and the
// end of the step does not connect them again when it returns.
func TestANewOperatorLeavesReleasedDevicesDisconnected(t *testing.T) {
	t.Parallel()
	synctest.Test(t, func(t *testing.T) {
		w := readyWorld(t)
		w.indi.hold(scope, "CONNECTION")
		w.endIn("east-tonight", "east", time.Minute)
		w.until(10*time.Minute, "the mount is not asked to disconnect", func() bool {
			r, _ := w.reservation("east-tonight")
			step := findStep(r.Status.Steps, observatory.StepDisconnect)
			return step != nil && step.State == observatory.StepRunning && !slices.Contains(w.indi.connected("east-telescope"), camera)
		})
		connects := w.indi.count("east-telescope", camera+".CONNECTION")
		w.restart()
		time.Sleep(time.Minute)
		synctest.Wait()
		if n := w.indi.count("east-telescope", camera+".CONNECTION"); n != connects {
			t.Errorf("the new operator sent the camera %d CONNECTION changes, want none", n-connects)
		}
	})
}

// A mount whose driver answers too late for one DOME_POLICY write gets
// the policy later, although nothing else changes.
func TestADomePolicyThatTimedOutIsWrittenAgain(t *testing.T) {
	t.Parallel()
	synctest.Test(t, func(t *testing.T) {
		w := readyWorld(t)
		w.indi.hold(scope, "DOME_POLICY")
		w.api.deleteNamed(kindCollection(observatory.DomeKind), "lab")
		w.until(20*time.Minute, "the policy is not written", func() bool { return w.indi.count("east-telescope", scope+".DOME_POLICY") > 1 })
		time.Sleep(policyWait + time.Second)
		w.indi.release(scope, "DOME_POLICY")
		time.Sleep(time.Minute)
		synctest.Wait()
		if got, want := w.indi.parked("east-telescope", scope, "DOME_POLICY"), "Ok DOME_IGNORED"; got != want {
			t.Errorf("DOME_POLICY = %q, want %q", got, want)
		}
	})
}

func TestADomePolicyThatTheMountRefusedIsWrittenOnce(t *testing.T) {
	t.Parallel()
	synctest.Test(t, func(t *testing.T) {
		w := readyWorld(t)
		before := w.indi.count("east-telescope", scope+".DOME_POLICY")
		w.indi.refuse(scope, "DOME_POLICY")
		w.api.deleteNamed(kindCollection(observatory.DomeKind), "lab")
		time.Sleep(time.Hour)
		synctest.Wait()
		if n := w.indi.count("east-telescope", scope+".DOME_POLICY") - before; n != 1 {
			t.Errorf("DOME_POLICY was written %d times, want once", n)
		}
	})
}

// A dome's driver restarts and defines its properties in pieces. The
// operator writes MOUNT_POLICY when it appears, and until then nothing
// treats the dome as set up. The fake dome obeys MOUNT_LOCKS as libindi's
// does, so a park over the unparked mount shows a missing policy.
func TestADomeThatDefinesItsPropertiesLateGetsItsPolicy(t *testing.T) {
	t.Parallel()
	for _, c := range []struct {
		name  string
		late  []string
		after time.Duration
	}{
		{"the whole interface", append([]string{"MOUNT_POLICY", domePark}, observatory.Standards[observatory.DomeKind].Detect...), 5 * time.Second},
		{"the policy", []string{"MOUNT_POLICY"}, 10 * time.Minute},
	} {
		t.Run(c.name, func(t *testing.T) {
			t.Parallel()
			synctest.Test(t, func(t *testing.T) {
				w := readyWorld(t)
				for _, p := range c.late {
					w.indi.withhold(dome, p)
				}
				w.api.deleteNamed(podsCollection, "lab-dome")
				w.wantConnected(site, dome, time.Minute)
				time.Sleep(c.after)
				for _, p := range c.late {
					w.indi.reveal(dome, p)
				}
				time.Sleep(3 * time.Minute)
				w.indi.ask(site, dome, domePark, "PARK=On", "UNPARK=Off")
				if got := w.indi.parked(site, dome, domePark); got != "Alert UNPARK" {
					t.Errorf("DOME_PARK is %q after a park over an unparked mount, want it refused", got)
				}
			})
		})
	}
}

// Another client, or a driver that restarted while the operator was
// down, leaves the dome connected without its lock.
func TestAConnectedDomeGetsItsPolicyBack(t *testing.T) {
	t.Parallel()
	for _, c := range []struct {
		name string
		lose func(*world)
	}{
		{"another client changed it", func(w *world) { w.indi.ask(site, dome, "MOUNT_POLICY", "MOUNT_LOCKS=Off", "MOUNT_IGNORED=On") }},
		{"the driver restarted while the operator was down", func(w *world) {
			w.halt()
			w.api.recreate("lab-dome")
			time.Sleep(time.Minute)
			w.indi.ask(site, dome, "CONNECTION", "CONNECT=On", "DISCONNECT=Off")
			w.start()
		}},
	} {
		t.Run(c.name, func(t *testing.T) {
			t.Parallel()
			synctest.Test(t, func(t *testing.T) {
				w := readyWorld(t)
				c.lose(w)
				if got := w.indi.parked(site, dome, "MOUNT_POLICY"); got != "Ok MOUNT_IGNORED" && got != "Idle MOUNT_IGNORED" {
					t.Fatalf("MOUNT_POLICY is %q, want the dome without its lock", got)
				}
				w.until(3*time.Minute, "the dome does not lock its mounts", func() bool { return w.indi.parked(site, dome, "MOUNT_POLICY") == "Ok MOUNT_LOCKS" })
			})
		})
	}
}

// The dome's driver restarted while the operator was down, and defines
// its interface late. The dome's park waits for it, and does not fail
// while the driver still starts.
func TestAParkWaitsForADomeThatDefinesItsInterfaceLate(t *testing.T) {
	t.Parallel()
	synctest.Test(t, func(t *testing.T) {
		w := readyWorld(t)
		late := append([]string{"MOUNT_POLICY", domePark}, observatory.Standards[observatory.DomeKind].Detect...)
		for _, p := range late {
			w.indi.withhold(dome, p)
		}
		w.halt()
		w.api.recreate("lab-dome")
		time.Sleep(time.Minute)
		w.indi.ask(site, dome, "CONNECTION", "CONNECT=On", "DISCONNECT=Off")
		w.start()
		w.endIn("east-tonight", "east", 10*time.Second)
		time.Sleep(8 * time.Minute)
		for _, p := range late {
			w.indi.reveal(dome, p)
		}
		w.phase("east-tonight", observatory.ReservationReleased, 10*time.Minute)
	})
}
