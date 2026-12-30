package main

// Tests of the runner while sky, the sidecar that computes where a target
// is, gives no answer. The mount must not move, a frame that is exposing
// must go on, and the night must continue once sky answers.

import (
	"errors"
	"slices"
	"strings"
	"sync/atomic"
	"testing"
	"testing/synctest"
	"time"

	"github.com/liken-sh/liken/astrophotography-operator/astrophotography"
	sky "github.com/liken-sh/liken/celestial/sky/client"
	"github.com/liken-sh/liken/kubernetes/events"
	"github.com/liken-sh/liken/observatory-operator/observatory"
)

func waitsForSkyWarnings(w *runnerWorld, name string) int {
	return len(slices.DeleteFunc(w.runnerEvents("Target", name), func(e events.Event) bool {
		return e.Type != "Warning" || e.Reason != astrophotography.ReasonSkyNoAnswer
	}))
}

func prioritized(t *astrophotography.Target, priority int32) *astrophotography.Target {
	t.Spec.Priority = priority
	return t
}

// The operator starts while sky is absent. Every target says so once, and
// the mount stays parked. When sky answers, the first target is imaged, and
// the others say what they wait for now.
func TestNoTargetIsClaimedWithoutSky(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		w := newWorld(t)
		w.sky.SetDown(true)
		w.put(targetsPath, prioritized(at("southern", 0, -60, lights(1)), 3))
		w.put(targetsPath, prioritized(target("m42", astrophotography.Sequence{Filter: "Luminance", Exposure: "10m", Count: 3}), 2))
		w.put(targetsPath, prioritized(target("m43", lights(1)), 1))
		w.put(reservationsPath, reservationIn(observatory.ReservationReady))
		w.playCamera(t, saves)
		w.start(t)
		time.Sleep(time.Hour)
		synctest.Wait()
		for _, name := range []string{"southern", "m42", "m43"} {
			if got, message := w.imaging(t, name), w.imagingMessage(t, name); got != "False SkyNoAnswer" || !strings.Contains(message, "asks again every 30s: ") || !strings.Contains(message, "connection refused") {
				t.Errorf("Imaging of %s is %q: %q, want False SkyNoAnswer with the error", name, got, message)
			}
			if got := waitsForSkyWarnings(w, name); got != 1 {
				t.Errorf("%s has %d Warnings about sky, want 1", name, got)
			}
		}
		if changes := w.indi.Changes(); slices.ContainsFunc(changes, func(c string) bool { return strings.HasPrefix(c, mountINDI) && !strings.Contains(c, "CONNECTION") }) {
			t.Errorf("the mount received changes, want none: %q", changes)
		}

		w.sky.SetDown(false)
		waitUntil(t, w.inFlight(t, "m42"))
		if got := []string{w.imaging(t, "southern"), w.imaging(t, "m42"), w.imaging(t, "m43")}; !slices.Equal(got, []string{"False BelowHorizon", "True Exposing", "False Waiting"}) {
			t.Errorf("Imaging is %q, want the first below the horizon, the second exposing, and the third waiting", got)
		}
	})
}

// sky goes away while the first frame exposes. All the frames of the
// target are taken, because the runner knows when it sets. The next target
// waits for sky, also after an operator restart.
func TestAClaimedTargetIsImagedToItsEndWithoutSky(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		w := newWorld(t)
		w.put(targetsPath, prioritized(target("m42", lights(5)), 1))
		w.put(targetsPath, target("m43", lights(1)))
		w.put(reservationsPath, reservationIn(observatory.ReservationReady))
		w.playCamera(t, saves)
		w.start(t)
		waitUntil(t, w.inFlight(t, "m42"))
		w.sky.SetDown(true)
		waitUntil(t, func() bool { return w.imaging(t, "m43") == "False SkyNoAnswer" })
		if got, frames := w.imaging(t, "m42"), len(w.worker.outboxFrames()); got != "False SequencesDone" || frames != 5 {
			t.Errorf("Imaging of m42 is %q after %d frames, want False SequencesDone after 5", got, frames)
		}
		w.stop()
		w.start(t)
		time.Sleep(10 * time.Minute)
		synctest.Wait()
		if got, slews := w.imaging(t, "m43"), w.slews(); got != "False SkyNoAnswer" || slews != 1 || waitsForSkyWarnings(w, "m43") != 1 {
			t.Errorf("Imaging of m43 is %q after %d slews and %d Warnings, want False SkyNoAnswer after 1 and 1", got, slews, waitsForSkyWarnings(w, "m43"))
		}
		w.sky.SetDown(false)
		waitUntil(t, func() bool { return w.imaging(t, "m43") == "False SequencesDone" })
	})
}

