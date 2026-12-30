package main

import (
	"testing"
	"testing/synctest"

	"github.com/liken-sh/liken/studio-operator/studio"
)

// No Mixer gets a status until the operator may read them.
func TestARefusedWatchIsLoggedOnceAndTheOperatorGoesOn(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		w := newWorld(t)
		w.api.put(studio.MixersPath, rackMixer())
		refusal := w.api.server.Refuse("mixers")
		w.run(t)
		refusal.Outlast(t, w.log, func() bool { return len(w.api.mixer(t, "rack").Status.Conditions) > 0 })
	})
}
