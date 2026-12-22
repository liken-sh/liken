package main

// A move is sent once. What happens to one that stops short, or whose
// end nobody saw.

import (
	"fmt"
	"slices"
	"strings"
	"testing"
	"testing/synctest"
	"time"

	"github.com/liken-sh/liken/observatory-operator/indi/inditest"
	"github.com/liken-sh/liken/observatory-operator/observatory"
)

// stopHalfway ends a move in progress as a person's abort does.
func (w *world) stopHalfway(server, device, property string) {
	w.t.Helper()
	w.indi.halfway(device, property)
	w.indi.setState(server, device, property, "Alert")
}

// halfway turns every switch of a property Off, because a roof that
// stopped halfway is neither parked nor unparked.
func (w *indiWorld) halfway(device, property string) {
	w.mu.Lock()
	defer w.mu.Unlock()
	for _, s := range w.servers {
		for _, d := range s.drivers {
			if p := d.find(property); d.device == device && p != nil {
				for i := range p.Members {
					p.Members[i].Value = "Off"
				}
			}
		}
	}
}

// domeStopsInTheRain is a Ready reservation whose dome started to close
// for the rain and was stopped halfway.
func domeStopsInTheRain(t *testing.T) *world {
	t.Helper()
	w := readyWorld(t)
	w.indi.move(dome, domePark)
	w.weather("Alert")
	w.until(5*time.Minute, "the dome does not start to park", func() bool { return w.indi.parked(site, dome, domePark) == "Busy PARK" })
	w.stopHalfway(site, dome, domePark)
	w.settle()
	return w
}

func (w *world) moveStopped(kind observatory.Kind, name string) string {
	w.t.Helper()
	c := w.conditionOn(kind, name, observatory.ConditionMoveStopped)
	return strings.TrimSpace(string(c.Status) + " " + c.Reason)
}

func (w *world) wantMoveStopped(kind observatory.Kind, name, want string) {
	w.t.Helper()
	w.settle()
	if got := w.moveStopped(kind, name); got != want {
		w.t.Errorf("MoveStopped of %s %s = %q, want %q", kind.Name, name, got, want)
	}
}

// Somebody stops the dome halfway. Neither the trigger, nor the end of
// the reservation, nor a retry of the reservation, nor a new operator
// moves it again.
func TestADomeThatStoppedShortIsNeverMovedAgain(t *testing.T) {
	t.Parallel()
	synctest.Test(t, func(t *testing.T) {
		w := domeStopsInTheRain(t)
		w.wantMoveStopped(observatory.DomeKind, "lab", "True StoppedShort")
		parks := w.indi.count(site, dome+"."+domePark)

		w.endIn("east-tonight", "east", time.Minute)
		time.Sleep(time.Hour)
		w.wantFailed("east-tonight", observatory.StepDeactivation, "Dome lab", "MoveStopped")
		w.restart()
		w.settle()
		w.retry("east-tonight")
		time.Sleep(time.Hour)
		synctest.Wait()
		w.wantFailed("east-tonight", observatory.StepDeactivation, "Dome lab", "MoveStopped")
		if n := w.indi.count(site, dome+"."+domePark); n != parks {
			t.Errorf("the dome was sent %d moves after it stopped short, want none", n-parks)
		}
		w.wantMoveStopped(observatory.DomeKind, "lab", "True StoppedShort")

		w.indi.still(dome, domePark)
		w.annotateRetry(observatory.DomeKind, "lab")
		w.wantMoveStopped(observatory.DomeKind, "lab", "False Retried")
		w.retry("east-tonight")
		w.phase("east-tonight", observatory.ReservationReleased, 30*time.Minute)
	})
}

// still undoes move.
func (w *indiWorld) still(device, property string) {
	w.mu.Lock()
	defer w.mu.Unlock()
	delete(w.moving, device+"."+property)
}

// The condition says what happened and what clears it, and each change
// posts one Event.
func TestMoveStoppedSaysHowToClearIt(t *testing.T) {
	t.Parallel()
	synctest.Test(t, func(t *testing.T) {
		w := domeStopsInTheRain(t)
		time.Sleep(10 * time.Minute)
		w.settle()
		w.annotateRetry(observatory.DomeKind, "lab")
		w.settle()
		want := []string{
			"Warning StoppedShort: Dome lab stopped before it was parked. Look at the equipment first. " +
				"Then set the annotation observatory.liken.sh/retry=1 on Dome lab, or complete the move from another INDI client. " +
				"Until then, the operator does not move it x1",
			"Normal Retried: A person set the retry annotation on Dome lab x1",
		}
		if got := w.eventsWith(observatory.DomeKind, "lab", observatory.ReasonStoppedShort, observatory.ReasonRetried); !slices.Equal(got, want) {
			t.Errorf("the dome's Events =\n%s\nwant\n%s", strings.Join(got, "\n"), strings.Join(want, "\n"))
		}
	})
}

