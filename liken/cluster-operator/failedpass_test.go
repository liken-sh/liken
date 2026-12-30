package main

import (
	"context"
	"net/http"
	"strings"
	"testing"
	"testing/synctest"
	"time"

	"github.com/liken-sh/liken/kubernetes/apiservertest"
	"github.com/liken-sh/liken/kubernetes/failurelog"
	"github.com/liken-sh/liken/liken/api"
	"github.com/liken-sh/liken/liken/machine"
	"github.com/liken-sh/liken/liken/metrics"
)

// readOnly refuses every write, as an API server does for an operator whose
// ClusterRole is from an older release.
func readOnly(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodGet {
			http.Error(w, "the write is forbidden", http.StatusForbidden)
			return
		}
		next.ServeHTTP(w, r)
	})
}

// A pass runs every ten seconds and tries each write again.
func TestAPassThatFailsForAnHourIsLoggedOnce(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		client, watcher := fleetClients(t, readOnly(newFleetAPI(time.Now())))
		stop, cancel := context.WithCancel(t.Context())
		o := metrics.NewOperator(component, machine.Version, []string{clusterKind}, watchKinds)
		wakes := make(chan struct{}, 1)
		fleet := watchFleet(stop, watcher, client, func() {}, func(string) {})
		log := &apiservertest.Log{}
		fleet.failures = failurelog.Lines(component, failurelog.To(log))
		ticker := time.NewTicker(10 * time.Second)
		defer ticker.Stop()
		done := make(chan struct{})
		go func() {
			defer close(done)
			operate(stop, fleet, wakes, ticker.C, o, newClusterMetrics(o))
		}()

		time.Sleep(55 * time.Minute)
		cancel()
		<-done

		for _, failure := range []string{
			"writing the status of Cluster lab",
			"writing the Lost phase to Machine node-1",
			"writing the Lost phase to Machine node-2",
		} {
			if lines := log.About(failure); len(lines) != 1 {
				t.Errorf("logged %q %d times in 55 minutes, want once", failure, len(lines))
			}
		}
		if lines := log.Lines(); len(lines) != 3 {
			t.Errorf("logged %d lines, want one for each failure:\n%q", len(lines), lines)
		}
	})
}

// Only one pass in six checks the Flux controllers. The passes between two
// checks must not count as passes that work.
func TestFluxControllersThatCannotBeCreatedAreLoggedOnce(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		log := &apiservertest.Log{}
		fleet := &fleetReader{
			client:   testClient(t, readOnly(http.NotFoundHandler())),
			failures: failurelog.Lines(component, failurelog.To(log)),
		}
		probe := &fluxProbe{}
		for start := time.Now(); time.Since(start) < 55*time.Minute; time.Sleep(10 * time.Second) {
			ensureFluxControllers(fleet, fluxCluster(), testFluxSeed, probe, time.Now())
			fleet.failureLog().Done()
		}
		if lines := log.Lines(); len(lines) != 3 {
			t.Errorf("logged %d lines, want one for each of the three objects:\n%q", len(lines), lines)
		}
	})
}

// Kubernetes needs some time to delete an object that has another controller's
// finalizer. The FluxTeardown condition and its Event say what the teardown
// waits for.
func TestAWaitOfTheFluxTeardownIsNoFailure(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		fleet := &fleetAPI{clusterDoc: retractedCluster()}
		objects := fleet.handler()
		flux := &fluxRemovalAPI{finalizers: []string{"example.com/retain"}}
		reads, _ := recordingReader(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			if strings.Contains(r.URL.Path, "flux-system") || r.Method == http.MethodDelete {
				flux.ServeHTTP(w, r)
				return
			}
			objects.ServeHTTP(w, r)
		}))
		log := &apiservertest.Log{}
		reads.failures = failurelog.Lines(component, failurelog.To(log))
		cm, _ := fleetMetrics(t)
		passes := func(minutes int) {
			for range 6 * minutes {
				if err := reconcileFleet(reads, retractedCluster(), "", &fluxProbe{}, &overduePodReports{}, cm, time.Now()); err != nil {
					t.Fatalf("reconciling the fleet: %v", err)
				}
				reads.failureLog().Done()
				time.Sleep(10 * time.Second)
			}
		}
		passes(5)
		if waiting := api.FindCondition(fleet.clusterStatus.Status.Conditions, fluxTeardownCondition); waiting == nil || waiting.Reason != fluxFinalizersPending {
			t.Fatalf("the condition is %+v, want FluxFinalizersPending", waiting)
		}
		flux.syncGone = true
		passes(3)
		if !flux.namespaceGone {
			t.Error("the teardown did not finish")
		}
		if lines := append(log.About("Flux teardown"), log.About("works again")...); len(lines) != 0 {
			t.Errorf("a teardown without a failure logged %q, want no line", lines)
		}
	})
}
