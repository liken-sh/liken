package main

// The bubble's clock starts at 2000-01-01 00:00 UTC. At that time,
// from lab at 51.5° north and 75° west, M42 is rising in the
// east-southeast at about 14° altitude.

import (
	"context"
	"slices"
	"strings"
	"testing"
	"testing/synctest"
	"time"

	"github.com/liken-sh/liken/astrophotography-operator/astrophotography"
	"github.com/liken-sh/liken/astrophotography-operator/coordinates"
	sky "github.com/liken-sh/liken/celestial/sky/client"
	"github.com/liken-sh/liken/observatory-operator/observatory"
)

const (
	telescopesPath = "/apis/observatory.liken.sh/v1alpha1/telescopes"
	horizonsPath   = "/apis/observatory.liken.sh/v1alpha1/horizons"
)

// lab is the site of newWorld's Observatory.
var lab = sky.Site{LatitudeDegrees: 51.5, LongitudeDegrees: -75}

// at returns a target at a right ascension and declination in degrees,
// with spec.object set to the upper-case name.
func at(name string, ra, dec float64, sequences ...astrophotography.Sequence) *astrophotography.Target {
	t := target(name, sequences...)
	t.Spec.Object = strings.ToUpper(name)
	t.Spec.Coordinates = astrophotography.Coordinates{RA: coordinates.FormatRA(ra), Dec: coordinates.FormatDec(dec)}
	return t
}

// onTheEquatorAt returns a target on the celestial equator at an hour
// angle in degrees, at the bubble's start time. A star on the equator
// rises at an hour angle of -90° and sets at 90°.
func onTheEquatorAt(name string, hourAngle float64, sequences ...astrophotography.Sequence) *astrophotography.Target {
	ra := siderealTime(time.Now()) + lab.LongitudeDegrees - hourAngle
	return at(name, ra, 0, sequences...)
}

// setHorizon creates the telescope east with spec.horizon set to name,
// and a Horizon of that name with the profile. An empty profile creates
// no Horizon.
func (w *runnerWorld) setHorizon(name, profile string) {
	w.put(telescopesPath, &observatory.Telescope{Metadata: meta("east"),
		Spec: observatory.TelescopeSpec{Observatory: "lab", Horizon: name}})
	if profile != "" {
		w.put(horizonsPath, &observatory.Horizon{Metadata: meta(name), Spec: observatory.HorizonSpec{Profile: profile}})
	}
}

func (w *runnerWorld) slewed() bool {
	return slices.ContainsFunc(w.indi.Changes(), func(c string) bool {
		return strings.HasPrefix(c, mountINDI+".EQUATORIAL_EOD_COORD")
	})
}

// A target below the horizon is not claimed, the mount does not move,
// and the runner writes the reason to the Imaging condition once.
func TestATargetBelowTheHorizonIsNotClaimed(t *testing.T) {
	cases := []struct {
		name             string
		horizon, profile string
		target           *astrophotography.Target
		messages         []string
	}{
		{"a target that never rises, with no Horizon", "", "",
			at("southern", 0, -60, lights(1)),
			[]string{"below the horizon of telescope east, which is at 0.0° there, and does not rise above it within a day", "Telescope east has no spec.horizon"}},
		{"M42 behind the trees", "yard", "0 30\n180 30\n360 30",
			target("m42", lights(1)),
			[]string{"M42 is at 14.", "below the Horizon yard of telescope east, which is at 30.0° there, and rises above it at 2000-01-01T"}},
		// The CRD rejects such a profile, so only a Horizon created before
		// that rule can have one.
		{"a Horizon that does not read", "yard", "trees",
			at("southern", 0, -60, lights(1)),
			[]string{"The Horizon yard that telescope east refers to does not parse", "0° at every azimuth"}},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				w := newWorld(t)
				w.setHorizon(c.horizon, c.profile)
				w.put(targetsPath, c.target)
				w.put(reservationsPath, reservationIn(observatory.ReservationReady))
				w.start(t)
				time.Sleep(time.Minute)
				synctest.Wait()
				name := c.target.Metadata.Name
				if got := w.imaging(t, name); got != "False BelowHorizon" || w.targetNow(t, name).Status.Reservation != "" || w.slewed() {
					t.Errorf("Imaging is %q, the reservation is %q, and slewed is %v, want False BelowHorizon, no reservation, and no slew",
						got, w.targetNow(t, name).Status.Reservation, w.slewed())
				}
				for _, want := range c.messages {
					if message := w.imagingMessage(t, name); !strings.Contains(message, want) {
						t.Errorf("the Imaging message is %q, want it to contain %q", message, want)
					}
				}
				if got := w.eventReasons("Target", name); !slices.Equal(got, []string{astrophotography.ReasonBelowHorizon}) {
					t.Errorf("the Event reasons are %q, want one BelowHorizon", got)
				}
			})
		})
	}
}

