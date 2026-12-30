package main

import (
	"net/http"
	"testing"
	"testing/synctest"

	"github.com/liken-sh/liken/kubernetes/apiservertest"
)

// No Television exists for the TV on a bus until the operator may read the
// Televisions.
func TestARefusedWatchIsLoggedOnceAndTheOperatorGoesOn(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		api := startCECAPI(t)
		api.putBus(scannedBus("den", tvDevice))
		refusal := apiservertest.Refuse("televisions")
		api.client = testAPIClient(t, refusal.Around(http.HandlerFunc(api.handle)))
		ctx, log := apiservertest.CaptureLog(t)
		done := make(chan struct{})
		go func() {
			defer close(done)
			newCECBusController(api.client, testNamespace).run(ctx, newMetrics("test"))
		}()
		t.Cleanup(func() { <-done })
		refusal.Outlast(t, log, func() bool {
			_, found := api.television("den")
			return found
		})
	})
}
