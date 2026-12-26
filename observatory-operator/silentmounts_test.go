package main

// A mount whose driver reports no park state keeps the dome open only
// while it can be unparked (silentmounts.go). Each test states what the
// dome does in the rain, or when it is asked to park.

import (
	"net/http"
	"strings"
	"sync"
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

// parksWhileTheLocksWait deletes the Mount east, and returns once the mount
// has reported that it parked. The keeper of the locks reads that report too,
// but it waits to write to west's server, which reads nothing until the
// returned function runs. A write gives up after 10 seconds.
func (w *world) parksWhileTheLocksWait() (resume func()) {
	w.t.Helper()
	w.indi.move(scope, mountPark)
	w.api.deleteNamed(kindCollection(observatory.MountKind), "east")
	w.until(time.Minute, "the mount does not begin to park", func() bool {
		return w.indi.state("east-telescope", scope, mountPark) == "Busy"
	})
	stall := make(chan struct{})
	w.indi.mu.Lock()
	w.indi.stalls = map[string]chan struct{}{"west-telescope": stall}
	w.indi.mu.Unlock()
	// The server reads the relay of the first change and then stalls, so
	// the relay of the second one waits.
	for _, state := range []string{"Busy", "Ok"} {
		w.indi.reports(site, dome, domePark, "UNPARK", state)
		synctest.Wait()
	}
	w.indi.reports("east-telescope", scope, mountPark, "PARK", "Ok")
	synctest.Wait()
	return func() { close(stall) }
}

func (w *world) eastsDriverStops(limit time.Duration) {
	w.t.Helper()
	w.until(limit, "the mount's pod is still there", func() bool {
		_, exists := w.api.object(podsCollection, "east-mount")
		return !exists
	})
}

// The driver stops right after the park, and nothing can read the report
// after that.
func TestADeletedMountsParkIsReadBeforeItsDriverStops(t *testing.T) {
	t.Parallel()
	synctest.Test(t, func(t *testing.T) {
		w := bothReady(t)
		resume := w.parksWhileTheLocksWait()
		w.eastsDriverStops(8 * time.Second)
		resume()
		w.gone(observatory.MountKind, "east", time.Minute)
	})
}

// Another client unparks the deleted mount after its park and before its
// driver stops.
func TestADeletedMountThatIsUnparkedAgainKeepsTheDomeOpen(t *testing.T) {
	t.Parallel()
	const stops = 5 * time.Second
	for _, c := range []struct {
		name string
		wait func(w *world)
	}{
		{"before its park is stored", func(*world) {}},
		{"just before its driver stops", func(w *world) {
			w.until(3*time.Second, "the server still lists the mount's driver", func() bool {
				p, _ := decode[pod](w.t, w.api, podsCollection, "east-telescope")
				return !strings.Contains(p.Metadata.Annotations[annotationDrivers], "east-mount")
			})
			// The status writer also reads the reports, a second after a
			// change.
			time.Sleep(stops - 100*time.Millisecond)
		}},
	} {
		t.Run(c.name, func(t *testing.T) {
			t.Parallel()
			synctest.Test(t, func(t *testing.T) {
				w := bothReady(t)
				w.indi.slowShim(stops)
				resume := w.parksWhileTheLocksWait()
				c.wait(w)
				w.indi.reports("east-telescope", scope, mountPark, "UNPARK", "Ok")
				w.eastsDriverStops(8 * time.Second)
				resume()
				w.settle()
				if _, exists := w.api.object(kindCollection(observatory.MountKind), "east"); !exists {
					t.Error("the Mount east is gone, want it kept by its finalizer, because it was unparked when its driver stopped")
				}
			})
		})
	}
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

// The mount was parked once, and its driver now runs, is connected, and
// defines no TELESCOPE_PARK. So the mount can slew, and the operator can't
// see where it is. The old lastPark says nothing about it.
func TestAConnectedMountWithoutAParkStateKeepsTheDomeOpen(t *testing.T) {
	t.Parallel()
	nextSession := func(w *world) {
		w.endIn("east-tonight", "east", time.Minute)
		w.phase("east-tonight", observatory.ReservationReleased, 40*time.Minute)
		w.indi.withhold(scope, mountPark)
		w.reserve("east-tomorrow", map[string]any{"telescope": "east", "holder": "desktop"})
		time.Sleep(15 * time.Minute)
	}
	reconnects := func(w *world) {
		w.indi.ask("east-telescope", scope, mountPark, "PARK=On", "UNPARK=Off")
		w.settle()
		w.indi.withhold(scope, mountPark)
		w.api.recreate("east-mount")
		w.wantConnected("east-telescope", scope, 2*time.Minute)
	}
	for _, c := range []struct {
		name  string
		loses func(w *world)
	}{
		{"from the start of the next session", nextSession},
		{"in a session that doesn't unpark it", func(w *world) {
			w.amend(observatory.MountKind, "east", func(spec map[string]any) { delete(spec, "activation") })
			nextSession(w)
		}},
		{"after a reconnect in the session", reconnects},
		{"after a reconnect, and then its driver ends", func(w *world) {
			reconnects(w)
			w.settle()
			w.losesTheMount()
		}},
		{"after a reconnect, and then its driver and the operator end", func(w *world) {
			reconnects(w)
			w.settle()
			w.losesTheMount()
			w.restart()
		}},
	} {
		t.Run(c.name, func(t *testing.T) {
			t.Parallel()
			synctest.Test(t, func(t *testing.T) {
				w := readyWorld(t)
				c.loses(w)
				w.openDome()
				w.settle()
				w.weather("Alert")
				time.Sleep(25 * time.Minute)
				if got := w.indi.parked(site, dome, domePark); got == "Ok PARK" {
					t.Errorf("DOME_PARK = %q over a mount that can be anywhere, want the dome open", got)
				}
			})
		})
	}
}

// The status writer reads the park states at the start of a pass, and
// writes the mounts in the order of their names. So the record of west's
// unpark can reach the API server next to the lastPark from before it, here
// because the write of east takes long. The operator and the mount's
// driver can both end then, so the unpark waits until the API server
// doesn't say Parked any more.
func TestAnUnparkWaitsUntilLastParkIsStored(t *testing.T) {
	t.Parallel()
	synctest.Test(t, func(t *testing.T) {
		w := startWorld(t)
		w.indi.preset(scope, mountPark, "PARK")
		w.amend(observatory.MountKind, "west", func(spec map[string]any) {
			spec["activation"].([]any)[0].(map[string]any)["requires"] = []any{map[string]any{"kind": "Observatory", "name": "lab", "type": "SetUp"}}
		})
		w.reserve("east-tonight", map[string]any{"telescope": "east", "holder": "desktop"})
		w.phase("east-tonight", observatory.ReservationReady, 10*time.Minute)
		w.reserve("west-tonight", map[string]any{"telescope": "west", "holder": "desktop"})
		w.phase("west-tonight", observatory.ReservationActivating, 10*time.Minute)
		time.Sleep(time.Minute)
		w.settle()

		// The keeper of the locks records the unpark too. It relays to the
		// dome's server, which doesn't read until west's status is on its
		// way, so only the status writer is left.
		stall := make(chan struct{})
		stored := "no unpark"
		w.indi.mu.Lock()
		w.indi.stalls = map[string]chan struct{}{site: stall}
		w.indi.onSent = func(change string) {
			if strings.HasPrefix(change, "west-telescope "+scope+"."+mountPark+" ") && stored == "no unpark" {
				west, _ := decode[deviceObject](t, w.api, kindCollection(observatory.MountKind), "west")
				stored = string(west.Status.LastPark)
			}
		}
		w.indi.mu.Unlock()
		var once sync.Once
		w.api.onEachRequest(func(r *http.Request) {
			if r.Method != http.MethodPut {
				return
			}
			if strings.HasSuffix(r.URL.Path, "/mounts/east/status") {
				time.Sleep(3 * time.Second)
			}
			if strings.HasSuffix(r.URL.Path, "/mounts/west/status") {
				once.Do(func() { close(stall) })
			}
		})
		// Each change of east starts a write.
		w.indi.ask("east-telescope", scope, mountPark, "PARK=On", "UNPARK=Off")
		time.Sleep(100 * time.Millisecond)
		w.indi.ask("east-telescope", scope, mountPark, "PARK=Off", "UNPARK=On")
		time.Sleep(100 * time.Millisecond)
		w.indi.ask("east-telescope", scope, mountPark, "PARK=On", "UNPARK=Off")
		time.Sleep(2 * time.Second)
		w.setUp(observatory.ObservatoryKind, "lab", true, time.Time{})
		time.Sleep(time.Minute)
		synctest.Wait()
		if stored != string(observatory.StateUnparked) {
			t.Errorf("status.lastPark is %q when the mount gets its unpark, want Unparked", stored)
		}
	})
}
