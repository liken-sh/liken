package main

import (
	"net/http"
	"testing"
	"testing/synctest"
	"time"
)

// The retries of a pass go on for as long as the API server refuses its write.
func TestAPassThatFailsForAnHourIsLoggedOnce(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		w := newWorld(t)
		w.putBroker(managedBroker("bus"))
		w.api.refuse("POST", statefulSetsStore, http.StatusForbidden)
		w.start(t)
		time.Sleep(55 * time.Minute)
		w.api.refuse("POST", statefulSetsStore, 0)
		time.Sleep(5 * time.Minute)
		if lines := w.passes.About("operator: "); len(lines) != 2 {
			t.Errorf("the log has %q, want a line for the first failure and one for the pass that works", lines)
		}
	})
}
