package main

import (
	"context"
	"errors"
	"io"
	"net"
	"net/http"
	"testing"

	"github.com/liken-sh/liken/astrophotography-operator/outbox"
	"github.com/liken-sh/liken/astrophotography-operator/solver"
)

// The answer to a catalog that no plate-solver has is a 503, which shows
// that the mode serves. A dial of the in-memory listener waits until then,
// so the test needs no other wait.
func TestEachModeServesUntilItsContextEnds(t *testing.T) {
	cases := []struct {
		mode   string
		args   []string
		path   string
		status int
	}{
		{"solver", []string{"--plate-solver", "/nonexistent.sock"}, solver.PathCatalog, http.StatusServiceUnavailable},
		{"outbox", []string{"--outbox", t.TempDir()}, outbox.PathOutbox, http.StatusOK},
	}
	for _, c := range cases {
		t.Run(c.mode, func(t *testing.T) {
			client := listenInMemory(t)
			ctx, cancel := context.WithCancel(t.Context())
			done := make(chan error)
			go func() { done <- modes[c.mode](ctx, c.args, io.Discard) }()
			response, err := client.Get("http://127.0.0.1:8080" + c.path)
			if err != nil {
				t.Fatalf("requesting %s from the %s mode: %v", c.path, c.mode, err)
			}
			_ = response.Body.Close()
			cancel()
			if err := <-done; err != nil || response.StatusCode != c.status {
				t.Errorf("the %s mode responded %d and ended with %v, want %d and a clean stop", c.mode, response.StatusCode, err, c.status)
			}
		})
	}
}

func TestAModeThatCannotStartReturnsAnError(t *testing.T) {
	cases := []struct {
		name string
		mode string
		args []string
	}{
		{"a solver flag it does not take", "solver", []string{"--no-such-flag"}},
		{"a solver argument", "solver", []string{"extra"}},
		{"an outbox flag it does not take", "outbox", []string{"--no-such-flag"}},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			if err := modes[c.mode](t.Context(), c.args, io.Discard); err == nil {
				t.Errorf("%s returned no error, want one", c.name)
			}
		})
	}
}

// A port that is already in use fails the start, so the pod restarts.
func TestAModeWhosePortIsInUseFails(t *testing.T) {
	restore := listen
	listen = func(string, string) (net.Listener, error) { return nil, errors.New("address already in use") }
	t.Cleanup(func() { listen = restore })
	cases := []struct {
		name  string
		serve func(t *testing.T) error
	}{
		{"a handler", func(t *testing.T) error { return serveMode(t.Context(), ":8080", http.NotFoundHandler()) }},
		{"the solver", func(t *testing.T) error {
			return modes["solver"](t.Context(), nil, io.Discard)
		}},
		{"the outbox pod", func(t *testing.T) error {
			return modes["outbox"](t.Context(), []string{"--outbox", t.TempDir()}, io.Discard)
		}},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			if err := c.serve(t); err == nil {
				t.Errorf("%s returned no error, want the listen error", c.name)
			}
		})
	}
}
