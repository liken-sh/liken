package main

// These tests run a whole copy of the operator, from the election to
// the release of the Lease, against the fake API server and the fake
// Lease server from electiontest.

import (
	"context"
	"io"
	"net"
	"strings"
	"testing"
	"testing/synctest"
	"time"

	appsv1 "k8s.io/api/apps/v1"
	corev1 "k8s.io/api/core/v1"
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

// startProcess runs the operator as operatorPod until the test ends,
// and returns a function that stops it and answers what operate
// returned.
func startProcess(t *testing.T, api *fakeAPI, lease *electiontest.Server) func() error {
	t.Helper()
	api.put(podsStore, corev1.Pod{
		TypeMeta:   metav1.TypeMeta{APIVersion: "v1", Kind: "Pod"},
		ObjectMeta: metav1.ObjectMeta{Name: operatorPod, Namespace: operatorNamespace},
		Spec:       corev1.PodSpec{Containers: []corev1.Container{{Name: operatorContainer, Image: operatorImage}}},
	})
	watcher, err := dynamic.NewForConfig(api.server.Config())
	if err != nil {
		t.Fatalf("creating the dynamic client: %v", err)
	}
	ctx, cancel := context.WithCancel(t.Context())
	done := make(chan error, 1)
	s := testSettings()
	s.operatorImage = ""
	p := process{
		client:    apiclient.New(apiservertest.Host, api.server.Client(), "").WithWaitContext(ctx),
		watcher:   watcher,
		lease:     lease.Config(t),
		dial:      (&pipeNetwork{brokers: map[string]func(net.Conn){}, dials: map[string]int{}}).dial,
		settings:  s,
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
		stop := startProcess(t, api, lease)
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

func TestTheLeaderRunsBrokersWithItsOwnImageAndReleasesTheLease(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		api := startFakeAPI(t)
		lease := electiontest.New(leaseName, operatorNamespace)
		stop := startProcess(t, api, lease)
		time.Sleep(time.Second)
		synctest.Wait()
		b := managedBroker("bus")
		b.APIVersion, b.Kind = brokerAPIVersion, brokerKind
		api.put(brokersStore, b)
		time.Sleep(time.Second)
		synctest.Wait()

		if !strings.HasPrefix(lease.Holder(), operatorPod+"_") {
			t.Errorf("the Lease names %q, want this process", lease.Holder())
		}
		var deployment appsv1.Deployment
		if !api.stored(t, deploymentsStore, "media", "bus", &deployment) {
			t.Fatalf("the leader wrote no Deployment for the Broker bus")
		}
		if got := deployment.Spec.Template.Spec.Containers[1].Image; got != operatorImage {
			t.Errorf("the reloader runs %s, want the operator's own image %s", got, operatorImage)
		}
		if err := stop(); err != nil {
			t.Errorf("the process returned %v, want nil", err)
		}
		if got := lease.Holder(); got != "" {
			t.Errorf("the Lease names %q after the shutdown, want no holder", got)
		}
	})
}
