package main

import (
	"log/slog"
	"testing"
	"testing/synctest"
	"time"

	"github.com/liken-sh/liken/kubernetes/apiservertest"
)

// The retries of a pass go on for as long as the API server refuses its write.
func TestAPassThatFailsForAnHourIsLoggedOnce(t *testing.T) {
	log, before := &apiservertest.Log{}, slog.Default()
	slog.SetDefault(slog.New(slog.NewTextHandler(log, nil)))
	t.Cleanup(func() { slog.SetDefault(before) })
	synctest.Test(t, func(t *testing.T) {
		a, server := newControl(t, example(), node("a", "x"))
		a.refused.Store("deployments")
		a.start(t, t.Context(), server)
		time.Sleep(55 * time.Minute)
		a.refused.Store("")
		time.Sleep(5 * time.Minute)
		if lines := log.About("Reconciling databases"); len(lines) != 2 {
			t.Errorf("the log has %q, want a line for the first failure and one for the pass that works", lines)
		}
	})
}
