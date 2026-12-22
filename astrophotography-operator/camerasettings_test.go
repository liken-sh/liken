package main

// The binning, gain, and offset of a frame whose sequence omits them.
// The driver keeps each value that it was sent, so without a write the
// frame would be exposed at the values of the target before it.

import (
	"math"
	"strings"
	"testing"
	"testing/synctest"
	"time"

	"github.com/liken-sh/liken/astrophotography-operator/astrophotography"
	"github.com/liken-sh/liken/astrophotography-operator/worker"
	"github.com/liken-sh/liken/observatory-operator/indi/inditest"
	"github.com/liken-sh/liken/observatory-operator/observatory"
)

const guideINDI = "Guide Simulator"

// putCamera stores the Camera east-main, which the INDI device serves,
// with the gain and offset in its spec.
func (w *runnerWorld) putCamera(device string, gain, offset *float64) {
	w.put(camerasPath, &observatory.Camera{Metadata: meta("east-main"),
		Spec:   observatory.CameraSpec{CameraSettings: observatory.CameraSettings{Gain: gain, Offset: offset}},
		Status: observatory.CameraStatus{DeviceStatus: observatory.DeviceStatus{IndiDevice: device}}})
}

// binnedFirst returns a target that is imaged before the others, at 2x2
// binning, gain 200, and offset 500.
func binnedFirst() *astrophotography.Target {
	first := target("binned", astrophotography.Sequence{Filter: "Luminance", Exposure: "10s", Count: 1,
		Binning: int32p(2), Gain: int32p(200), Offset: int32p(500)})
	first.Spec.Priority = 10
	return first
}

// cameraValues returns the camera's binning on both axes, its gain, and
// its offset, as the driver holds them.
func (w *runnerWorld) cameraValues() string {
	var out []string
	for _, m := range [][2]string{{"CCD_BINNING", "HOR_BIN"}, {"CCD_BINNING", "VER_BIN"}, {"CCD_GAIN", "GAIN"}, {"CCD_OFFSET", "OFFSET"}} {
		value, _ := w.indi.Property(ccdINDI, m[0]).Value(m[1])
		out = append(out, m[1]+"="+value)
	}
	return strings.Join(out, " ")
}

func TestASequenceThatOmitsASettingGetsTheCamerasOwn(t *testing.T) {
	cases := []struct {
		name         string
		gain, offset *float64
		want         string
	}{
		{"the Camera sets both", float(100), float(20), "HOR_BIN=1 VER_BIN=1 GAIN=100 OFFSET=20"},
		{"the Camera sets a gain of 0", float(0), float(20), "HOR_BIN=1 VER_BIN=1 GAIN=0 OFFSET=20"},
		// The operator knows no other value to write, so the manual tells
		// a person to set both on the Camera.
		{"the Camera sets neither", nil, nil, "HOR_BIN=1 VER_BIN=1 GAIN=200 OFFSET=500"},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				w := newWorld(t)
				w.putCamera(ccdINDI, c.gain, c.offset)
				w.put(targetsPath, binnedFirst())
				w.put(targetsPath, target("plain", lights(1)))
				w.put(reservationsPath, reservationIn(observatory.ReservationReady))
				w.playCamera(t, saves)
				w.start(t)
				waitUntil(t, w.inFlight(t, "plain"))
				if got := w.cameraValues(); got != c.want {
					t.Errorf("the frame of a target that sets no binning, gain, or offset is exposed at %s, want %s", got, c.want)
				}
			})
		})
	}
}

// The guide simulator defines no CCD_OFFSET, so the runner leaves out
// the Camera's offset and still takes the frame.
func TestACameraWithoutTheOffsetPropertyTakesFrames(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		w := newWorld(t)
		w.indi = inditest.NewServer(t, "telescope", "guide", "wheel")
		connectSimulators(t, w.indi, mountINDI, guideINDI, wheelINDI)
		w.putCamera(guideINDI, float(50), float(20))
		w.put(targetsPath, target("m42", lights(1)))
		w.put(reservationsPath, reservationIn(observatory.ReservationReady))
		w.start(t)
		time.Sleep(5 * time.Minute)
		synctest.Wait()
		sent := w.indi.Changes()
		if gain, exposure := member(sent, guideINDI+".CCD_GAIN", "GAIN"), member(sent, guideINDI+".CCD_EXPOSURE", "CCD_EXPOSURE_VALUE"); gain != "50" || exposure != "10" {
			t.Errorf("the runner set the gain to %q and exposed for %q seconds, want 50 and 10; Imaging is %q", gain, exposure, w.imagingMessage(t, "m42"))
		}
	})
}

// A centering frame has the settings of the first sequence, and the
// solver's scale hint follows the binning, so a binning left from the
// target before would double the hint.
func TestACenteringFrameGetsTheCamerasOwnSettings(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		w := centeringWorld(t, centeringOn("lab"), northOf(m42Position(), 12))
		w.putCamera(ccdINDI, float(100), float(20))
		w.put(targetsPath, binnedFirst())
		w.put(reservationsPath, reservationIn(observatory.ReservationReady))
		waitUntil(t, func() bool { return member(w.indi.Changes(), ccdINDI+".CCD_EXPOSURE", "CCD_EXPOSURE_VALUE") == "5" })
		if got, want := w.cameraValues(), "HOR_BIN=1 VER_BIN=1 GAIN=100 OFFSET=20"; got != want {
			t.Errorf("the centering frame is exposed at %s, want %s", got, want)
		}
		waitUntil(t, w.inFlight(t, "m42"))
		var request worker.ExtractRequest
		w.worker.peers.set(func(f *fakePeers) { request = f.extracts[0] })
		if got := request.Hint.ScaleLow; math.Abs(got-0.9*2.2345375) > 1e-6 {
			t.Errorf("the solver's lowest scale is %g arcseconds per pixel, want %g for 1x1 binning", got, 0.9*2.2345375)
		}
	})
}
