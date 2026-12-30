package main

import (
	"testing"
	"testing/synctest"
	"time"

	"github.com/liken-sh/liken/kubernetes/apiservertest"
	"github.com/liken-sh/liken/liken/kubernetes"
)

// An upgrade can bring the kind Disruption and this operator before the
// ClusterRole that has it. The passes go on without the Disruptions.
func TestARefusedWatchIsLoggedOnceAndTheOperatorGoesOn(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		fleet := newFleetAPI(time.Now())
		refusal := apiservertest.Refuse("disruptions")
		client, watcher := fleetClients(t, refusal.Around(fleet))
		ctx, log := apiservertest.CaptureLog(t)
		r := watchFleet(ctx, watcher, client, func() {}, func(string) {})
		cm, _ := fleetMetrics(t)
		pass := func() error { return reconcile(r, "lab", newChannelPoller(), &fluxProbe{}, &overduePodReports{}, cm) }
		synctest.Wait()
		if err := pass(); err != nil {
			t.Errorf("a pass without the Disruptions: %v, want the rest of its work", err)
		}
		if lab, err := kubernetes.GetCluster(client, "lab"); err != nil || len(lab.Status.Conditions) == 0 {
			t.Errorf("the Cluster is %+v after the pass (%v), want conditions", lab, err)
		}
		refusal.Outlast(t, log, r.disruptionCache.Synced)
	})
}
