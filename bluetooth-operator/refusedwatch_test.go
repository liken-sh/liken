package main

import (
	"testing"
	"testing/synctest"

	"github.com/liken-sh/liken/kubernetes/apiservertest"
)

// The first read of the Adapters wakes the loop, and it waits for the
// permission.
func TestARefusedWatchIsLoggedOnceAndTheOperatorGoesOn(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		adapters := newWatchServer(adaptersPath(), "AdapterList", []string{"[]"})
		peripherals := newWatchServer(peripheralsPath(), "PeripheralList", []string{"[]"})
		refusal := apiservertest.Refuse("adapters")
		ctx, log := apiservertest.CaptureLog(t)
		watch := watchEdits(ctx, testWatcher(t, refusal.Around(editServers(t, adapters, peripherals))), "node-1")
		t.Cleanup(func() {
			for range watch.wakes() {
			}
		})
		refusal.Outlast(t, log, watch.adapters.Ready)
	})
}
