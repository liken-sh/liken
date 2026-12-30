package main

import (
	"sync/atomic"
	"testing"
	"testing/synctest"

	"github.com/liken-sh/liken/kubernetes/apiservertest"
)

// The first pass waits until the operator may read every kind.
func TestARefusedWatchIsLoggedOnceAndTheOperatorGoesOn(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		server := servedCluster(t, newFakeCluster())
		refusal := apiservertest.Refuse("remotes")
		ctx, log := apiservertest.CaptureLog(t)
		watcher, reader := testWatcher(t, refusal.Around(server.handler())), viewClient(t, server)
		var ready atomic.Bool
		go func() {
			_, err := watchCluster(ctx, ctx, watcher, reader, testBroker, make(chan struct{}, 1), nil)
			ready.Store(err == nil)
		}()
		refusal.Outlast(t, log, ready.Load)
	})
}
