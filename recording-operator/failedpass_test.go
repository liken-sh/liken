package main

import (
	"testing"
	"testing/synctest"
	"time"
)

// A pass that fails runs again after half a minute.
func TestAWriteThatFailsForAnHourIsLoggedOnce(t *testing.T) {
	t.Parallel()
	synctest.Test(t, func(t *testing.T) {
		w := newWorld(t)
		w.api.change(func(a *fakeAPI) { a.refusals = 1 << 30 })
		w.arm(t)
		w.wait(time.Hour - time.Minute)
		if lines := w.passes.Lines(); len(lines) != 1 {
			t.Errorf("logged %d failures in an hour, want one: %q", len(lines), lines[:min(3, len(lines))])
		}
	})
}
