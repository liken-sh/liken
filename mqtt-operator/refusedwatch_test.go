package main

import (
	"testing"
	"testing/synctest"
)

// The kind Bridge is newer than the kind Broker, and no Broker gets its
// StatefulSet until the operator may read both.
func TestARefusedWatchIsLoggedOnceAndTheOperatorGoesOn(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		w := newWorld(t)
		w.putBroker(managedBroker("bus"))
		refusal := w.api.server.Refuse("bridges")
		w.start(t)
		refusal.Outlast(t, w.log, func() bool {
			var statefulSet map[string]any
			return w.api.stored(t, statefulSetsStore, "media", "bus", &statefulSet)
		})
	})
}