// When the API server refuses the write of BelowHorizon, the runner
// writes it again after its next wait.
func TestARefusedBelowHorizonIsWrittenAgain(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		w := newWorld(t)
		w.put(targetsPath, at("southern", 0, -60, lights(1)))
		w.put(reservationsPath, reservationIn(observatory.ReservationReady))
		refused := 0
		w.api.beforeStatus = func(_, _ string, body map[string]any) bool {
			if refused == 2 || !strings.Contains(imagingIn(body), "below the horizon") {
				return false
			}
			refused++
			return true
		}
		w.start(t)
		time.Sleep(2*retryWait + time.Minute)
		synctest.Wait()
		if got := w.imaging(t, "southern"); refused != 2 || got != "False BelowHorizon" {
			t.Errorf("Imaging is %q after %d refused writes, want False BelowHorizon after 2", got, refused)
		}
	})
}

// A Telescope whose spec.horizon names a missing Horizon has a flat
// horizon at 0°, so M42 at 14° is imaged.
func TestAMissingHorizonLimitsAtZero(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		w := newWorld(t)
		w.setHorizon("gone", "")
		w.put(targetsPath, target("m42", lights(1)))
		w.put(reservationsPath, reservationIn(observatory.ReservationReady))
		w.playCamera(t, saves)
		w.start(t)
		waitUntil(t, func() bool { return w.imaging(t, "m42") == "False SequencesDone" })
	})
}

// The idle runner wakes at the computed rise time and claims the
// target, with no other change to wake it.
func TestATargetIsClaimedWhenItRises(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		w := newWorld(t)
		w.put(targetsPath, onTheEquatorAt("rising", -120, lights(1)))
		w.put(reservationsPath, reservationIn(observatory.ReservationReady))
		w.playCamera(t, saves)
		start := time.Now()
		w.start(t)
		time.Sleep(90 * time.Minute)
		synctest.Wait()
		before := w.imaging(t, "rising")
		waitUntil(t, func() bool { return w.imaging(t, "rising") == "False SequencesDone" })
		// 30° of hour angle is 1h59m40s of the clock.
		if before != "False BelowHorizon" || time.Since(start) < 2*time.Hour-20*time.Second {
			t.Errorf("Imaging is %q 90 minutes in and SequencesDone after %s, want False BelowHorizon and SequencesDone after the rise", before, time.Since(start))
		}
	})
}

// A target that sets during its sequences is released before the next
// frame, and the frames exposed before it set still count.
func TestATargetThatSetsIsReleasedBeforeTheNextFrame(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		w := newWorld(t)
		// 0.75° of hour angle before it sets is 3 minutes.
		w.put(targetsPath, onTheEquatorAt("setting", 89.25, lights(100)))
		w.put(reservationsPath, reservationIn(observatory.ReservationReady))
		w.playCamera(t, saves)
		w.start(t)
		waitUntil(t, func() bool { return w.imaging(t, "setting") == "False BelowHorizon" })
		status := w.targetNow(t, "setting").Status
		if pending := status.Sequences[0].Pending; pending < 1 || pending > 20 || status.Reservation != "" {
			t.Errorf("%d frames are pending and the reservation is %q, want the frames of 3 minutes and no reservation", pending, status.Reservation)
		}
		want := []string{astrophotography.ReasonSlewing, astrophotography.ReasonExposing, astrophotography.ReasonBelowHorizon}
		if got := w.eventReasons("Target", "setting"); !slices.Equal(got, want) {
			t.Errorf("the Event reasons are %q, want %q", got, want)
		}
	})
}

