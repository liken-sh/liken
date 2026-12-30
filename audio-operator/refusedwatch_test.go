package main

import (
	"testing"
	"testing/synctest"

	"github.com/liken-sh/liken/kubernetes/apiservertest"
)

// Without the permission no pass reads the Sinks from the watch.
func TestARefusedWatchIsLoggedOnceAndTheOperatorGoesOn(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		sinks := newWatchServer(SinksPath, EndpointAPIVersion, SinkKind, []string{`[]`})
		sources := newWatchServer(SourcesPath, EndpointAPIVersion, SourceKind, []string{`[]`})
		refusal := apiservertest.Refuse("sinks")
		ctx, log := apiservertest.CaptureLog(t)
		held := watchEndpoints(ctx, testWatcher(t, refusal.Around(serveCollections(t, nil, sinks, sources))),
			"liken-1", func() {}, func() {}, nil)
		refusal.Outlast(t, log, held.sinks.View.Ready)
	})
}
