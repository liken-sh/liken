//go:build !pod

package main

import (
	"testing"
	"testing/synctest"

	"k8s.io/client-go/dynamic"

	"github.com/liken-sh/liken/kubernetes/apiclient"
	"github.com/liken-sh/liken/kubernetes/apiservertest"
)

// An operator without the permission to read an optional kind runs without it.
// A required kind ends the operator instead (watches.settle).
func TestARefusedWatchIsLoggedOnceAndTheOperatorGoesOn(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		server := newFakeCluster().start(t)
		refusal := server.Refuse("databases")
		client, err := dynamic.NewForConfig(server.Config())
		if err != nil {
			t.Fatalf("creating the dynamic client: %v", err)
		}
		ctx, log := apiservertest.CaptureLog(t)
		watched := startWatches(ctx, client, make(chan struct{}, 1), nil,
			apiclient.New(apiservertest.Host, server.Client(), ""), newObjectVersions())
		t.Cleanup(watched.wait)
		refusal.Outlast(t, log, watched.databases.read.Load)
	})
}
