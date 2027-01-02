package main

import (
	"math"
	"slices"
	"strings"
	"testing"
	"testing/synctest"
	"time"

	"github.com/liken-sh/liken/astrophotography-operator/outbox"
	"github.com/liken-sh/liken/astrophotography-operator/solver"
	"github.com/liken-sh/liken/observatory-operator/observatory"
)

// untilExposure returns the changes the INDI server received, up to
// and including the first exposure.
func untilExposure(w *runnerWorld) []string {
	sent := w.indi.Changes()
	first := slices.IndexFunc(sent, func(c string) bool { return strings.HasPrefix(c, ccdINDI+".CCD_EXPOSURE ") })
	return sent[:first+1]
}

func TestACenteringFrameHasItsOwnIdentity(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		c := centeringOn("lab")
		c.Filter = "Red"
		w := centeringNight(t, c, northOf(m42Position(), 12))
		waitUntil(t, w.inFlight(t, "m42"))
		sent := untilExposure(w)
		frameID := member(sent, ccdINDI+".FITS_HEADER", "KEYWORD_VALUE")
		cases := []struct{ property, member, want string }{
			{ccdINDI + ".UPLOAD_SETTINGS", "UPLOAD_DIR", "/outbox/east-main/east-tonight/_centering"},
			{ccdINDI + ".UPLOAD_SETTINGS", "UPLOAD_PREFIX", frameID},
			{ccdINDI + ".CCD_FRAME_TYPE", "FRAME_LIGHT", "On"},
			{wheelINDI + ".FILTER_SLOT", "FILTER_SLOT_VALUE", "1"},
			{ccdINDI + ".CCD_EXPOSURE", "CCD_EXPOSURE_VALUE", "5"},
		}
		for _, c := range cases {
			if got := member(sent, c.property, c.member); got != c.want {
				t.Errorf("%s %s = %q, want %q", c.property, c.member, got, c.want)
			}
		}
		var keywords []string
		for _, name := range changes(sent, 0) {
			if keyword, ok := strings.CutPrefix(name, ccdINDI+".FITS_HEADER "); ok {
				keywords = append(keywords, keyword)
			}
		}
		if want := []string{"INDI_CLEAR", "OBSERVER", "TELESCOP", "PROGRAM", "OBJECT", "FRAMEID"}; !slices.Equal(keywords, want) {
			t.Errorf("the FITS header keywords are %q, want %q", keywords, want)
		}
		if light := w.targetNow(t, "m42").Status.Exposure.FrameID; light == frameID {
			t.Errorf("the light frame took the centering frame's FRAMEID %s", frameID)
		}

		var extract outbox.ExtractRequest
		var solve solver.SolveRequest
		w.outbox.peers.set(func(f *fakePeers) { extract, solve = f.extracts[0], f.solves[0] })
		// 206.265 × 5.2 µm / 480 mm is 2.2345 arcseconds per pixel.
		if extract.Frame != "east-main/east-tonight/_centering/"+frameID+".fits" || solve.Center != m42Position() || solve.Radius != 2 ||
			math.Abs(solve.ScaleLow-0.9*2.2345375) > 1e-6 || math.Abs(solve.ScaleHigh-1.1*2.2345375) > 1e-6 {
			t.Errorf("the outbox pod received the request %+v and the solver %+v", extract, solve)
		}
		// The exposure takes 5 s, and the frame is solved after it.
		if since := time.Since(solve.Time); since < 5*time.Second || since > time.Minute {
			t.Errorf("the solver was told that the exposure started %s ago, want its start", since)
		}
		if got := w.outbox.deletions(); !slices.Equal(got, []string{frameID}) {
			t.Errorf("the outbox Deployment deleted %q, want only the centering frame %s", got, frameID)
		}
		if slices.ContainsFunc(w.outbox.outboxFrames(), func(p string) bool { return strings.Contains(p, "/_centering/") }) {
			t.Errorf("the outbox still holds a centering frame: %q", w.outbox.outboxFrames())
		}
	})
}

// A pixel of a binned frame covers twice as much of the sky at 2x2.
func TestTheExpectedScaleFollowsTheBinning(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		w := centeringWorld(t, centeringOn("lab"))
		binned := centeringTarget(centeringOn("lab"))
		binned.Spec.Sequences[0].Binning = int32p(2)
		w.put(targetsPath, binned)
		w.put(reservationsPath, reservationIn(observatory.ReservationReady))
		waitUntil(t, w.inFlight(t, "m42"))
		var solve solver.SolveRequest
		w.outbox.peers.set(func(f *fakePeers) { solve = f.solves[0] })
		if math.Abs(solve.ScaleLow-0.9*4.469075) > 1e-6 || math.Abs(solve.ScaleHigh-1.1*4.469075) > 1e-6 {
			t.Errorf("the solver was asked for a scale from %g to %g, want 4.469075 arcseconds per pixel within 10%%", solve.ScaleLow, solve.ScaleHigh)
		}
	})
}

// A centering frame uses the first sequence's filter.
func TestACenteringFrameUsesTheFirstSequencesFilter(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		w := centeringNight(t, centeringOn("lab"), northOf(m42Position(), 12))
		waitUntil(t, w.inFlight(t, "m42"))
		if got := member(untilExposure(w), wheelINDI+".FILTER_SLOT", "FILTER_SLOT_VALUE"); got != "8" {
			t.Errorf("FILTER_SLOT_VALUE is %q, want 8 for Luminance", got)
		}
	})
}

// When the outbox pod cannot delete a centering frame, the frame stays in
// the outbox and centering continues.
func TestACenteringFrameThatStaysDoesNotStopTheCentering(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		w := centeringWorld(t, centeringOn("lab"), northOf(m42Position(), 12))
		w.outbox.set(func() { w.outbox.refuseDeletes = true })
		w.put(reservationsPath, reservationIn(observatory.ReservationReady))
		waitUntil(t, func() bool { return w.imaging(t, "m42") == "False SequencesDone" })
		if got := w.targetNow(t, "m42").Status.Centering; got == nil || got.Rounds != 1 {
			t.Errorf("status.centering is %+v, want 1 round", got)
		}
	})
}
