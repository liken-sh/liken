package main

import (
	"errors"
	"math"
	"net/http"
	"slices"
	"strings"
	"testing"
	"testing/synctest"
	"time"

	"github.com/liken-sh/liken/astrophotography-operator/coordinates"
	"github.com/liken-sh/liken/astrophotography-operator/solver"
	"github.com/liken-sh/liken/astrophotography-operator/worker"
)

// centeringFrame is a centering frame of a 400 mm focal length with
// 5.2 µm pixels.
var centeringFrame = solveRequest{
	Namespace: "observatory", Reservation: "tonight", Solver: "lab",
	Frame:  "east-main/tonight/_centering/0f3a.fits",
	Center: coordinates.Position{RA: 35.63, Dec: 53.82},
	Scale:  2.68,
	Time:   time.Date(2026, 12, 22, 3, 4, 5, 0, time.UTC),
}

// readySolverWorld starts the operator with a Ready Solver lab, whose
// search has the default radii of the CRD.
func readySolverWorld(t *testing.T) *operatorWorld {
	t.Helper()
	w := startWorkloads(t, nil)
	w.api.put(solversPath, solverObject("lab", nil))
	w.readySolverPod("lab-solver-0", "pod-0")
	settle()
	return w
}

func radiiOf(result solveResult) []float64 {
	var out []float64
	for _, a := range result.Attempts {
		out = append(out, a.Radius)
	}
	return out
}

// reach is the distance from the expected center to the center of the
// frame. A reach of -1 never solves. A search that ran out of time would
// do so again with a wider radius.
func TestASolveWidensTheSearchUntilTheFrameSolves(t *testing.T) {
	cases := []struct {
		name    string
		reach   float64
		limit   bool
		radii   []float64
		solved  bool
		samples string
	}{
		{"the first radius reaches", 1.5, false, []float64{2}, true, `{result="solved"} 1`},
		{"the second radius reaches", 4, false, []float64{2, 5}, true, `{result="unsolved"} 1`},
		{"nothing solves", -1, false, []float64{2, 5}, false, `{result="unsolved"} 2`},
		{"the time runs out", -1, true, []float64{2}, false, `{result="limit_reached"} 1`},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				w := readySolverWorld(t)
				w.peers.set(func(f *fakePeers) { f.reach, f.limitReached = c.reach, c.limit })
				result, err := w.o.plateSolve(t.Context(), centeringFrame)
				if err != nil || !slices.Equal(radiiOf(result), c.radii) || result.Response.Solved != c.solved || result.Response.LimitReached != c.limit {
					t.Errorf("the result is %+v, %v, want the radii %v, solved %v, and limitReached %v", result, err, c.radii, c.solved, c.limit)
				}
				if got := w.peers.count("POST tonight-astrophotography.observatory.svc:8080/extract"); got != 1 {
					t.Errorf("the stars were extracted %d times, want once", got)
				}
				requireSample(t, scrape(t, w.o.metrics), "astrophotography_solves_total"+c.samples)
			})
		})
	}
}

// An earlier version of the CRD allowed a radius over 20, and such a
// Solver keeps it. plate-solver refuses a question with a wider one.
func TestARadiusOverTheLimitCountsAsTheLimit(t *testing.T) {
	cases := []struct {
		name string
		spec []any
		want []float64
	}{
		{"one radius over it", []any{5.0, 45.0}, []float64{5, 20}},
		{"two radii over it", []any{30.0, 90.0}, []float64{20}},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				w := readySolverWorld(t)
				w.api.put(solversPath, solverObject("lab", map[string]any{"search": map[string]any{"radii": c.spec}}))
				settle()
				w.peers.set(func(f *fakePeers) { f.reach = -1 })
				result, err := w.o.plateSolve(t.Context(), centeringFrame)
				if err != nil || !slices.Equal(radiiOf(result), c.want) {
					t.Errorf("the radii are %v, %v, want %v", radiiOf(result), err, c.want)
				}
			})
		})
	}
}

func TestASolveSendsTheHintAndReturnsTheSolution(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		w := readySolverWorld(t)
		w.peers.set(func(f *fakePeers) { f.reach = 1.5 })
		result, err := w.o.plateSolve(t.Context(), centeringFrame)
		if err != nil {
			t.Fatalf("solving the frame: %v", err)
		}
		var extract worker.ExtractRequest
		var solve solver.SolveRequest
		w.peers.set(func(f *fakePeers) { extract, solve = f.extracts[0], f.solves[0] })
		if extract.Frame != centeringFrame.Frame || solve.Center != centeringFrame.Center || solve.Radius != 2 || !solve.Time.Equal(centeringFrame.Time) ||
			solve.Width != 1280 || solve.Height != 1024 || len(solve.Stars) != 1 ||
			math.Abs(solve.ScaleLow-2.412) > 1e-9 || math.Abs(solve.ScaleHigh-2.948) > 1e-9 {
			t.Errorf("the requests are %+v and %+v, want the frame, its stars, and the center, scale, and time of centeringFrame", extract, solve)
		}
		if result.Response.Center.Dec != centeringFrame.Center.Dec+1.5 || result.Stars != 1675 || *result.MedianFWHM != 4.93 || !result.Attempts[0].Solved {
			t.Errorf("the result is %+v, want the response of the solver", result)
		}
		if !strings.Contains(w.logs.String(), "solving "+centeringFrame.Frame+" in observatory within 2 degrees: 1675 stars, solved true") {
			t.Errorf("the log is %q, want a line for the solved attempt within 2 degrees", w.logs.String())
		}
	})
}

