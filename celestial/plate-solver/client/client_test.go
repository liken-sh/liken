package client_test

import (
	"context"
	"errors"
	"fmt"
	"io"
	"math"
	"net"
	"net/http"
	"path/filepath"
	"strings"
	"testing"
	"testing/synctest"
	"time"

	"github.com/liken-sh/liken/celestial/plate-solver/client"
	"github.com/liken-sh/liken/celestial/plate-solver/client/clienttest"
)

var evening = time.Date(2026, 12, 21, 22, 0, 0, 0, time.FixedZone("EST", -5*3600))

func TestAServerThatIsNotThereGivesNoAnswer(t *testing.T) {
	down := clienttest.Start(t)
	down.SetDown(true)
	failing := clienttest.Start(t)
	failing.OnSolve(func(client.SolveQuestion) (client.SolveAnswer, error) {
		return client.SolveAnswer{}, errors.New("the search failed")
	})
	garbled := client.New(serve(t, "HTTP/1.1 200 OK\r\nContent-Length: 4\r\n\r\nnope"))
	cut := client.New(serve(t, "HTTP/1.1 200 OK\r\nContent-Length: 400\r\n\r\n{"))
	slow := client.New(serve(t, "HTTP/1.1 408 Request Timeout\r\nContent-Length: 0\r\n\r\n"))
	cases := []struct {
		name   string
		solver *client.Client
	}{
		{"no socket", client.New(client.Socket(filepath.Join(t.TempDir(), "plate-solver.sock")))},
		{"no process on the socket", down.Client()},
		{"a server that fails", failing.Client()},
		{"an answer that is not JSON", garbled},
		{"an answer that ends early", cut},
		{"a question that arrived too slowly", slow},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			_, err := c.solver.Solve(t.Context(), client.SolveQuestion{Time: evening})
			var refused *client.RefusedError
			if !errors.Is(err, client.ErrNoAnswer) || errors.As(err, &refused) {
				t.Errorf("Solve = %v, want ErrNoAnswer and no RefusedError", err)
			}
		})
	}
}

// An answer without a field is not an answer with a zero in the field.
func TestAnAnswerNeedsEveryField(t *testing.T) {
	const solution = `"raDegrees": 1, "decDegrees": 2, "scale": 1, "rotationDegrees": 0, "parity": "positive", "matched": 20`
	solve := func(c *client.Client) error {
		_, err := c.Solve(t.Context(), client.SolveQuestion{Time: evening})
		return err
	}
	stars := func(c *client.Client) error {
		_, err := c.Stars(t.Context(), client.StarsQuestion{})
		return err
	}
	ready := func(c *client.Client) error {
		_, err := c.Ready(t.Context())
		return err
	}
	cases := []struct {
		name, answer string
		ask          func(*client.Client) error
		missing      string
	}{
		{"nothing", `{}`, solve, "solved"},
		{"a solution without its odds", `{"solved": true, ` + solution + `}`, solve, "logOdds"},
		{"a solution with a null", `{"solved": true, "raDegrees": null}`, solve, "raDegrees"},
		{"no reason", `{"solved": false, "limitReached": false}`, solve, "reason"},
		{"no word on the limit", `{"solved": false, "reason": "no match"}`, solve, "limitReached"},
		{"a star without a flux", `{"width": 9, "height": 9, "found": 1, "stars": [{"x": 1, "y": 1, "flux": 1}, {"x": 1, "y": 2}]}`, stars, "stars[1].flux"},
		{"no word on the width", `{"width": 9, "height": 9, "found": 0, "stars": []}`, stars, "medianFWHM"},
		{"no word on the catalog", `{"frames": true}`, ready, "catalog"},
		{"a catalog without its epoch", `{"frames": true, "catalog": {"release": "DR4"}}`, ready, "catalog.epoch"},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			response := fmt.Sprintf("HTTP/1.1 200 OK\r\nContent-Length: %d\r\n\r\n%s", len(c.answer), c.answer)
			err := c.ask(client.New(serve(t, response)))
			if want := "the answer has no " + c.missing + ","; !errors.Is(err, client.ErrNoAnswer) || !strings.Contains(err.Error(), want) {
				t.Errorf("the error is %v, want ErrNoAnswer and %q", err, want)
			}
		})
	}
}