// After the rise, the target still cannot be imaged, because its frame
// is longer than the time that it is up. The message must give that
// reason, and not the altitude from before the rise.
func TestATargetWhoseFrameIsLongerThanItsTimeUpSaysSo(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		w := newWorld(t)
		w.put(targetsPath, onTheEquatorAt("rising", -120, astrophotography.Sequence{Filter: "Luminance", Exposure: "13h", Count: 1}))
		w.put(reservationsPath, reservationIn(observatory.ReservationReady))
		w.start(t)
		time.Sleep(time.Hour)
		synctest.Wait()
		before := w.imagingMessage(t, "rising")

		time.Sleep(2 * time.Hour)
		synctest.Wait()

		after := w.imagingMessage(t, "rising")
		if !strings.Contains(before, "RISING is at") || !strings.Contains(after, "RISING will be at") || !strings.Contains(after, "when a frame of 13h0m0s ends") {
			t.Errorf("the Imaging message is %q before the rise and %q after it, want the position now and then the position when a frame of 13h0m0s ends", before, after)
		}
		if got := w.eventReasons("Target", "rising"); !slices.Equal(got, []string{astrophotography.ReasonBelowHorizon}) {
			t.Errorf("the Event reasons are %q, want one BelowHorizon", got)
		}
		requests := w.api.requestCount()
		time.Sleep(72 * time.Hour)
		synctest.Wait()
		if more := w.api.requestCount() - requests; more > 20 {
			t.Errorf("the operator sent %d requests in the next 72 hours, want at most 20", more)
		}
	})
}

// slews returns how many times the runner slewed the mount.
func (w *runnerWorld) slews() int {
	return len(slices.DeleteFunc(w.indi.Changes(), func(c string) bool {
		return !strings.HasPrefix(c, mountINDI+".EQUATORIAL_EOD_COORD")
	}))
}

// slowGuiding guides after a delay, as PHD2 does when it calibrates.
type slowGuiding struct {
	steps
	delay time.Duration
}

func (s *slowGuiding) start(ctx context.Context, w *work) (string, error) {
	sleep(ctx, s.delay, nil)
	return s.steps.start(ctx, w)
}

// A frame that would end after the target sets is not started, because
// its last minutes would show the horizon. An hour angle of 1° is 4
// minutes.
func TestAFrameThatWouldEndBelowTheHorizonIsNotStarted(t *testing.T) {
	long := astrophotography.Sequence{Filter: "Luminance", Exposure: "20m", Count: 3}
	cases := []struct {
		name          string
		minutes       float64
		guiding       time.Duration
		frames, slews int
	}{
		{"the first frame does not fit, so the mount does not move", 10, 0, 0, 0},
		{"the second frame does not fit", 30, 0, 1, 1},
		{"the first frame no longer fits when the guiding starts", 24, 10 * time.Minute, 0, 1},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				w := newWorld(t)
				w.configure = func(o *operator) { o.guiding = &slowGuiding{delay: c.guiding} }
				w.put(targetsPath, onTheEquatorAt("setting", 90-c.minutes/4, long))
				w.put(reservationsPath, reservationIn(observatory.ReservationReady))
				w.playCamera(t, saves)
				w.start(t)
				time.Sleep(time.Hour)
				synctest.Wait()
				if got, slews := w.imaging(t, "setting"), w.slews(); got != "False BelowHorizon" || len(w.worker.outboxFrames()) != c.frames || slews != c.slews {
					t.Errorf("Imaging is %q after %d frames and %d slews, want False BelowHorizon after %d and %d",
						got, len(w.worker.outboxFrames()), slews, c.frames, c.slews)
				}
				if message := w.imagingMessage(t, "setting"); !strings.Contains(message, "SETTING will be at -") || !strings.Contains(message, "when a frame of 20m0s ends, below the horizon of telescope east") {
					t.Errorf("the Imaging message is %q, want it to give the position at the end of a frame of 20m0s", message)
				}
			})
		})
	}
}
