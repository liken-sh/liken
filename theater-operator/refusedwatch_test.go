package main

import (
	"testing"
	"testing/synctest"
)

// No Theater gets a status until the operator may read the Televisions.
func TestARefusedWatchIsLoggedOnceAndTheOperatorGoesOn(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		w := studio(t)
		refusal := w.server.Refuse("televisions")
		w.start()
		refusal.Outlast(t, w.log, func() bool { return w.get(roomKey, "status.conditions") != nil })
	})
}