// A person moves the stopped dome from KStars. The stop ends when that
// move completes, and not before.
func TestAMoveThatAPersonCompletesEndsTheStop(t *testing.T) {
	t.Parallel()
	synctest.Test(t, func(t *testing.T) {
		w := domeStopsInTheRain(t)
		w.indi.ask(site, dome, domePark, "PARK=Off", "UNPARK=On")
		w.wantMoveStopped(observatory.DomeKind, "lab", "True StoppedShort")
		w.indi.setState(site, dome, domePark, "Ok")
		w.wantMoveStopped(observatory.DomeKind, "lab", "False MoveCompleted")
	})
}

// A driver that refuses a move never started it, so nothing stopped.
func TestARefusedMoveIsNotAStop(t *testing.T) {
	t.Parallel()
	synctest.Test(t, func(t *testing.T) {
		w := readyWorld(t)
		w.indi.refuse(scope, mountPark)
		w.endIn("east-tonight", "east", time.Minute)
		w.phase("east-tonight", observatory.ReservationFailed, 30*time.Minute)
		w.wantMoveStopped(observatory.MountKind, "east", "")
		if run := lastRun(t, w, observatory.MountKind, "east", observatory.TriggerDeactivation); run.Actions[0].Moved {
			t.Errorf("the refused park is %+v, want no moved", run.Actions[0])
		}
	})
}

// The operator stops after it sent a park and before the driver answers.
// Nobody knows whether the mount started to move, so the next operator
// does not send the park again.
func TestANewOperatorDoesNotSendAMoveAgain(t *testing.T) {
	t.Parallel()
	for _, c := range []struct {
		name string
		then func(*world)
		want string
	}{
		{"the driver never answered", func(*world) {}, "True StoppedShort"},
		{"the mount is on its way", func(w *world) {
			w.indi.setState("east-telescope", scope, mountPark, "Busy")
			w.indi.report(scope, mountPark, "PARK", "On")
			w.indi.report(scope, mountPark, "UNPARK", "Off")
			w.start()
			time.Sleep(time.Minute)
			w.indi.setState("east-telescope", scope, mountPark, "Ok")
		}, ""},
		{"the mount arrived", func(w *world) {
			w.indi.report(scope, mountPark, "PARK", "On")
			w.indi.report(scope, mountPark, "UNPARK", "Off")
		}, ""},
	} {
		t.Run(c.name, func(t *testing.T) {
			t.Parallel()
			synctest.Test(t, func(t *testing.T) {
				w := readyWorld(t)
				w.indi.hold(scope, mountPark)
				w.endIn("east-tonight", "east", time.Minute)
				w.until(20*time.Minute, "the park is not sent", func() bool { return strings.Contains(w.lastSent("east-telescope", scope, mountPark), "PARK=On") })
				w.halt()
				w.indi.release(scope, mountPark)
				parks := w.indi.count("east-telescope", scope+"."+mountPark)
				c.then(w)
				if w.stop == nil {
					w.start()
				}
				time.Sleep(20 * time.Minute)
				w.wantMoveStopped(observatory.MountKind, "east", c.want)
				if n := w.indi.count("east-telescope", scope+"."+mountPark); n != parks {
					t.Errorf("the park was sent %d times after the restart, want none", n-parks)
				}
			})
		})
	}
}

// lastSent returns the last change of a property that anybody sent.
func (w *world) lastSent(server, device, property string) string {
	last := ""
	for _, change := range w.indi.changes() {
		if strings.HasPrefix(change, server+" "+device+"."+property+" ") {
			last = " " + strings.TrimPrefix(change, server+" "+device+"."+property+" ")
		}
	}
	return last
}

// The connection to the server is lost during a park. The dome goes on,
// and so does the action.
func TestAMoveOutlastsItsConnection(t *testing.T) {
	t.Parallel()
	synctest.Test(t, func(t *testing.T) {
		w := readyWorld(t)
		w.indi.move(dome, domePark)
		w.endIn("east-tonight", "east", time.Minute)
		w.until(20*time.Minute, "the dome does not start to park", func() bool { return w.indi.parked(site, dome, domePark) == "Busy PARK" })
		w.indi.cut(site)
		time.Sleep(2 * time.Minute)
		w.indi.setState(site, dome, domePark, "Ok")
		w.phase("east-tonight", observatory.ReservationReleased, 30*time.Minute)
		w.settle()
		w.ranItsDeactivation(observatory.DomeKind, "lab")
	})
}

// The dome's driver restarts during a park, and comes back with the dome
// open.
func TestAMoveThatItsDriverLostIsAStop(t *testing.T) {
	t.Parallel()
	synctest.Test(t, func(t *testing.T) {
		w := readyWorld(t)
		w.indi.move(dome, domePark)
		w.endIn("east-tonight", "east", time.Minute)
		w.until(20*time.Minute, "the dome does not start to park", func() bool { return w.indi.parked(site, dome, domePark) == "Busy PARK" })
		w.settle()
		w.api.deleteNamed(podsCollection, "lab-dome")
		time.Sleep(time.Hour)
		w.wantMoveStopped(observatory.DomeKind, "lab", "True StoppedShort")
		w.wantFailed("east-tonight", observatory.StepDeactivation, "Dome lab")
	})
}

