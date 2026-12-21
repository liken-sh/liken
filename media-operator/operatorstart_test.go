//go:build !pod

package main

import (
	"context"
	"errors"
	"net/http"
	"strings"
	"testing"
	"testing/synctest"
	"time"

	"github.com/liken-sh/liken/kubernetes/election/electiontest"
	"k8s.io/client-go/dynamic"
	"k8s.io/client-go/rest"
)

// Run a full term. The election and watches have separate servers so a
// watch failure leaves the Lease available for the operator to release.
type operatorTerm struct {
	*operator
	leader     *leadership
	lease      *electiontest.Server
	server     *collectionServer
	watch      func() (dynamic.Interface, error)
	brokerPeer *fakeBroker
}

func startTerm(t *testing.T) *operatorTerm {
	t.Helper()
	t.Setenv(podNamespaceVariable, testLeaseNamespace)
	t.Setenv(podNameVariable, "media-operator-a")
	t.Setenv(topicBaseVariable, "")
	lease := electiontest.New(leaseName, testLeaseNamespace)
	cfg := lease.Config(t)
	stop, cancel := context.WithTimeout(t.Context(), time.Minute)
	defer cancel()
	leader, err := takeLease(stop, func() (*rest.Config, error) { return cfg, nil })
	mustSucceed(t, err)
	t.Cleanup(leader.StepDown)
	cluster := newFakeCluster()
	cluster.remotes["sofa"] = houseRemote("")
	server := servedCluster(t, cluster)
	client := leader.guard(testAPIClient(t, cluster.events.Around(cluster.handler(t))))
	media := newOperator(client, companionImages{}, testBroker, newMediaMetrics("test"))
	peer := podBroker(t, media.bus)
	watch := testWatcher(t, server.handler())
	return &operatorTerm{media, leader, lease, server, func() (dynamic.Interface, error) { return watch, nil }, peer}
}

func TestLeaderReadsRetainedTopicsAndStopsTheBusBeforeReleasingItsLease(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		term := startTerm(t)
		stop, cancel := context.WithTimeout(t.Context(), time.Minute)
		defer cancel()
		done := make(chan error, 1)
		go func() { done <- term.run(stop, term.leader, term.watch) }()
		for range busFilters(defaultTopicBase) {
			waitForString(t, term.brokerPeer.subs)
		}
		mustMatch(t, term.lease.Holder(), term.leader.Identity())
		term.brokerPeer.push(remoteAvailabilityTopic(defaultTopicBase, "house", "sofa"), []byte(availabilityOnline))
		term.brokerPeer.push(remoteCodesTopic(defaultTopicBase, "house", "sofa"), []byte(`{"keys":[1]}`))
		synctest.Wait()
		codes, ok := term.codes.codesFor(controllerKey("house", "sofa"))
		mustMatch(t, ok, true)
		mustMatchAll(t, codes.Keys, []uint16{1})

		cancel()
		synctest.Wait()
		select {
		case err := <-done:
			mustSucceed(t, err)
		default:
			t.Fatal("operator still running after shutdown")
		}
		mustMatch(t, term.bus.Connected(), false)
		mustMatch(t, term.lease.Holder(), "")
	})
}

func TestLeaderReleasesLeaseWhenItCannotStartWatches(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		term := startTerm(t)
		broken := errors.New("no cluster credentials")
		err := term.run(t.Context(), term.leader, func() (dynamic.Interface, error) { return nil, broken })
		mustMatch(t, errors.Is(err, broken), true)
		mustMatch(t, term.lease.Holder(), "")
	})
}

func TestLeaderReleasesLeaseWhenTheInitialListFails(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		term := startTerm(t)
		term.server.collections[collectionPath(peripheralResource)].status = http.StatusForbidden
		err := term.run(t.Context(), term.leader, term.watch)
		mustFail(t, err)
		mustMatch(t, strings.Contains(err.Error(), kindPeripheral), true)
		mustMatch(t, term.lease.Holder(), "")
	})
}

func TestShutdownDuringInitialListReleasesLeaseWithoutAnError(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		term := startTerm(t)
		term.server.collections[collectionPath(peripheralResource)].status = http.StatusForbidden
		stop, cancel := context.WithTimeout(t.Context(), time.Second)
		defer cancel()
		mustSucceed(t, term.run(stop, term.leader, term.watch))
		mustMatch(t, term.lease.Holder(), "")
	})
}

func TestElectionNeedsAnIdentityAndClusterCredentials(t *testing.T) {
	broken := errors.New("invalid config")
	for _, tc := range []struct{ name, namespace, pod, reason string }{
		{"namespace", "", "pod", podNamespaceVariable},
		{"name", "system", "", podNameVariable},
		{"credentials", "system", "pod", broken.Error()},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Setenv(podNamespaceVariable, tc.namespace)
			t.Setenv(podNameVariable, tc.pod)
			_, err := takeLease(t.Context(), func() (*rest.Config, error) { return nil, broken })
			mustFail(t, err)
			mustMatch(t, strings.Contains(err.Error(), tc.reason), true)
		})
	}
}

func TestLeaderDropsTheNextVolumeStepBeforeItReleasesTheLease(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		term := startTerm(t)
		engine, recorder := engineFor(providerLevel(45.5))
		term.levels = engine
		engine.press(enginePlayer, stepDown, "press", false)
		synctest.Wait()
		engine.press(enginePlayer, stepDown, "repeat", true)

		broken := errors.New("no cluster credentials")
		err := term.run(t.Context(), term.leader, func() (dynamic.Interface, error) { return nil, broken })
		mustMatch(t, errors.Is(err, broken), true)
		mustMatch(t, term.lease.Holder(), "")
		time.Sleep(volumePacing)
		synctest.Wait()
		mustMatchAll(t, recorder.written(), []string{"room 45"})
	})
}
