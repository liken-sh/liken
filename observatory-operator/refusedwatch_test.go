package main

import (
	"testing"
	"testing/synctest"

	"github.com/liken-sh/liken/kubernetes/apiservertest"
)

// The operator starts no loop for a namespace until it may read every kind.
func TestARefusedWatchIsLoggedOnceAndTheOperatorGoesOn(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		var refusal *apiservertest.Refusal
		w := startWorldWith(t, func(w *world) { refusal = w.api.server.Refuse("jobs") })
		refusal.Outlast(t, w.log, func() bool { return w.n.operatorOf(testNamespace) != nil })
	})
}