// The reservation ends while its mount unparks. The mount's park waits
// for the end of that move, because a change that arrives during a move
// stops it.
func TestADeactivationWaitsForTheMoveInProgress(t *testing.T) {
	t.Parallel()
	for _, c := range []struct {
		name, want string
		end        func(*world)
	}{
		{"the mount arrives", "", func(w *world) { w.indi.setState("east-telescope", scope, mountPark, "Ok") }},
		{"somebody stops the mount", "True StoppedShort", func(w *world) { w.stopHalfway("east-telescope", scope, mountPark) }},
	} {
		t.Run(c.name, func(t *testing.T) {
			t.Parallel()
			synctest.Test(t, func(t *testing.T) {
				w := startWorld(t)
				w.indi.preset(scope, mountPark, "PARK")
				w.indi.move(scope, mountPark)
				w.endIn("east-tonight", "east", 5*time.Minute)
				w.until(20*time.Minute, "the mount does not start to unpark", func() bool {
					return w.indi.parked("east-telescope", scope, mountPark) == "Busy UNPARK"
				})
				time.Sleep(8 * time.Minute)
				synctest.Wait()
				if got := w.indi.parked("east-telescope", scope, mountPark); got != "Busy UNPARK" {
					t.Errorf("TELESCOPE_PARK = %q during the mount's move, want %q", got, "Busy UNPARK")
				}
				w.indi.still(scope, mountPark)
				c.end(w)
				time.Sleep(20 * time.Minute)
				w.wantMoveStopped(observatory.MountKind, "east", c.want)
			})
		})
	}
}

// libindi reports the mount's coordinates Busy during a park and an
// unpark, as during a slew. An abort would stop the mount short, and the
// roof could not close, so StopWork lets both of them end.
func TestStopWorkLetsAParkOrAnUnparkEnd(t *testing.T) {
	t.Parallel()
	for _, c := range []struct {
		name, moving string
		begin        func(*testing.T) *world
	}{
		{"the mount parks", "Busy PARK", func(t *testing.T) *world {
			w := readyWorld(t)
			w.indi.move(scope, mountPark)
			w.weather("Alert")
			return w
		}},
		{"the mount unparks", "Busy UNPARK", func(t *testing.T) *world {
			w := startWorld(t)
			w.indi.preset(scope, mountPark, "PARK")
			w.indi.move(scope, mountPark)
			w.reserve("east-tonight", map[string]any{"telescope": "east", "holder": "desktop"})
			return w
		}},
	} {
		t.Run(c.name, func(t *testing.T) {
			t.Parallel()
			synctest.Test(t, func(t *testing.T) {
				w := c.begin(t)
				w.until(20*time.Minute, "the mount does not start to move", func() bool {
					return w.indi.parked("east-telescope", scope, mountPark) == c.moving
				})
				w.indi.setState("east-telescope", scope, "EQUATORIAL_EOD_COORD", "Busy")
				w.endIn("east-tonight", "east", time.Minute)
				time.Sleep(3 * time.Minute)
				w.indi.still(scope, mountPark)
				w.indi.setState("east-telescope", scope, "EQUATORIAL_EOD_COORD", "Idle")
				w.indi.setState("east-telescope", scope, mountPark, "Ok")
				w.phase("east-tonight", observatory.ReservationReleased, time.Hour)
				if n := w.indi.count("east-telescope", scope+".TELESCOPE_ABORT_MOTION"); n != 0 {
					t.Errorf("the mount was aborted %d times, want none", n)
				}
				if last := w.lastSent("east-telescope", scope, mountPark); !strings.Contains(last, "PARK=On") || strings.Contains(last, "UNPARK=On") {
					t.Errorf("the last change of the mount's park was %q, want a park", last)
				}
			})
		})
	}
}

// A person who watches only the reservation sees there that the dome can
// be open, and sees it in kubectl get. The columns of the dome show it
// too.
func TestAReservationReportsADeviceThatStoppedShort(t *testing.T) {
	t.Parallel()
	synctest.Test(t, func(t *testing.T) {
		w := domeStopsInTheRain(t)
		w.settle()
		c := w.conditionOn(observatory.ReservationKind, "east-tonight", observatory.ConditionMoveStopped)
		want := "Stopped before the end of a move: Dome lab. The MoveStopped condition of each device says what to do"
		if c.Status != observatory.ConditionTrue || c.Message != want {
			t.Errorf("the reservation's MoveStopped is %+v, want True with %q", c, want)
		}
		reservation, _ := w.api.object(kindCollection(observatory.ReservationKind), "east-tonight")
		lab, _ := w.api.object(kindCollection(observatory.DomeKind), "lab")
		for _, row := range []map[string]string{printerRow(t, "deploy/reservations-crd.yaml", reservation), printerRow(t, "deploy/domes-crd.yaml", lab)} {
			if row["Move Stopped"] != "True" {
				t.Errorf("the printer row is %v, want Move Stopped True", row)
			}
		}

		w.annotateRetry(observatory.DomeKind, "lab")
		w.settle()
		w.settle()
		if got := w.moveStopped(observatory.ReservationKind, "east-tonight"); got != "False NoneStopped" {
			t.Errorf("the reservation's MoveStopped = %q after the retry, want %q", got, "False NoneStopped")
		}
	})
}