// An operator that restarts during a frame while sky is away counts that
// frame, and slews nowhere for the next one.
func TestARestartDuringAFrameWithoutSkyCountsTheFrame(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		w := newWorld(t)
		w.put(targetsPath, target("m42", lights(2)))
		w.put(reservationsPath, reservationIn(observatory.ReservationReady))
		w.playCamera(t, saves)
		w.start(t)
		waitUntil(t, w.inFlight(t, "m42"))
		w.stop()
		w.sky.SetDown(true)
		w.start(t)
		waitUntil(t, func() bool { return w.imaging(t, "m42") == "False SkyNoAnswer" })
		if got := pendingOf(w.targetNow(t, "m42").Status); !slices.Equal(got, []int32{1}) || w.slews() != 1 {
			t.Errorf("pending %v after %d slews, want [1] after 1", got, w.slews())
		}
	})
}

// A sidecar that restarts within a few seconds changes nothing that a
// person sees.
func TestAShortRestartOfSkyIsNotReported(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		w := newWorld(t)
		w.sky.SetDown(true)
		w.put(targetsPath, target("m42", lights(1)))
		w.put(reservationsPath, reservationIn(observatory.ReservationReady))
		w.playCamera(t, saves)
		w.start(t)
		time.Sleep(5 * time.Second)
		w.sky.SetDown(false)
		waitUntil(t, func() bool { return w.imaging(t, "m42") == "False SequencesDone" })
		if got := waitsForSkyWarnings(w, "m42"); got != 0 {
			t.Errorf("m42 has %d Warnings about sky, want none", got)
		}
	})
}

// sky answers when the target rises and then fails before the slew, or
// between two rounds of centering. Neither is a failure of the target.
func TestSkyThatFailsDuringTheAimReleasesTheTarget(t *testing.T) {
	cases := []struct {
		name   string
		answer int32
		slews  int
	}{
		{"before the slew", 0, 0},
		{"between the solve and the sync", 1, 1},
		{"for the target of the second slew", 2, 1},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				w := centeringWorld(t, centeringOn("lab"), northOf(m42Position(), 1200), northOf(m42Position(), 10))
				var asked atomic.Int32
				w.sky.OnPosition(func(q sky.PositionQuestion) (sky.PositionAnswer, error) {
					if asked.Add(1) > c.answer {
						return sky.PositionAnswer{}, errors.New("the scripted failure")
					}
					return sky.PositionAnswer{Place: placeAt(q.Position, q.Site, q.Time)}, nil
				})
				w.put(reservationsPath, reservationIn(observatory.ReservationReady))
				waitUntil(t, func() bool { return w.imaging(t, "m42") == "False SkyNoAnswer" })
				if status := w.targetNow(t, "m42").Status; status.Failed != nil || status.Reservation != "" || w.slews() != c.slews {
					t.Errorf("status.failed is %+v and the reservation is %q after %d slews, want neither after %d", status.Failed, status.Reservation, w.slews(), c.slews)
				}
				w.sky.OnPosition(func(q sky.PositionQuestion) (sky.PositionAnswer, error) {
					return sky.PositionAnswer{Place: placeAt(q.Position, q.Site, q.Time)}, nil
				})
				waitUntil(t, func() bool { return w.imaging(t, "m42") == "False SequencesDone" })
			})
		})
	}
}

