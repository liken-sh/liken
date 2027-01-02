package main

// The operator's side of a plate solve of a centering frame in the
// outbox. The reservation's outbox pod finds the frame's stars, and the
// operator sends the list to the target's solver with the position where
// the frame should point. So only the star list crosses the network, not
// the frame.
//
// A frame that does not solve at the first radius of the Solver's
// spec.search.radii is tried at each next radius.

import (
	"context"
	"errors"
	"fmt"
	"time"

	"github.com/liken-sh/liken/astrophotography-operator/astrophotography"
	"github.com/liken-sh/liken/astrophotography-operator/coordinates"
	"github.com/liken-sh/liken/astrophotography-operator/outbox"
	"github.com/liken-sh/liken/astrophotography-operator/solver"
	"github.com/liken-sh/liken/kubernetes/conditions"
	"github.com/liken-sh/liken/kubernetes/informer"
)

// plate-solver answers one question at a time and spends at most 60
// seconds on each, its default --limit. An outbox pod has one telescope, so an
// extraction waits for nothing else. A solver has every telescope of its
// namespace, so a solve can also wait for the solves of the others.
const (
	extractTimeout = 2 * time.Minute
	solveTimeout   = 10 * time.Minute
)

// scaleTolerance is how far the plate scale of a solution can be from the
// expected one on each side, as a fraction of it.
const scaleTolerance = 0.1

// fewStars is the least number of stars of a frame that plate-solver
// matches. The operator only uses it to say what a person can change.
const fewStars = 15

// maxRadius is the widest search in degrees that plate-solver accepts, and
// the largest radius that the CRD does. A Solver from an earlier version of
// the CRD can have a larger one.
const maxRadius = 20

type solveRequest struct {
	// Namespace is the namespace of the Reservation, the Target, and the
	// Solver.
	Namespace string
	// Reservation is the Reservation whose outbox pod finds the stars.
	Reservation string
	// Solver is the Target's spec.centering.solver.
	Solver string
	// Frame is outbox.Frame.Path.
	Frame string
	// Center is where the frame should point, in J2000.
	Center coordinates.Position
	// Scale is the expected plate scale in arcseconds per pixel:
	// 206.265 × pixel size in µm × binning / focal length in mm.
	Scale float64
	// Time is when the exposure of the frame started.
	Time time.Time
}

// solveAttempt is one try at one search radius.
type solveAttempt struct {
	// Radius is the search radius in degrees.
	Radius float64
	Solved bool
	Took   time.Duration
}

// solveResult is the outcome of a solve. Response is the response to the
// last attempt. Its Reason is set when Solved is false.
type solveResult struct {
	Response solver.SolveResponse
	// Stars is the number of stars in the frame.
	Stars int
	// MedianFWHM is nil when no star of the frame has a width. That says
	// nothing about the focus: the stars can be too wide to measure.
	MedianFWHM *float64
	Attempts   []solveAttempt
}

// errSolverNotReady is returned when the Solver does not exist or is
// not Ready. centering.go then images the target without centering it.
var errSolverNotReady = errors.New("the Solver is not Ready")