// A mount that is still on its way at the action's timeout counts as
// stopped short, because nobody knows whether it will arrive. When it
// arrives after all, the condition clears.
func TestAMoveThatOutlastsItsTimeoutIsAStop(t *testing.T) {
	t.Parallel()
	synctest.Test(t, func(t *testing.T) {
		w := readyWorld(t)
		w.indi.move(scope, mountPark)
		w.endIn("east-tonight", "east", time.Minute)
		w.phase("east-tonight", observatory.ReservationFailed, 30*time.Minute)
		w.wantMoveStopped(observatory.MountKind, "east", "True StoppedShort")
		w.wantFailed("east-tonight", observatory.StepDeactivation, "Mount east did not report that it was parked in time")
		w.indi.setState("east-telescope", scope, mountPark, "Ok")
		w.wantMoveStopped(observatory.MountKind, "east", "False MoveCompleted")
	})
}

// A person stops a move while no operator runs. The new operator finds
// the device stopped on the way, and sends nothing.
func TestAMoveThatAPersonStoppedWhileNoOperatorRanIsNotSentAgain(t *testing.T) {
	t.Parallel()
	for _, c := range []struct {
		name, server, device, property string
		kind                           observatory.Kind
		object                         string
		before                         func(*world)
	}{
		{"a mount", "east-telescope", scope, mountPark, observatory.MountKind, "east", func(*world) {}},
		{"a dome", site, dome, domePark, observatory.DomeKind, "lab", func(*world) {}},
		{"a shutter", site, dome, "DOME_SHUTTER", observatory.DomeKind, "lab", func(w *world) {
			w.indi.ask(site, dome, "DOME_SHUTTER_PARK_POLICY", "SHUTTER_CLOSE_ON_PARK=Off", "SHUTTER_OPEN_ON_UNPARK=Off")
		}},
	} {
		t.Run(c.name, func(t *testing.T) {
			t.Parallel()
			synctest.Test(t, func(t *testing.T) {
				w := readyWorld(t)
				c.before(w)
				w.indi.move(c.device, c.property)
				w.endIn("east-tonight", "east", time.Minute)
				w.until(20*time.Minute, "the move does not start", func() bool { return w.indi.state(c.server, c.device, c.property) == "Busy" })
				w.settle()
				sent := w.indi.count(c.server, c.device+"."+c.property)
				w.halt()
				w.stopHalfway(c.server, c.device, c.property)
				w.start()
				time.Sleep(time.Hour)
				synctest.Wait()
				if n := w.indi.count(c.server, c.device+"."+c.property) - sent; n != 0 {
					t.Errorf("%s was sent %d times after a person stopped the move, want none", c.property, n)
				}
				if got := w.moveStopped(c.kind, c.object); !strings.HasPrefix(got, "True ") {
					t.Errorf("MoveStopped = %q, want it True", got)
				}
			})
		})
	}
}

// The dome reaches its park while no operator runs, and its shutter does
// not follow by itself. Nobody stopped the shutter, so the next operator
// closes it.
func TestTheShutterClosesAfterADomeThatParkedWhileNoOperatorRan(t *testing.T) {
	t.Parallel()
	synctest.Test(t, func(t *testing.T) {
		w := readyWorld(t)
		w.indi.ask(site, dome, "DOME_SHUTTER_PARK_POLICY", "SHUTTER_CLOSE_ON_PARK=Off", "SHUTTER_OPEN_ON_UNPARK=Off")
		w.indi.move(dome, domePark)
		w.weather("Alert")
		w.until(5*time.Minute, "the dome does not start to park", func() bool { return w.indi.parked(site, dome, domePark) == "Busy PARK" })
		w.settle()
		w.halt()
		w.indi.setState(site, dome, domePark, "Ok")
		w.start()
		w.until(5*time.Minute, "the shutter does not close", func() bool {
			return w.indi.parked(site, dome, "DOME_SHUTTER") == "Ok SHUTTER_CLOSE"
		})
		if got := w.moveStopped(observatory.DomeKind, "lab"); strings.HasPrefix(got, "True") {
			t.Errorf("MoveStopped = %q, and nobody stopped the dome", got)
		}
	})
}

