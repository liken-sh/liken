package main

// These tests run a whole copy of the operator, from the election to
// the release of the Lease, against the fake API server and the fake
// Lease server from electiontest.

import (
	"context"
	"encoding/json"
	"io"
	"net"
	"strings"
	"testing"
	"testing/synctest"
	"time"

	appsv1 "k8s.io/api/apps/v1"
	corev1 "k8s.io/api/core/v1"
	"k8s.io/apimachinery/pkg/api/equality"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/client-go/dynamic"

	"github.com/liken-sh/liken/kubernetes/apiclient"
	"github.com/liken-sh/liken/kubernetes/apiservertest"
	"github.com/liken-sh/liken/kubernetes/election/electiontest"
)

const (
	operatorPod = "mqtt-operator-0_1a2b3c4d"
	anotherCopy = "mqtt-operator-1_0a0b0c0d"
)

// startProcess runs the operator as operatorPod, from the image, until
// the test ends, and returns a function that stops it and answers what
// operate returned.
func startProcess(t *testing.T, api *fakeAPI, lease *electiontest.Server, image string) func() error {
	t.Helper()
	api.put(podsStore, corev1.Pod{
		TypeMeta:   metav1.TypeMeta{APIVersion: "v1", Kind: "Pod"},
		ObjectMeta: metav1.ObjectMeta{Name: operatorPod, Namespace: operatorNamespace},
		Spec:       corev1.PodSpec{Containers: []corev1.Container{{Name: "operator", Image: image}}},
	})
	watcher, err := dynamic.NewForConfig(api.server.Config())
	if err != nil {
		t.Fatalf("creating the dynamic client: %v", err)
	}
	ctx, cancel := context.WithCancel(t.Context())
	done := make(chan error, 1)
	p := process{
		client:    apiclient.New(apiservertest.Host, api.server.Client(), "").WithWaitContext(ctx),
		watcher:   watcher,
		lease:     lease.Config(t),
		dial:      (&pipeNetwork{brokers: map[string]func(net.Conn){}, dials: map[string]int{}}).dial,
		settings:  testSettings(),
		pod:       operatorPod,
		namespace: operatorNamespace,
		report:    func(line string) { t.Log(line) },
		log:       io.Discard,
		exit:      func(code int) { t.Errorf("the process exited with code %d", code) },
	}
	go func() { done <- p.operate(ctx) }()
	var result error
	stopped := false
	stop := func() error {
		if !stopped {
			cancel()
			result, stopped = <-done, true
		}
		return result
	}
	t.Cleanup(func() { stop() })
	return stop
}

func TestAWaitingCopyWritesNothingAndLeavesTheLease(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		api := startFakeAPI(t)
		lease := electiontest.New(leaseName, operatorNamespace)
		lease.HoldAs(anotherCopy)
		stop := startProcess(t, api, lease, "ghcr.io/liken-sh/mqtt-operator:2026.12.04-001")
		time.Sleep(20 * time.Second)
		synctest.Wait()

		if err := stop(); err != nil {
			t.Errorf("the waiting copy returned %v, want nil", err)
		}
		if got := len(api.all(secretsStore)); got != 0 {
			t.Errorf("the waiting copy wrote %d Secrets, want none", got)
		}
		if got := lease.Holder(); got != anotherCopy {
			t.Errorf("the Lease names %q, want %q", got, anotherCopy)
		}
	})
}

// leadOnce runs a copy of the operator from the image until it has
// written the StatefulSet of the Broker bus, stops it, and answers the
// pod template of that StatefulSet.
func leadOnce(t *testing.T, api *fakeAPI, lease *electiontest.Server, image string) corev1.PodTemplateSpec {
	t.Helper()
	stop := startProcess(t, api, lease, image)
	time.Sleep(time.Second)
	synctest.Wait()
	b := managedBroker("bus")
	b.APIVersion, b.Kind = brokerAPIVersion, brokerKind
	api.put(brokersStore, b)
	time.Sleep(time.Second)
	synctest.Wait()

	if !strings.HasPrefix(lease.Holder(), operatorPod+"_") {
		t.Errorf("the Lease names %q, want the copy from %s", lease.Holder(), image)
	}
	var statefulSet appsv1.StatefulSet
	if !api.stored(t, statefulSetsStore, "media", "bus", &statefulSet) {
		t.Fatalf("the copy from %s wrote no StatefulSet for the Broker bus", image)
	}
	if err := stop(); err != nil {
		t.Errorf("the copy from %s returned %v, want nil", image, err)
	}
	if got := lease.Holder(); got != "" {
		t.Errorf("the Lease names %q after the shutdown of the copy from %s, want no holder", got, image)
	}
	return statefulSet.Spec.Template
}

// toJSON answers the value as indented JSON, for a failure message.
func toJSON(t *testing.T, value any) string {
	t.Helper()
	body, err := json.MarshalIndent(value, "", "  ")
	if err != nil {
		t.Fatalf("encoding %T: %v", value, err)
	}
	return string(body)
}

// The StatefulSet of a Broker has one replica, and it stops the old pod
// before it starts the new one, so each change to its pod template stops the broker, and its clients
// lose the retained messages. A new release of the operator must not
// change the template, so a release does not stop every broker.
func TestANewReleaseOfTheOperatorKeepsEachBrokersPod(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		api := startFakeAPI(t)
		lease := electiontest.New(leaseName, operatorNamespace)
		before := leadOnce(t, api, lease, "ghcr.io/liken-sh/mqtt-operator:2026.12.01-001")
		after := leadOnce(t, api, lease, "ghcr.io/liken-sh/mqtt-operator:2026.12.04-001")

		if !equality.Semantic.DeepEqual(before, after) {
			t.Errorf("the new release changed the broker's pod template from\n%s\nto\n%s", toJSON(t, before), toJSON(t, after))
		}
	})
}
