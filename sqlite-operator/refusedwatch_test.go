package main

import (
	"testing"
	"testing/synctest"

	"github.com/liken-sh/liken/kubernetes/apiservertest"
)

// No Database gets its keepers until the operator may read every kind.
func TestARefusedWatchIsLoggedOnceAndTheOperatorGoesOn(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		a, server := newControl(t, example(), node("a", "x"))
		refusal := server.Refuse("databasecopies")
		ctx, log := apiservertest.CaptureLog(t)
		a.start(t, ctx, server)
		refusal.Outlast(t, log, func() bool { return len(a.all("deployments")) > 0 })
	})
}