// A program that finds a Solution points a mount with it.
func TestAnUnsolvedAnswerHasNoSolution(t *testing.T) {
	const text = `{"solved": false, "reason": "no match", "limitReached": false, "raDegrees": 1, "decDegrees": 2}`
	response := fmt.Sprintf("HTTP/1.1 200 OK\r\nContent-Length: %d\r\n\r\n%s", len(text), text)
	answer, err := client.New(serve(t, response)).Solve(t.Context(), client.SolveQuestion{Time: evening})
	if err != nil || answer.Solution != nil || answer.Reason != "no match" {
		t.Errorf("Solve = %+v, %v, want the reason and no solution", answer, err)
	}
}

// serve returns a Dial to a server that gives one response, whatever the
// request is.
func serve(t *testing.T, response string) client.Dial {
	return func(context.Context) (net.Conn, error) {
		near, far := net.Pipe()
		t.Cleanup(func() { _ = far.Close() })
		go func() {
			_, _ = far.Read(make([]byte, 4096))
			_, _ = far.Write([]byte(response))
			_ = far.Close()
		}()
		return near, nil
	}
}

func TestARefusalNamesTheQuestionAndTheField(t *testing.T) {
	server := clienttest.Start(t)
	server.OnSolve(func(q client.SolveQuestion) (client.SolveAnswer, error) {
		return client.SolveAnswer{}, clienttest.Refuse("decDegrees: %g is not from -90 to 90", q.DecDegrees)
	})
	cases := []struct {
		name string
		dec  float64
		want string
	}{
		{"by the server", 91, "plate-solver refused the question solve: decDegrees: 91 is not from -90 to 90"},
		{"of a number that JSON does not have", math.NaN(), "plate-solver refused the question solve: json: unsupported value: NaN"},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			_, err := server.Client().Solve(t.Context(), client.SolveQuestion{Time: evening, DecDegrees: c.dec})
			var refused *client.RefusedError
			if !errors.As(err, &refused) || errors.Is(err, client.ErrNoAnswer) || err.Error() != c.want {
				t.Errorf("Solve = %v, want a RefusedError %q", err, c.want)
			}
		})
	}
}

func TestAQuestionEndsWithItsContext(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		server := clienttest.Start(t)
		server.SetDelay(time.Hour)
		asked := time.Now()

		deadline, cancel := context.WithTimeout(t.Context(), time.Minute)
		defer cancel()
		_, late := server.Client().Stars(deadline, client.StarsQuestion{Frame: "a.fits"})
		waited := time.Since(asked)

		stopped, stop := context.WithCancelCause(t.Context())
		reason := errors.New("the reservation ended")
		time.AfterFunc(time.Second, func() { stop(reason) })
		_, canceled := server.Client().Stars(stopped, client.StarsQuestion{Frame: "a.fits"})

		if !errors.Is(late, client.ErrNoAnswer) || !errors.Is(late, context.DeadlineExceeded) || waited != time.Minute {
			t.Errorf("at the deadline, after %s, Stars = %v, want ErrNoAnswer and DeadlineExceeded after 1m0s", waited, late)
		}
		if !errors.Is(canceled, reason) || errors.Is(canceled, client.ErrNoAnswer) {
			t.Errorf("after the cancel, Stars = %v, want %v and no ErrNoAnswer", canceled, reason)
		}
	})
}

// A question reaches the server with its time in UTC, whatever zone the
// time has, and with a list of stars even when there are none.
func TestTheServerGetsUTCAndAList(t *testing.T) {
	var body string
	listener, err := net.Listen("unix", filepath.Join(t.TempDir(), "plate-solver.sock"))
	if err != nil {
		t.Fatalf("listening: %v", err)
	}
	server := &http.Server{Handler: http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		text, _ := io.ReadAll(r.Body)
		body = string(text)
		_, _ = w.Write([]byte(`{"solved": false, "reason": "no match", "limitReached": false}`))
	})}
	go func() { _ = server.Serve(listener) }()
	t.Cleanup(func() { _ = server.Close() })

	solver := client.New(client.Socket(listener.Addr().String()))
	if _, err := solver.Solve(t.Context(), client.SolveQuestion{Time: evening}); err != nil {
		t.Fatalf("Solve: %v", err)
	}
	for _, want := range []string{`"time":"2026-12-22T03:00:00Z"`, `"stars":[]`} {
		if !strings.Contains(body, want) {
			t.Errorf("the server got %s, want it to have %s", body, want)
		}
	}
}
