package main

import (
	"strings"
	"testing"
	"testing/synctest"
	"time"
)

// The status writer tries again each second for as long as the API server
// refuses its writes.
func TestAStatusThatFailsForThreeMinutesIsLoggedOnce(t *testing.T) {
	t.Parallel()
	synctest.Test(t, func(t *testing.T) {
		w := startWorld(t)
		w.api.refuseStatus(1 << 30)
		w.reserve("east-tonight", map[string]any{"telescope": "east", "holder": "desktop"})
		time.Sleep(3 * time.Minute)
		w.api.refuseStatus(0)
		time.Sleep(2 * time.Minute)
		if log := w.logs.String(); strings.Count(log, "writing the status of the Reservation east-tonight: ") != 1 || !strings.Contains(log, "writing the statuses works again") {
			t.Errorf("the log is %q, want a line for the first failure and one that says that the statuses are written again", log)
		}
	})
}
