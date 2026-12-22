package main

// fakePeers fakes the solver and worker pods that the operator calls
// through its HTTP client. One handler serves every host and picks the
// peer by the host name. A solver returns its catalog only to a request
// for a pod IP address in 10.42.0.0/16, because a real Service routes no
// requests to a pod that the endpoints controller has not added yet.

import (
	"encoding/json"
	"net/http"
	"slices"
	"strings"
	"sync"

	"github.com/liken-sh/liken/astrophotography-operator/coordinates"
	"github.com/liken-sh/liken/astrophotography-operator/solver"
	"github.com/liken-sh/liken/astrophotography-operator/worker"
	platesolver "github.com/liken-sh/liken/celestial/plate-solver/client"
)

// labCatalog is the catalog of the solver in the lab fleet.
var labCatalog = solver.Catalog{Release: "DR4", LimitingMagnitude: 16, Stars: 12000}

type fakePeers struct {
	mu sync.Mutex
	// catalog is the catalog that every solver has.
	catalog solver.Catalog
	// reach is the distance in degrees from the expected center to the
	// center of the frame. A solve succeeds when its radius is at least
	// reach. With a negative reach, no solve succeeds.
	reach float64
	// solutions are the solutions for the next successful solves, in
	// order, as when centering moves the mount and each round finds a new
	// center. When none are left, a successful solve returns a center
	// reach degrees north of the expected one.
	solutions []solver.SolveResponse
	// solved runs after each successful solve. A test uses it to delete
	// the Solver in the middle of a centering.
	solved func()
	// limitReached makes each solve that does not succeed run out of time.
	limitReached bool
	// stars is the number of stars that each extraction finds.
	stars int
	// failures are the statuses of the next requests to a path. A request
	// takes the first and leaves the rest.
	failures map[string][]int
	// requests records the method, host, and path of each request.
	requests []string
	extracts []worker.ExtractRequest
	solves   []solver.SolveRequest
}

func newFakePeers() *fakePeers {
	return &fakePeers{catalog: labCatalog, reach: 3, stars: 1675, failures: map[string][]int{}}
}

func (f *fakePeers) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.requests = append(f.requests, r.Method+" "+r.Host+r.URL.Path)
	if failures := f.failures[r.URL.Path]; len(failures) > 0 {
		f.failures[r.URL.Path] = failures[1:]
		http.Error(w, "plate-solver gave no answer", failures[0])
		return
	}
	var response any
	switch {
	case strings.HasPrefix(r.Host, "10.42.") && r.URL.Path == solver.PathCatalog:
		response = f.catalog
	case strings.Contains(r.Host, "-solver.") && r.URL.Path == solver.PathSolve:
		var request solver.SolveRequest
		_ = json.NewDecoder(r.Body).Decode(&request)
		f.solves = append(f.solves, request)
		response = f.solve(request)
	case strings.Contains(r.Host, "-astrophotography.") && r.URL.Path == worker.PathExtract:
		var request worker.ExtractRequest
		_ = json.NewDecoder(r.Body).Decode(&request)
		f.extracts = append(f.extracts, request)
		width := 4.93
		response = worker.ExtractResponse{
			Width: 1280, Height: 1024, Found: f.stars, Stars: []platesolver.Star{{X: 1, Y: 2, Flux: 3}}, MedianFWHM: &width,
		}
	default:
		http.NotFound(w, r)
		return
	}
	_ = json.NewEncoder(w).Encode(response)
}

func (f *fakePeers) solve(request solver.SolveRequest) solver.SolveResponse {
	if f.reach < 0 || request.Radius < f.reach {
		return solver.SolveResponse{Reason: "no stars of the catalog match", LimitReached: f.limitReached}
	}
	response := solver.SolveResponse{
		Solved: true, Center: &coordinates.Position{RA: request.Center.RA, Dec: request.Center.Dec + f.reach},
		Scale: (request.ScaleLow + request.ScaleHigh) / 2, Rotation: 180, Parity: platesolver.Negative, Matched: 40,
	}
	if len(f.solutions) > 0 {
		response, f.solutions = f.solutions[0], f.solutions[1:]
	}
	if f.solved != nil {
		f.solved()
	}
	return response
}

// count returns how many requests went to one host and path.
func (f *fakePeers) count(request string) int {
	f.mu.Lock()
	defer f.mu.Unlock()
	return len(slices.DeleteFunc(slices.Clone(f.requests), func(r string) bool { return r != request }))
}

func (f *fakePeers) set(change func(f *fakePeers)) {
	f.mu.Lock()
	defer f.mu.Unlock()
	change(f)
}

// repeated returns the same status for the next n requests.
func repeated(status, n int) []int { return slices.Repeat([]int{status}, n) }