// An operator can end right after it sent a move. The API server already
// has the record of the dome's own move then, and later of the shutter's.
func TestTheRecordOfAMoveIsStoredBeforeTheMoveIsSent(t *testing.T) {
	t.Parallel()
	synctest.Test(t, func(t *testing.T) {
		w := readyWorld(t)
		w.indi.ask(site, dome, "DOME_SHUTTER_PARK_POLICY", "SHUTTER_CLOSE_ON_PARK=Off", "SHUTTER_OPEN_ON_UNPARK=Off")
		var records []string
		w.indi.mu.Lock()
		w.indi.onSent = func(change string) {
			if strings.Contains(change, domePark) || strings.Contains(change, "DOME_SHUTTER ") {
				a := lastRun(t, w, observatory.DomeKind, "lab", "triggers[0]").Actions[0]
				records = append(records, fmt.Sprintf("%t %s %s", a.Moved, a.SentMove.Property, a.Summary))
			}
		}
		w.indi.mu.Unlock()
		w.weather("Alert")
		w.until(5*time.Minute, "the shutter does not close", func() bool {
			return w.indi.parked(site, dome, "DOME_SHUTTER") == "Ok SHUTTER_CLOSE"
		})
		w.indi.mu.Lock()
		defer w.indi.mu.Unlock()
		if want := []string{"true DOME_PARK Parking Dome lab", "true DOME_SHUTTER Closing the shutter of Dome lab"}; !slices.Equal(records, want) {
			t.Errorf("the stored records at the sends = %q, want %q", records, want)
		}
	})
}

// A record that doesn't name the shutter says that its opening was never
// sent, so the shutter's record is stored before the opening goes out.
func TestTheRecordNamesTheShutterBeforeItOpens(t *testing.T) {
	t.Parallel()
	synctest.Test(t, func(t *testing.T) {
		w := startWorld(t)
		w.indi.preset(dome, domePark, "UNPARK")
		w.indi.preset(dome, "DOME_SHUTTER", "SHUTTER_CLOSE")
		got := ""
		w.indi.mu.Lock()
		w.indi.onSent = func(change string) {
			if strings.Contains(change, "DOME_SHUTTER ") {
				a := lastRun(t, w, observatory.DomeKind, "lab", observatory.TriggerActivation).Actions[0]
				got = fmt.Sprintf("%t %s", a.Moved, a.SentMove.Property)
			}
		}
		w.indi.mu.Unlock()
		w.reserve("east-tonight", map[string]any{"telescope": "east", "holder": "desktop"})
		w.until(10*time.Minute, "the shutter does not open", func() bool {
			return w.indi.parked(site, dome, "DOME_SHUTTER") == "Ok SHUTTER_OPEN"
		})
		w.indi.mu.Lock()
		defer w.indi.mu.Unlock()
		if want := "true DOME_SHUTTER"; got != want {
			t.Errorf("the stored record at the opening = %q, want %q", got, want)
		}
	})
}

// The reservation ends while no operator runs, so nothing resumes the
// activation that opened the equipment. The Deactivation step sends the
// device no other move.
func TestAMoveOfARunThatDoesNotResumeIsNotSentAgain(t *testing.T) {
	t.Parallel()
	for _, c := range []struct {
		server, device, property string
		kind                     observatory.Kind
		object, dome             string
	}{
		{"east-telescope", scope, mountPark, observatory.MountKind, "east", "PARK"},
		{site, dome, domePark, observatory.DomeKind, "lab", "PARK"},
		// The park state of a dome that starts unparked does not change,
		// so the operator opens the shutter itself.
		{site, dome, "DOME_SHUTTER", observatory.DomeKind, "lab", "UNPARK"},
	} {
		t.Run(c.property, func(t *testing.T) {
			t.Parallel()
			synctest.Test(t, func(t *testing.T) {
				w := startWorld(t)
				w.indi.preset(scope, mountPark, "PARK")
				w.indi.preset(dome, domePark, c.dome)
				w.indi.preset(dome, "DOME_SHUTTER", "SHUTTER_CLOSE")
				w.indi.move(c.device, c.property)
				w.reserve("east-tonight", map[string]any{"telescope": "east", "holder": "desktop"})
				w.until(20*time.Minute, "the move does not start", func() bool { return w.indi.state(c.server, c.device, c.property) == "Busy" })
				w.settle()
				w.endIn("east-tonight", "east", time.Minute)
				w.halt()
				w.stopHalfway(c.server, c.device, c.property)
				time.Sleep(2 * time.Minute)
				sent := w.indi.count(c.server, c.device+"."+c.property)
				w.start()
				time.Sleep(time.Hour)
				synctest.Wait()
				if n := w.indi.count(c.server, c.device+"."+c.property) - sent; n != 0 {
					t.Errorf("%s was sent %d times after a person stopped it, want none", c.property, n)
				}
				if got := w.moveStopped(c.kind, c.object); !strings.HasPrefix(got, "True ") {
					t.Errorf("MoveStopped = %q, want it True", got)
				}
			})
		})
	}
}

