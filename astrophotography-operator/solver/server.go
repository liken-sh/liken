package solver

// The HTTP server of the solver pod. It keeps no state and no queue:
// plate-solver answers one question at a time, and drops the question of
// a client that went away.

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"time"

	"github.com/liken-sh/liken/astrophotography-operator/coordinates"
	platesolver "github.com/liken-sh/liken/celestial/plate-solver/client"
)

// maxRequest is the largest request body that a solve accepts. It is
// plate-solver's own limit for a question.
const maxRequest = 1 << 20

// readyTimeout is how long a request for the catalog waits. plate-solver
// answers it at once, also while it solves a frame. It is shorter than the
// timeout of the readiness probe, so the kubelet's Event has the reason.
const readyTimeout = 3 * time.Second

// Server serves the solver's HTTP paths.
type Server struct {
	platesolver *platesolver.Client
	logs        io.Writer
}

// NewServer returns a Server that asks plate-solver through client, and
// logs each solve to logs.
func NewServer(client *platesolver.Client, logs io.Writer) *Server {
	return &Server{platesolver: client, logs: logs}
}

func (s *Server) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	switch {
	case r.URL.Path == PathCatalog && r.Method == http.MethodGet:
		catalog, err := s.catalog(r.Context())
		reply(w, catalog, err)
	case r.URL.Path == PathSolve && r.Method == http.MethodPost:
		s.serveSolve(w, r)
	case r.URL.Path == PathCatalog || r.URL.Path == PathSolve:
		http.Error(w, r.Method+" is not allowed on "+r.URL.Path, http.StatusMethodNotAllowed)
	default:
		http.NotFound(w, r)
	}
}

func (s *Server) catalog(ctx context.Context) (Catalog, error) {
	ctx, cancel := context.WithTimeout(ctx, readyTimeout)
	defer cancel()
	ready, err := s.platesolver.Ready(ctx)
	if err != nil {
		return Catalog{}, err
	}
	if ready.Catalog == nil {
		return Catalog{}, errors.New("plate-solver runs without a star catalog")
	}
	return Catalog{
		Release:           ready.Catalog.Release,
		LimitingMagnitude: ready.Catalog.LimitingMagnitude,
		Stars:             int64(ready.Catalog.Stars),
	}, nil
}

func (s *Server) serveSolve(w http.ResponseWriter, r *http.Request) {
	var request SolveRequest
	if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, maxRequest)).Decode(&request); err != nil {
		http.Error(w, "reading the request: "+err.Error(), http.StatusBadRequest)
		return
	}
	started := time.Now()
	response, err := s.solve(r.Context(), request)
	fmt.Fprintf(s.logs, "searched for %d stars within %g degrees of %.4f, %.4f for %s: %s\n",
		len(request.Stars), request.Radius, request.Center.RA, request.Center.Dec, time.Since(started).Round(time.Millisecond), outcome(response, err))
	reply(w, response, err)
}

func (s *Server) solve(ctx context.Context, request SolveRequest) (SolveResponse, error) {
	answer, err := s.platesolver.Solve(ctx, platesolver.SolveQuestion{
		Width: request.Width, Height: request.Height, Stars: request.Stars,
		RADegrees: request.Center.RA, DecDegrees: request.Center.Dec, RadiusDegrees: request.Radius,
		ScaleLow: request.ScaleLow, ScaleHigh: request.ScaleHigh, Time: request.Time,
	})
	if err != nil {
		return SolveResponse{}, err
	}
	if answer.Solution == nil {
		return SolveResponse{Reason: answer.Reason, LimitReached: answer.LimitReached}, nil
	}
	return SolveResponse{
		Solved: true,
		Center: &coordinates.Position{RA: answer.RADegrees, Dec: answer.DecDegrees},
		Scale:  answer.Scale, Rotation: answer.RotationDegrees, Parity: answer.Parity, Matched: answer.Matched,
	}, nil
}

// outcome returns the result of a solve as its log line writes it.
func outcome(response SolveResponse, err error) string {
	switch {
	case err != nil:
		return err.Error()
	case !response.Solved:
		return "no solution: " + response.Reason
	}
	return fmt.Sprintf("the frame points at %.4f, %.4f, with %d stars of the catalog", response.Center.RA, response.Center.Dec, response.Matched)
}

// reply writes body as JSON, or, when err is not nil, an HTTP error with
// the status that err maps to.
func reply(w http.ResponseWriter, body any, err error) {
	var refused *platesolver.RefusedError
	switch {
	case errors.Is(err, platesolver.ErrNoAnswer):
		http.Error(w, err.Error(), http.StatusServiceUnavailable)
	case errors.As(err, &refused):
		http.Error(w, err.Error(), http.StatusBadRequest)
	case err != nil:
		http.Error(w, err.Error(), http.StatusInternalServerError)
	default:
		w.Header().Set("Content-Type", "application/json")
		// A write that fails means that the client went away, and the
		// server can do nothing about that.
		_ = json.NewEncoder(w).Encode(body)
	}
}
