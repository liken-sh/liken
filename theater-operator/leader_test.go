package main

import (
	"context"
	"testing"
	"testing/synctest"
	"time"

	"github.com/liken-sh/liken/kubernetes/election/electiontest"
	"k8s.io/client-go/rest"
)

func TestOperatorNeedsPodIdentity(t *testing.T) {
	if err := run(t.Context(), nil, &rest.Config{Host: "https://example.org"}, "", ""); err == nil {
		t.Fatal("started without POD_NAME or POD_NAMESPACE")
	}
}

func TestOperatorNeedsClusterConfiguration(t *testing.T) {
	t.Setenv("KUBERNETES_SERVICE_HOST", "")
	if err := operate(t.Context()); err == nil {
		t.Fatal("started outside Kubernetes")
	}
}

func TestInvalidHostDoesNotStartElection(t *testing.T) {
	if err := run(t.Context(), nil, &rest.Config{Host: "https://%"}, "liken-system", "pod"); err == nil {
		t.Fatal("started with an invalid API server URL")
	}
}

func TestWaitingReplicaCanStopWithoutTakingTheLease(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		lease := electiontest.New("theater-operator", "liken-system")
		lease.HoldAs("another")
		ctx, cancel := context.WithTimeout(t.Context(), time.Second)
		defer cancel()
		if err := run(ctx, nil, lease.Config(t), "liken-system", "waiting"); err != nil {
			t.Fatal(err)
		}
		if got := lease.Holder(); got != "another" {
			t.Fatalf("holder %q, want another", got)
		}
	})
}
