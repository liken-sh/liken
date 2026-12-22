package clienttest_test

import (
	"context"
	"errors"
	"net"
	"net/http"
	"reflect"
	"testing"
	"testing/synctest"
	"time"

	"github.com/liken-sh/liken/celestial/plate-solver/client"
	"github.com/liken-sh/liken/celestial/plate-solver/client/clienttest"
)

func TestWithoutAScriptTheAnswersComeFromTheFiles(t *testing.T) {
	solver, want := clienttest.Start(t).Client(), clienttest.Answers()
	ready, readyErr := solver.Ready(t.Context())
	stars, starsErr := solver.Stars(t.Context(), client.StarsQuestion{})
	solve, solveErr := solver.Solve(t.Context(), client.SolveQuestion{})
	if err := errors.Join(readyErr, starsErr, solveErr); err != nil {
		t.Fatal(err)
	}
	if got := (clienttest.Default{Ready: ready, Stars: stars, Solve: solve}); !reflect.DeepEqual(got, want) {
		t.Errorf("the answers are %+v, want %+v", got, want)
	}
}

func TestAScriptGetsTheQuestionAndGivesTheAnswer(t *testing.T) {
	server := clienttest.Start(t)
	var asked client.SolveQuestion
	server.OnSolve(func(q client.SolveQuestion) (client.SolveAnswer, error) {
		asked = q
		answer := clienttest.Unsolved("no stars of the catalog match")
		answer.LimitReached = true
		return answer, nil
	})
	server.OnStars(func(q client.StarsQuestion) (client.StarsAnswer, error) {
		return client.StarsAnswer{}, clienttest.Refuse("frame: %q does not exist", q.Frame)
	})
	server.OnReady(func() (client.ReadyAnswer, error) { return client.ReadyAnswer{Frames: true}, nil })
	solver := server.Client()

	question := client.SolveQuestion{
		Width: 100, Height: 80, Stars: []client.Star{{X: 1, Y: 2, Flux: 3}},
		RADegrees: 10, RadiusDegrees: 5, Time: time.Date(2026, 12, 22, 0, 0, 0, 0, time.UTC),
	}
	answer, err := solver.Solve(t.Context(), question)
	if err != nil || answer.Solved || answer.Solution != nil || answer.Reason != "no stars of the catalog match" || !answer.LimitReached {
		t.Errorf("Solve = %+v, %v, want an answer with no solution, at the limit", answer, err)
	}
	if !reflect.DeepEqual(asked, question) {
		t.Errorf("the script got %+v, want %+v", asked, question)
	}
	var refused *client.RefusedError
	if _, err := solver.Stars(t.Context(), client.StarsQuestion{Frame: "a.fits"}); !errors.As(err, &refused) || refused.Reason != `frame: "a.fits" does not exist` {
		t.Errorf("Stars = %v, want a RefusedError with the script's reason", err)
	}
	if ready, err := solver.Ready(t.Context()); err != nil || ready.Catalog != nil || !ready.Frames {
		t.Errorf("Ready = %+v, %v, want frames and no catalog", ready, err)
	}
}

func TestAFrameThatIsStillWrittenCanHaveAnAnswerLater(t *testing.T) {
	server := clienttest.Start(t)
	server.OnStars(func(q client.StarsQuestion) (client.StarsAnswer, error) {
		return client.StarsAnswer{}, clienttest.Unfinished("frame: %q: the file is truncated", q.Frame)
	})
	_, err := server.Client().Stars(t.Context(), client.StarsQuestion{Frame: "a.fits"})
	var refused *client.RefusedError
	if !errors.Is(err, client.ErrUnfinishedFrame) || !errors.Is(err, client.ErrNoAnswer) || errors.As(err, &refused) {
		t.Errorf("Stars = %v, want ErrUnfinishedFrame and ErrNoAnswer, and no RefusedError", err)
	}
}

// A frame without a width has a null, and not a zero that looks sharp.
func TestAFrameCanHaveNoWidth(t *testing.T) {
	server := clienttest.Start(t)
	server.OnStars(func(client.StarsQuestion) (client.StarsAnswer, error) {
		return client.StarsAnswer{Width: 9, Height: 9, Stars: []client.Star{}}, nil
	})
	if answer, err := server.Client().Stars(t.Context(), client.StarsQuestion{}); err != nil || answer.MedianFWHM != nil {
		t.Errorf("Stars = %+v, %v, want no width", answer, err)
	}
}

// A delay takes no real time in a bubble, and no goroutine of the fake or
// of the client is left when the bubble ends.
func TestADelayRunsOnTheClockOfABubble(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		server := clienttest.Start(t)
		server.SetDelay(time.Hour)
		asked := time.Now()
		_, err := server.Client().Ready(t.Context())
		if waited := time.Since(asked); err != nil || waited != time.Hour {
			t.Errorf("Ready = %v after %s, want nil after 1h0m0s", err, waited)
		}
	})
}

func TestTheFakeComesBackUp(t *testing.T) {
	server := clienttest.Start(t)
	solver := server.Client()
	server.SetDown(true)
	_, down := solver.Ready(t.Context())
	server.SetDown(false)
	_, up := solver.Ready(t.Context())
	if !errors.Is(down, client.ErrNoAnswer) || up != nil {
		t.Errorf("Ready = %v while down and %v after, want ErrNoAnswer and nil", down, up)
	}
}

func TestTheFakeRefusesWhatIsNotAQuestion(t *testing.T) {
	server := clienttest.Start(t)
	transport := &http.Transport{DisableKeepAlives: true, DialContext: func(ctx context.Context, _, _ string) (net.Conn, error) {
		return server.Dial(ctx)
	}}
	cases := []struct {
		name, path string
		want       int
	}{
		{"no such question", "/blind", http.StatusNotFound},
		{"no JSON", "/solve", http.StatusBadRequest},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			response, err := (&http.Client{Transport: transport}).Post("http://plate-solver"+c.path, "application/json", http.NoBody)
			if err != nil {
				t.Fatal(err)
			}
			_ = response.Body.Close()
			if response.StatusCode != c.want {
				t.Errorf("the status is %d, want %d", response.StatusCode, c.want)
			}
		})
	}
}