// The runner syncs the mount to a solution, so a solution that can't be
// of this frame counts as none.
func TestAWrongSolutionIsNoSolution(t *testing.T) {
	at := func(north, scale float64) solver.SolveResponse {
		return solver.SolveResponse{Solved: true, Center: &coordinates.Position{RA: centeringFrame.Center.RA, Dec: centeringFrame.Center.Dec + north}, Scale: scale}
	}
	cases := []struct {
		name     string
		response solver.SolveResponse
		want     string
	}{
		{"a center outside the radius", at(5.5, 2.68), "5.50 degrees from the target, and the search was within 5 degrees"},
		{"a scale of another train", at(0, 5.36), "a plate scale of 5.360 arcseconds per pixel, and the optical train has from 2.412 to 2.948"},
		{"no scale", at(0, 0), "a plate scale of 0.000"},
		{"no center", solver.SolveResponse{Solved: true, Scale: 2.68}, "has no center"},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				w := readySolverWorld(t)
				w.peers.set(func(f *fakePeers) { f.reach, f.solutions = 0, []solver.SolveResponse{c.response, c.response} })
				result, err := w.o.plateSolve(t.Context(), centeringFrame)
				if err != nil || result.Response.Solved || !strings.Contains(result.Response.Reason, c.want) {
					t.Errorf("the result is %+v, %v, want no solution, because %s", result.Response, err, c.want)
				}
			})
		})
	}
}

// A frame with no stars ends the solve after one extraction, and the
// operator sends nothing to the solver. A person can change the exposure
// of a frame with few stars, so the reason says so.
func TestAFrameWithFewStarsAsksForALongerExposure(t *testing.T) {
	cases := []struct {
		name   string
		stars  int
		solves int
		want   string
	}{
		{"no stars", 0, 0, "the frame has no stars. Set a longer spec.centering.exposure"},
		{"few stars", 14, 2, "no stars of the catalog match. Set a longer spec.centering.exposure"},
		{"enough stars", 15, 2, "no stars of the catalog match"},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				w := readySolverWorld(t)
				w.peers.set(func(f *fakePeers) { f.reach, f.stars = -1, c.stars })
				result, err := w.o.plateSolve(t.Context(), centeringFrame)
				if got := w.peers.count("POST lab-solver.observatory.svc:8080/solve"); err != nil || result.Response.Solved || got != c.solves {
					t.Errorf("the result is %+v, %v after %d solves, want no solution after %d", result, err, got, c.solves)
				}
				if got := result.Response.Reason; !strings.HasPrefix(got, c.want) || strings.Contains(got, "longer") != strings.Contains(c.want, "longer") {
					t.Errorf("the reason is %q, want %q", got, c.want)
				}
			})
		})
	}
}

// plate-solver restarts when the kernel ends it for its memory, and a
// frame can be a moment from complete. Both get a 503, and both pass.
func TestARequestWithoutAnAnswerIsSentAgain(t *testing.T) {
	cases := []struct{ name, path string }{
		{"the worker", worker.PathExtract},
		{"the solver", solver.PathSolve},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				w := readySolverWorld(t)
				w.peers.set(func(f *fakePeers) { f.reach, f.failures[c.path] = 1.5, repeated(http.StatusServiceUnavailable, 3) })
				started := time.Now()
				result, err := w.o.plateSolve(t.Context(), centeringFrame)
				if err != nil || !result.Response.Solved || time.Since(started) != 3*peerWait {
					t.Errorf("the result is %+v, %v after %s, want a solution after %s", result, err, time.Since(started), 3*peerWait)
				}
			})
		})
	}
}

func TestASolveFails(t *testing.T) {
	cases := []struct {
		name     string
		request  solveRequest
		path     string
		failures []int
		want     string
		took     time.Duration
		notReady bool
	}{
		{"a Solver that does not exist", solveRequest{Namespace: "observatory", Solver: "other"}, "", nil, "no Solver other", 0, true},
		{"a worker that refuses", centeringFrame, worker.PathExtract, repeated(http.StatusBadRequest, 1), "finding the stars of east-main", 0, false},
		{"a solver that refuses", centeringFrame, solver.PathSolve, repeated(http.StatusBadRequest, 1), "solving the stars of east-main", 0, false},
		{"a solver that stays without an answer", centeringFrame, solver.PathSolve, repeated(http.StatusServiceUnavailable, 100), "plate-solver gave no answer", peerPatience, false},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				w := readySolverWorld(t)
				w.peers.set(func(f *fakePeers) { f.failures[c.path] = c.failures })
				started := time.Now()
				_, err := w.o.plateSolve(t.Context(), c.request)
				if err == nil || !strings.Contains(err.Error(), c.want) || errors.Is(err, errSolverNotReady) != c.notReady || time.Since(started) != c.took {
					t.Errorf("the error is %v after %s, want one with %q after %s and errSolverNotReady %v", err, time.Since(started), c.want, c.took, c.notReady)
				}
			})
		})
	}
}

// The error of a Solver that is not Ready has its Ready reason, and
// the runner's NotCentered Warning shows that error.
func TestASolverThatIsNotReadyRefusesASolve(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		w := startWorkloads(t, nil)
		w.api.put(solversPath, solverObject("lab", nil))
		settle()
		_, err := w.o.plateSolve(t.Context(), centeringFrame)
		if !errors.Is(err, errSolverNotReady) || !strings.Contains(err.Error(), "PodNotReady") {
			t.Errorf("the error is %v, want errSolverNotReady with the reason PodNotReady", err)
		}
	})
}
