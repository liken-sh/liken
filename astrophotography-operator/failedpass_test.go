package main

import (
	"strings"
	"testing"
	"testing/synctest"
	"time"
)

// The retries of a loop go on for as long as the API server refuses its write.
func TestALoopThatFailsForAnHourIsLoggedOnce(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		w := startWorkloads(t, nil)
		w.api.refuse(true)
		w.api.put(solversPath, solverObject("lab", nil))
		// A retry runs at this instant. It finishes before the refusal ends, or
		// one of its two writes succeeds and the other is a new cause.
		synctest.Sleep(55 * time.Minute)
		w.api.refuse(false)
		time.Sleep(5 * time.Minute)
		if log := w.logs.String(); strings.Count(log, "the Solver loop: ") != 2 {
			t.Errorf("the log is %q, want a line for the first failure and one for the pass that works", log)
		}
	})
}
