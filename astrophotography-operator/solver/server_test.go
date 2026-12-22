package solver

import (
	"bytes"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"reflect"
	"strings"
	"testing"
	"time"

	"github.com/liken-sh/liken/astrophotography-operator/coordinates"
	platesolver "github.com/liken-sh/liken/celestial/plate-solver/client"
	"github.com/liken-sh/liken/celestial/plate-solver/client/clienttest"
)

func serve(s *Server, method, path string, body []byte) *httptest.ResponseRecorder {
	w := httptest.NewRecorder()
	s.ServeHTTP(w, httptest.NewRequest(method, path, bytes.NewReader(body)))
	return w
}

func post(t *testing.T, s *Server, request SolveRequest) *httptest.ResponseRecorder {
	t.Helper()
	body, err := json.Marshal(request)
	if err != nil {
		t.Fatalf("encoding the solve request: %v", err)
	}
	return serve(s, http.MethodPost, PathSolve, body)
}

func decode[T any](t *testing.T, response *httptest.ResponseRecorder) T {
	t.Helper()
	var out T
	if err := json.Unmarshal(response.Body.Bytes(), &out); err != nil || response.Code != http.StatusOK {
		t.Fatalf("the response is %d %q, want 200 with JSON: %v", response.Code, response.Body, err)
	}
	return out
}

// field is a question about a frame of the simulator.
var field = SolveRequest{
	Width: 1280, Height: 1024, Stars: []platesolver.Star{{X: 1, Y: 2, Flux: 3}},
	Center: coordinates.Position{RA: 120.3, Dec: 40.2}, Radius: 2, ScaleLow: 1.8, ScaleHigh: 2.2,
	Time: time.Date(2026, 12, 22, 3, 4, 5, 0, time.UTC),
}

func TestTheSolverAsksPlateSolverAndReturnsItsSolution(t *testing.T) {
	server := clienttest.Start(t)
	var asked platesolver.SolveQuestion
	server.OnSolve(func(q platesolver.SolveQuestion) (platesolver.SolveAnswer, error) {
		asked = q
		return clienttest.Answers().Solve, nil
	})
	var logs bytes.Buffer
	got := decode[SolveResponse](t, post(t, NewServer(server.Client(), &logs), field))
	want := platesolver.SolveQuestion{
		Width: 1280, Height: 1024, Stars: field.Stars, RADegrees: 120.3, DecDegrees: 40.2, RadiusDegrees: 2,
		ScaleLow: 1.8, ScaleHigh: 2.2, Time: field.Time,
	}
	if !reflect.DeepEqual(asked, want) {
		t.Errorf("plate-solver was asked %+v, want %+v", asked, want)
	}
	answer := clienttest.Answers().Solve
	if !got.Solved || got.Center == nil || *got.Center != (coordinates.Position{RA: answer.RADegrees, Dec: answer.DecDegrees}) ||
		got.Scale != answer.Scale || got.Rotation != answer.RotationDegrees || got.Parity != answer.Parity || got.Matched != answer.Matched {
		t.Errorf("the response is %+v, want the solution %+v", got, *answer.Solution)
	}
	if !strings.Contains(logs.String(), "searched for 1 stars within 2 degrees of 120.3000, 40.2000") {
		t.Errorf("the log is %q, want the stars, the radius, and the center", logs.String())
	}
}

func TestAFrameWithoutASolutionSaysWhy(t *testing.T) {
	cases := []struct {
		name  string
		limit bool
	}{
		{"nothing matches", false},
		{"the time ran out", true},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			server := clienttest.Start(t)
			server.OnSolve(func(platesolver.SolveQuestion) (platesolver.SolveAnswer, error) {
				answer := clienttest.Unsolved(c.name)
				answer.LimitReached = c.limit
				return answer, nil
			})
			got := decode[SolveResponse](t, post(t, NewServer(server.Client(), io.Discard), field))
			if want := (SolveResponse{Reason: c.name, LimitReached: c.limit}); got != want {
				t.Errorf("the response is %+v, want %+v", got, want)
			}
		})
	}
}

func TestTheSolverReportsItsCatalog(t *testing.T) {
	server := clienttest.Start(t)
	got := decode[Catalog](t, serve(NewServer(server.Client(), io.Discard), http.MethodGet, PathCatalog, nil))
	if want := (Catalog{Release: "DR4", LimitingMagnitude: 16, Stars: 12000}); got != want {
		t.Errorf("the catalog is %+v, want %+v", got, want)
	}
}

// 503 is the one status that the operator tries again.
func TestEachFailedRequestReturnsAnErrorStatusAndAReason(t *testing.T) {
	down := func(s *clienttest.Server) { s.SetDown(true) }
	question, err := json.Marshal(field)
	if err != nil {
		t.Fatal(err)
	}
	cases := []struct {
		name   string
		change func(*clienttest.Server)
		method string
		path   string
		body   []byte
		status int
	}{
		{"a GET of a solve", nil, http.MethodGet, PathSolve, nil, http.StatusMethodNotAllowed},
		{"a POST of the catalog", nil, http.MethodPost, PathCatalog, nil, http.StatusMethodNotAllowed},
		{"another path", nil, http.MethodGet, "/", nil, http.StatusNotFound},
		{"a body that is not JSON", nil, http.MethodPost, PathSolve, []byte("{"), http.StatusBadRequest},
		{"a question that plate-solver refuses", func(s *clienttest.Server) {
			s.OnSolve(func(platesolver.SolveQuestion) (platesolver.SolveAnswer, error) {
				return platesolver.SolveAnswer{}, clienttest.Refuse("scaleHigh: the frame is too wide")
			})
		}, http.MethodPost, PathSolve, question, http.StatusBadRequest},
		{"a solve that fails", func(s *clienttest.Server) {
			s.OnSolve(func(platesolver.SolveQuestion) (platesolver.SolveAnswer, error) {
				return platesolver.SolveAnswer{}, errors.New("the question was killed")
			})
		}, http.MethodPost, PathSolve, question, http.StatusServiceUnavailable},
		{"a solve without plate-solver", down, http.MethodPost, PathSolve, question, http.StatusServiceUnavailable},
		{"the catalog without plate-solver", down, http.MethodGet, PathCatalog, nil, http.StatusServiceUnavailable},
		{"a plate-solver without a catalog", func(s *clienttest.Server) {
			s.OnReady(func() (platesolver.ReadyAnswer, error) { return platesolver.ReadyAnswer{Frames: true}, nil })
		}, http.MethodGet, PathCatalog, nil, http.StatusInternalServerError},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			server := clienttest.Start(t)
			if c.change != nil {
				c.change(server)
			}
			reply := serve(NewServer(server.Client(), io.Discard), c.method, c.path, c.body)
			if reply.Code != c.status || strings.TrimSpace(reply.Body.String()) == "" {
				t.Errorf("the response is %d %q, want %d with a reason in the body", reply.Code, reply.Body, c.status)
			}
		})
	}
}
