package main

import (
	"strings"
	"testing"
	"testing/synctest"
	"time"
)

// The bound on the wait of a hand-off, read out of the environment,
// with the default for every value it cannot use.
func TestTheHandoffTimeoutComesOffTheEnvironment(t *testing.T) {
	cases := []struct {
		name string
		raw  string
		want time.Duration
	}{
		{name: "an empty value is the default", raw: "", want: defaultHandoffTimeout},
		{name: "a duration", raw: "45s", want: 45 * time.Second},
		{name: "an unreadable value is the default", raw: "soon", want: defaultHandoffTimeout},
		{name: "a negative value is the default", raw: "-1m", want: defaultHandoffTimeout},
	}
	for _, testCase := range cases {
		t.Run(testCase.name, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				if got := handoffTimeout(testCase.raw); got != testCase.want {
					t.Errorf("handoffTimeout(%q) = %s, want %s", testCase.raw, got, testCase.want)
				}
			})
		})
	}
}

// WaitForLog stands until the log holds this text.
func waitForLog(t *testing.T, log *syncLog, text string) {
	t.Helper()
	deadline := time.After(scanTestTimeout)
	for {
		if strings.Contains(log.String(), text) {
			return
		}
		select {
		case <-deadline:
			t.Fatalf("the log reads %q, want %q in it", log.String(), text)
		case <-time.After(time.Millisecond):
		}
	}
}

// A hand-off whose first write fails never waits, because there is
// no run for another machine to have.
func TestTheHandOffFailsWhereTheRunCannotBeWritten(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		catalog, agent := newSQLiteCatalog(t)
		agent.transactionsLeft = 1
		run := libraryRun{Worker: workerScan, Job: "scan-1", Finished: time.Unix(20, 0).UTC()}

		if err := handOff(t.Context(), catalog, "house/movies", run, nil, 10*time.Millisecond); err == nil {
			t.Error("the hand-off waited on a run it could not write")
		}
	})
}
