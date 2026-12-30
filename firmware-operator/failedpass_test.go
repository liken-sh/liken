package main

import (
	"testing"
	"testing/synctest"
	"time"
)

// The retries of a pass go on for as long as the API server refuses its write.
func TestAPassThatFailsForAnHourIsLoggedOnce(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		w := &world{api: startFakeAPI(t)}
		w.api.putFirmware(qhy5lii())
		w.api.refuseStatusWrites(100)
		w.run(t)
		time.Sleep(55 * time.Minute)
		if lines := w.passes.Lines(); len(lines) != 2 {
			t.Errorf("the log has %q, want a line for the first failure and one for the pass that works", lines)
		}
	})
}