// One question asks about every target of a choice, and the frames of the
// claimed target ask nothing more. The second question is the choice after
// m42 is done.
func TestOneQuestionCoversEveryTarget(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		w := newWorld(t)
		var sizes []int
		fake := startSky(t)
		w.sky.OnRise(func(q sky.RiseQuestion) (sky.RiseAnswer, error) {
			sizes = append(sizes, len(q.Positions))
			return fake.Client().Rise(t.Context(), q)
		})
		w.put(targetsPath, prioritized(target("m42", lights(20)), 1))
		w.put(targetsPath, at("southern", 0, -60, lights(1)))
		w.put(targetsPath, at("northern", 0, 60, lights(1)))
		w.put(reservationsPath, reservationIn(observatory.ReservationReady))
		w.playCamera(t, saves)
		w.start(t)
		waitUntil(t, func() bool { return w.imaging(t, "m42") == "False SequencesDone" })
		// A pass that meets a conflict asks the same question again.
		if !slices.Equal(slices.Compact(sizes), []int{3, 2}) {
			t.Errorf("the rise questions had %v targets, want one question with 3 and one with 2", sizes)
		}
	})
}

// An edit of the Horizon counts at the next frame, although the runner
// knows when the target sets against the old one.
func TestAnEditedHorizonReleasesTheTarget(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		w := newWorld(t)
		w.setHorizon("yard", "0 5\n360 5")
		w.put(targetsPath, target("m42", lights(100)))
		w.put(reservationsPath, reservationIn(observatory.ReservationReady))
		w.playCamera(t, saves)
		w.start(t)
		waitUntil(t, w.inFlight(t, "m42"))
		w.setHorizon("yard", "0 40\n360 40")
		waitUntil(t, func() bool { return w.imaging(t, "m42") == "False BelowHorizon" })
	})
}

// A target that passes behind a tree during the frame waits until it is
// past the tree. onTheEquatorAt(-30) moves from 125° azimuth to the south.
func TestAFrameThatATreeWouldCrossWaits(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		w := newWorld(t)
		w.setHorizon("yard", "0 0\n150 0\n150 80\n155 80\n155 0\n360 0")
		w.put(targetsPath, onTheEquatorAt("wandering", -30, astrophotography.Sequence{Filter: "Luminance", Exposure: "1h30m", Count: 1}))
		w.put(reservationsPath, reservationIn(observatory.ReservationReady))
		w.playCamera(t, saves)
		w.start(t)
		time.Sleep(time.Minute)
		synctest.Wait()
		if got, message := w.imaging(t, "wandering"), w.imagingMessage(t, "wandering"); got != "False BelowHorizon" || !strings.Contains(message, "during a frame of 1h30m0s, below the Horizon yard") {
			t.Errorf("Imaging is %q: %q, want False BelowHorizon during the frame", got, message)
		}
		time.Sleep(4 * time.Hour)
		synctest.Wait()
		if got, frames := w.imaging(t, "wandering"), len(w.worker.outboxFrames()); got != "False SequencesDone" || frames != 1 {
			t.Errorf("Imaging is %q after %d frames, want False SequencesDone after 1", got, frames)
		}
	})
}

// At the pole, a star neither rises nor sets.
func TestATargetAtAPolarSite(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		w := newWorld(t)
		w.put(observatoriesPath, &observatory.Observatory{Metadata: meta("lab"),
			Spec: observatory.ObservatorySpec{Location: observatory.Location{Latitude: 90}}})
		w.put(targetsPath, prioritized(at("southern", 0, -10, lights(1)), 1))
		w.put(targetsPath, at("northern", 0, 10, lights(1)))
		w.put(reservationsPath, reservationIn(observatory.ReservationReady))
		w.playCamera(t, saves)
		w.start(t)
		waitUntil(t, func() bool { return w.imaging(t, "northern") == "False SequencesDone" })
		if message := w.imagingMessage(t, "southern"); !strings.Contains(message, "does not rise above it within a day") {
			t.Errorf("the Imaging message is %q, want it to say that the target does not rise", message)
		}
	})
}