// The roof reached the end of its move while no operator ran. It has no
// shutter that could have stopped.
func TestARollOffRoofThatArrivedWhileNoOperatorRanCloses(t *testing.T) {
	t.Parallel()
	synctest.Test(t, func(t *testing.T) {
		w := startWorld(t)
		w.indi.withhold(dome, "DOME_SHUTTER")
		w.indi.preset(scope, mountPark, "PARK")
		w.indi.preset(dome, domePark, "PARK")
		w.indi.move(dome, domePark)
		w.reserve("east-tonight", map[string]any{"telescope": "east", "holder": "desktop"})
		w.until(20*time.Minute, "the roof does not start to open", func() bool { return w.indi.state(site, dome, domePark) == "Busy" })
		w.settle()
		w.endIn("east-tonight", "east", time.Minute)
		w.halt()
		w.indi.still(dome, domePark)
		w.indi.setState(site, dome, domePark, "Ok")
		time.Sleep(2 * time.Minute)
		w.start()
		w.phase("east-tonight", observatory.ReservationReleased, time.Hour)
		if got := w.lastDomePark(); !strings.Contains(got, " PARK=On") {
			t.Errorf("the last change of the roof is %q, want a park", got)
		}
	})
}

// A new server counts the changes from the start again. The person's park
// still clears the stop.
func TestAPersonsParkOnANewServerClearsTheStop(t *testing.T) {
	t.Parallel()
	synctest.Test(t, func(t *testing.T) {
		w := domeStopsInTheRain(t)
		w.wantMoveStopped(observatory.DomeKind, "lab", "True StoppedShort")
		for range 500 {
			w.indi.setState(site, dome, "DOME_SHUTTER", "Ok")
		}
		w.settle()
		w.api.deleteNamed(podsCollection, "lab-observatory")
		w.wantConnected(site, dome, 10*time.Minute)
		w.wantMoveStopped(observatory.DomeKind, "lab", "True StoppedShort")
		w.indi.ask(site, dome, domePark, "PARK=On", "UNPARK=Off")
		w.wantMoveStopped(observatory.DomeKind, "lab", "True StoppedShort")
		w.indi.setState(site, dome, domePark, "Ok")
		w.wantMoveStopped(observatory.DomeKind, "lab", "False MoveCompleted")
	})
}

// connectsAgain plays a driver process that loses its hardware and
// connects to it again. libindi's updateProperties deletes the park
// property and defines it as the driver last had it. InitPark then sets it
// from the park file, which still says UNPARK after a park that stopped.
func (w *indiWorld) connectsAgain(server, device, property string) {
	w.mu.Lock()
	defer w.mu.Unlock()
	s := w.servers[server]
	for _, d := range s.drivers {
		if p := d.find(property); d.device == device && p != nil {
			s.broadcast(`<delProperty device="` + inditest.Escape(device) + `" name="` + property + `"/>`)
			s.broadcast(p.Def())
			p.Switch("UNPARK")
			p.State = "Ok"
			s.broadcast(p.Set())
		}
	}
}

// A person stopped the park of a mount or a dome, and then its driver lost
// the connection for a moment. The device has not moved since, so the
// operator still does not move it.
func TestAStopOutlastsANewConnectionOfTheDriver(t *testing.T) {
	t.Parallel()
	for _, c := range []struct {
		kind                           observatory.Kind
		name, server, device, property string
		// stop leaves the switches as libindi does after an Abort.
		stop func(w *world)
	}{
		{observatory.MountKind, "east", "east-telescope", scope, mountPark, func(w *world) { w.stopHalfway("east-telescope", scope, mountPark) }},
		{observatory.DomeKind, "lab", site, dome, domePark, func(w *world) { w.indi.reports(site, dome, domePark, "UNPARK", "Alert") }},
	} {
		t.Run(c.kind.Name, func(t *testing.T) {
			t.Parallel()
			synctest.Test(t, func(t *testing.T) {
				w := readyWorld(t)
				w.indi.move(c.device, c.property)
				w.weather("Alert")
				w.until(5*time.Minute, "the device does not start to park", func() bool {
					return w.indi.parked(c.server, c.device, c.property) == "Busy PARK"
				})
				c.stop(w)
				w.wantMoveStopped(c.kind, c.name, "True StoppedShort")
				parks := w.indi.count(c.server, c.device+"."+c.property)
				w.indi.connectsAgain(c.server, c.device, c.property)
				w.wantMoveStopped(c.kind, c.name, "True StoppedShort")
				w.endIn("east-tonight", "east", time.Minute)
				time.Sleep(time.Hour)
				synctest.Wait()
				if n := w.indi.count(c.server, c.device+"."+c.property) - parks; n != 0 {
					t.Errorf("the device was sent %d moves after a person stopped it, want none", n)
				}
			})
		})
	}
}