// plateSolve solves one frame. It returns an error when the Solver is
// not Ready or a request fails, and a result with Response.Solved false
// when no attempt solved. A frame with no stars makes no attempt, because
// a wider radius cannot find stars that are not there.
func (o *operator) plateSolve(ctx context.Context, request solveRequest) (solveResult, error) {
	s, err := o.readySolver(request.Namespace, request.Solver)
	if err != nil {
		return solveResult{}, err
	}
	var frame outbox.ExtractResponse
	url := outboxURL(request.Namespace, request.Reservation, outbox.PathExtract).String()
	if err := o.patientPeer(ctx, extractTimeout, url, outbox.ExtractRequest{Frame: request.Frame}, &frame); err != nil {
		o.metrics.observeSolve(solveFailed, 0)
		return solveResult{}, fmt.Errorf("finding the stars of %s: %w", request.Frame, err)
	}
	result := solveResult{Stars: frame.Found, MedianFWHM: frame.MedianFWHM}
	if frame.Found == 0 {
		result.Response.Reason = "the frame has no stars" + fewStarsAdvice
		return result, nil
	}
	url = fmt.Sprintf("http://%s:%d%s", s.Status.Endpoint.Host, s.Status.Endpoint.Port, solver.PathSolve)
	for _, spec := range s.Spec.Search.Radii {
		radius := min(spec, maxRadius)
		if n := len(result.Attempts); n > 0 && spec > maxRadius && result.Attempts[n-1].Radius == maxRadius {
			continue
		}
		started := time.Now()
		response, err := o.solveWithin(ctx, url, radius, request, frame)
		took := time.Since(started)
		o.metrics.observeSolve(solveOutcome(response, err), took)
		if err != nil {
			return result, fmt.Errorf("solving the stars of %s: %w", request.Frame, err)
		}
		result.Response = response
		result.Attempts = append(result.Attempts, solveAttempt{Radius: radius, Solved: response.Solved, Took: took})
		fmt.Fprintf(o.logs, "%s: solving %s in %s within %g degrees: %d stars, solved %v, in %s %s\n",
			managedBy, request.Frame, request.Namespace, radius, frame.Found, response.Solved, took.Round(time.Millisecond), response.Reason)
		// Each search starts at the expected center, so a wider one would
		// spend its time on the same part of the sky and reach the limit
		// again.
		if response.Solved || response.LimitReached {
			break
		}
	}
	if !result.Response.Solved && frame.Found < fewStars {
		result.Response.Reason += fewStarsAdvice
	}
	return result, nil
}

const fewStarsAdvice = ". Set a longer spec.centering.exposure, and check the focus and the sky"

// solveWithin asks the solver for the center of the frame within a radius
// of where it should point.
func (o *operator) solveWithin(ctx context.Context, url string, radius float64, request solveRequest, frame outbox.ExtractResponse) (solver.SolveResponse, error) {
	question := solver.SolveRequest{
		Width: frame.Width, Height: frame.Height, Stars: frame.Stars,
		Center: request.Center, Radius: radius,
		ScaleLow: request.Scale * (1 - scaleTolerance), ScaleHigh: request.Scale * (1 + scaleTolerance),
		Time: request.Time,
	}
	var response solver.SolveResponse
	if err := o.patientPeer(ctx, solveTimeout, url, question, &response); err != nil {
		return solver.SolveResponse{}, err
	}
	if wrong := wrongSolution(question, response); wrong != "" {
		return solver.SolveResponse{Reason: wrong}, nil
	}
	return response, nil
}

// wrongSolution says why a solution can't be of the frame that the
// operator asked about, or returns "". plate-solver has the same rules.
// The operator checks them again because the runner syncs the mount to the
// solution, and a mount that is synced to a wrong place can slew into its
// pier. Each comparison is false for a NaN, which is wrong too.
func wrongSolution(question solver.SolveRequest, response solver.SolveResponse) string {
	switch {
	case !response.Solved:
		return ""
	case response.Center == nil:
		return "the solver's solution has no center"
	}
	if off := coordinates.Separation(*response.Center, question.Center); !(off <= question.Radius) {
		return fmt.Sprintf("the solver's solution is %.2f degrees from the target, and the search was within %g degrees", off, question.Radius)
	}
	if !(response.Scale >= question.ScaleLow && response.Scale <= question.ScaleHigh) {
		return fmt.Sprintf("the solver's solution has a plate scale of %.3f arcseconds per pixel, and the optical train has from %.3f to %.3f",
			response.Scale, question.ScaleLow, question.ScaleHigh)
	}
	return ""
}

func solveOutcome(response solver.SolveResponse, err error) string {
	switch {
	case err != nil:
		return solveFailed
	case response.Solved:
		return solveSolved
	case response.LimitReached:
		return solveLimitReached
	}
	return solveUnsolved
}

func (o *operator) readySolver(namespace, name string) (*astrophotography.Solver, error) {
	s, found := informer.Cached[astrophotography.Solver](o.stores.collections[astrophotography.SolverKind.Name].View(), namespace+"/"+name)
	if !found {
		return nil, fmt.Errorf("%w: no Solver %s in namespace %s", errSolverNotReady, name, namespace)
	}
	ready, _ := conditions.Find(s.Status.Conditions, astrophotography.ConditionReady)
	if ready.Status != conditions.True || s.Status.Endpoint == nil {
		return nil, fmt.Errorf("%w: Solver %s/%s is not Ready True or has no status.endpoint, reason %q: %s", errSolverNotReady, namespace, name, ready.Reason, ready.Message)
	}
	return s, nil
}
