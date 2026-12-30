package main

import (
	"testing"
	"testing/synctest"
)

// No upload starts until the operator may read the Firmwares.
func TestARefusedWatchIsLoggedOnceAndTheOperatorGoesOn(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		w := &world{api: startFakeAPI(t)}
		w.api.putFirmware(qhy5lii())
		w.api.publish("liken-1", bareChip("1-4.1.2", 12))
		refusal := w.api.server.Refuse("firmwares")
		w.run(t)
		refusal.Outlast(t, w.log, func() bool { return len(w.api.uploads(t)) == 1 })
	})
}