// A person deletes the dust cap, and its deactivation closes it. The
// reservation ends meanwhile, so the closing passes to the Deactivation
// step, and somebody stops the cap before that step begins.
func TestAMoveStoppedBetweenTwoRunsIsNotSentAgain(t *testing.T) {
	t.Parallel()
	synctest.Test(t, func(t *testing.T) {
		w := readyWorld(t)
		w.indi.move(dustCap, "CAP_PARK")
		w.indi.setState("east-telescope", camera, "CCD_EXPOSURE", "Busy")
		w.indi.hold(camera, "CCD_ABORT_EXPOSURE")
		before := w.indi.count("east-telescope", dustCap+".CAP_PARK")
		w.api.deleteNamed(kindCollection(observatory.DustCapKind), "east")
		w.until(time.Minute, "the dust cap does not close", func() bool { return w.indi.parked("east-telescope", dustCap, "CAP_PARK") == "Busy PARK" })
		w.endIn("east-tonight", "east", 10*time.Second)
		time.Sleep(20 * time.Second)
		w.stopHalfway("east-telescope", dustCap, "CAP_PARK")
		time.Sleep(time.Hour)
		synctest.Wait()
		if n := w.indi.count("east-telescope", dustCap+".CAP_PARK") - before; n != 1 {
			t.Errorf("CAP_PARK was sent %d times, want 1", n)
		}
	})
}

// pruneMoved removes `moved` from the runs in an object's status.
func pruneMoved(object map[string]any) {
	status, _ := object["status"].(map[string]any)
	runs, _ := status["procedures"].([]any)
	for _, run := range runs {
		actions, _ := run.(map[string]any)["actions"].([]any)
		for _, action := range actions {
			delete(action.(map[string]any), "moved")
		}
	}
}

// The API server goes away while the mount parks for the rain, so the
// dome's turn comes when nothing can be stored. The operator exits about
// 15 seconds after its last renewal of the Lease, so the dome has to be on
// its way before that.
func TestTheRoofClosesWhileTheAPIServerIsAway(t *testing.T) {
	t.Parallel()
	synctest.Test(t, func(t *testing.T) {
		w := readyWorld(t)
		w.indi.move(scope, mountPark)
		w.indi.move(dome, domePark)
		w.weather("Alert")
		w.until(5*time.Minute, "the mount does not start to park", func() bool {
			return w.indi.parked("east-telescope", scope, mountPark) == "Busy PARK"
		})
		w.settle()
		w.api.server.SetDown(true)
		w.indi.setState("east-telescope", scope, mountPark, "Ok")
		w.until(10*time.Second, "the dome does not start to park without the API server", func() bool {
			return w.indi.parked(site, dome, domePark) == "Busy PARK"
		})

		// The operator still stores `moved` when the API server is back.
		w.api.server.SetDown(false)
		w.until(2*time.Minute, "the record does not say that the dome moved", func() bool {
			run := lastRun(t, w, observatory.DomeKind, "lab", "triggers[0]")
			return len(run.Actions) == 1 && run.Actions[0].Moved
		})
	})
}

// The dome's park went out while the API server was away, so `moved` is
// stored late. A person stops the roof, and the operator ends before it can
// record that. The next operator knows from `moved` that the park was sent.
func TestAMoveThatWasStoredLateIsNotSentAgain(t *testing.T) {
	t.Parallel()
	synctest.Test(t, func(t *testing.T) {
		w := readyWorld(t)
		w.indi.move(scope, mountPark)
		w.indi.move(dome, domePark)
		w.weather("Alert")
		w.until(5*time.Minute, "the mount does not start to park", func() bool {
			return w.indi.parked("east-telescope", scope, mountPark) == "Busy PARK"
		})
		w.settle()
		w.api.server.SetDown(true)
		w.indi.setState("east-telescope", scope, mountPark, "Ok")
		w.until(10*time.Second, "the dome does not start to park", func() bool {
			return w.indi.parked(site, dome, domePark) == "Busy PARK"
		})
		w.api.server.SetDown(false)
		w.until(2*time.Minute, "the record does not say that the dome moved", func() bool {
			run := lastRun(t, w, observatory.DomeKind, "lab", "triggers[0]")
			return len(run.Actions) == 1 && run.Actions[0].Moved
		})
		w.halt()
		w.stopHalfway(site, dome, domePark)
		parks := w.indi.count(site, dome+"."+domePark)
		w.start()
		w.wantMoveStopped(observatory.DomeKind, "lab", "True StoppedShort")
		w.endIn("east-tonight", "east", time.Minute)
		time.Sleep(time.Hour)
		synctest.Wait()
		if n := w.indi.count(site, dome+"."+domePark) - parks; n != 0 {
			t.Errorf("the dome was sent %d moves after a person stopped it, want none", n)
		}
	})
}

