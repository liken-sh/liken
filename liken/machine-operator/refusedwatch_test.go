package main

import (
	"testing"
	"testing/synctest"

	"github.com/liken-sh/liken/kubernetes/apiservertest"
)

// An upgrade can bring the kind Disruption and this operator before the
// ClusterRole that has it.
func TestARefusedWatchIsLoggedOnceAndTheOperatorGoesOn(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		refusal := apiservertest.Refuse("disruptions")
		client, watcher := passClients(t, refusal.Around(newPassAPI()))
		ctx, log := apiservertest.CaptureLog(t)
		r := watchThisMachine(ctx, watcher, client, "node-1", "lab", func() {}, func(string) {})
		refusal.Outlast(t, log, r.disruptions.Synced)
	})
}
