package main

import (
	"testing"
	"testing/synctest"

	"github.com/liken-sh/liken/kubernetes/apiservertest"
)

// The kind Layout came later than the kind Display, so an upgrade adds it to
// the ClusterRole.
func TestARefusedWatchIsLoggedOnceAndTheOperatorGoesOn(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		store := newObjectStore(t, LayoutsPath, DisplayAPIVersion, "Layout")
		refusal := store.server.Refuse("layouts")
		ctx, log := apiservertest.CaptureLog(t)
		wakes := make(chan struct{}, 1)
		openLayouts(ctx, store.watcher(), func() { wakes <- struct{}{} }, nil)
		refusal.Outlast(t, log, func() bool { return woke(wakes) })
	})
}