// CRDs from before `moved` never store it.
func TestAMoveThatCannotBeStored(t *testing.T) {
	t.Parallel()
	for _, c := range []struct {
		name  string
		moves func(*world)
		first string
		want  string
	}{
		{"a close is sent all the same", func(w *world) { w.weather("Alert") }, "UNPARK", "Ok PARK"},
		{"an opening is not sent", func(w *world) {}, "PARK", "Ok PARK"},
	} {
		t.Run(c.name, func(t *testing.T) {
			t.Parallel()
			synctest.Test(t, func(t *testing.T) {
				w := startWorld(t)
				w.indi.preset(dome, domePark, c.first)
				w.indi.preset(scope, mountPark, "PARK")
				w.amend(observatory.MountKind, "east", func(spec map[string]any) { delete(spec, "activation") })
				if c.first == "UNPARK" {
					w.amend(observatory.DomeKind, "lab", func(spec map[string]any) { delete(spec, "activation") })
				}
				w.api.mu.Lock()
				w.api.prunesMoved = true
				w.api.mu.Unlock()
				w.reserve("east-tonight", map[string]any{"telescope": "east", "holder": "desktop"})
				time.Sleep(2 * time.Minute)
				c.moves(w)
				time.Sleep(30 * time.Minute)
				if got := w.indi.parked(site, dome, domePark); got != c.want {
					t.Errorf("DOME_PARK = %q, want %q", got, c.want)
				}
			})
		})
	}
}

// Only the move that stopped, once it ends well, says that a person has
// the dome in hand.
func TestWhatClearsAStop(t *testing.T) {
	t.Parallel()
	for _, c := range []struct {
		name, want string
		happens    func(*world)
	}{
		{"the dome's driver restarts and reports UNPARK", "True StoppedShort", func(w *world) {
			w.api.deleteNamed(podsCollection, "lab-dome")
			w.wantConnected(site, dome, 10*time.Minute)
		}},
		{"the shutter moves", "True StoppedShort", func(w *world) {
			w.indi.setState(site, dome, "DOME_SHUTTER", "Busy")
			time.Sleep(time.Second)
			w.indi.setState(site, dome, "DOME_SHUTTER", "Ok")
		}},
		{"a person parks the dome from KStars", "False MoveCompleted", func(w *world) {
			w.indi.ask(site, dome, domePark, "PARK=On", "UNPARK=Off")
		}},
		// The driver reads the end switch of the roof, and no motor ran.
		{"a person closes the dome by hand", "False MoveCompleted", func(w *world) {
			w.indi.reports(site, dome, domePark, "PARK", "Ok")
		}},
	} {
		t.Run(c.name, func(t *testing.T) {
			t.Parallel()
			synctest.Test(t, func(t *testing.T) {
				w := domeStopsInTheRain(t)
				w.indi.still(dome, domePark)
				w.wantMoveStopped(observatory.DomeKind, "lab", "True StoppedShort")
				parks := w.indi.count(site, dome+"."+domePark)
				c.happens(w)
				w.wantMoveStopped(observatory.DomeKind, "lab", c.want)
				if strings.HasPrefix(c.want, "False") {
					return
				}
				w.endIn("east-tonight", "east", time.Minute)
				time.Sleep(time.Hour)
				synctest.Wait()
				if n := w.indi.count(site, dome+"."+domePark) - parks; n != 0 {
					t.Errorf("the dome was asked to move %d times, want none before a person has looked", n)
				}
			})
		})
	}
}

// The shutter stopped, and not the dome's park. A new operator still
// knows that, so a move of the dome does not clear the stop.
func TestAStoppedShutterIsClearedByTheShutter(t *testing.T) {
	t.Parallel()
	synctest.Test(t, func(t *testing.T) {
		w := readyWorld(t)
		w.indi.ask(site, dome, "DOME_SHUTTER_PARK_POLICY", "SHUTTER_CLOSE_ON_PARK=Off", "SHUTTER_OPEN_ON_UNPARK=Off")
		w.indi.move(dome, "DOME_SHUTTER")
		w.weather("Alert")
		w.until(5*time.Minute, "the shutter does not start to close", func() bool { return w.indi.state(site, dome, "DOME_SHUTTER") == "Busy" })
		w.stopHalfway(site, dome, "DOME_SHUTTER")
		w.wantMoveStopped(observatory.DomeKind, "lab", "True ShutterStoppedShort")
		w.restart()
		w.settle()
		w.indi.setState(site, dome, domePark, "Busy")
		time.Sleep(time.Second)
		w.indi.setState(site, dome, domePark, "Ok")
		w.wantMoveStopped(observatory.DomeKind, "lab", "True ShutterStoppedShort")
		// libindi's ControlShutter reports Busy until the shutter arrives.
		w.indi.ask(site, dome, "DOME_SHUTTER", "SHUTTER_CLOSE=On", "SHUTTER_OPEN=Off")
		w.wantMoveStopped(observatory.DomeKind, "lab", "True ShutterStoppedShort")
		w.indi.setState(site, dome, "DOME_SHUTTER", "Ok")
		w.wantMoveStopped(observatory.DomeKind, "lab", "False MoveCompleted")
	})
}

// reports makes a driver report a switch property by itself.
func (w *indiWorld) reports(server, device, property, member, state string) {
	w.mu.Lock()
	defer w.mu.Unlock()
	s := w.servers[server]
	for _, d := range s.drivers {
		if p := d.find(property); d.device == device && p != nil {
			p.Switch(member)
			p.State = state
			s.broadcast(p.Set())
		}
	}
}
