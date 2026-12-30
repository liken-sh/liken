package main

// These tests run a whole copy of the operator, from the election to
// the release of the Lease, against the fake API server, a fake
// recorder, and the fake Lease server from electiontest. Each test runs in a
// synctest bubble, so the election's waits use the fake clock.

import (
	"context"
	"io"
	"strings"
	"testing"
	"testing/synctest"
	"time"

	"k8s.io/client-go/dynamic"

	"github.com/liken-sh/liken/kubernetes/apiclient"
	"github.com/liken-sh/liken/kubernetes/apiservertest"
	"github.com/liken-sh/liken/kubernetes/election/electiontest"
)

// anotherCopy is the Lease identity of a copy running in another pod.
const anotherCopy = "recording-operator-1_0a0b0c0d"

// processWorld is one copy of the operator and the servers it talks to.
type processWorld struct {
	*world
	lease *electiontest.Server

	cancel context.CancelFunc
	done   chan struct{}
	err    error
}

// startProcess runs a copy in the named pod, with one armed Recording in
// the cluster, until shutdown or the end of the test. When holder is not
// empty, that copy has the Lease already.
func startProcess(t *testing.T, pod, image, holder string) *processWorld {
	w := &processWorld{world: newWorld(t), lease: electiontest.New(leaseName, operatorNS)}
	if holder != "" {
		w.lease.HoldAs(holder)
	}
	w.api.put(recordingsKind, tuesdayPractice())
	w.api.put(podsKind, object{
		"metadata": object{"name": operatorPodName, "namespace": operatorNS},
		"spec":     object{"containers": []any{object{"name": operatorContainer, "image": image}}},
	})
	watcher, err := dynamic.NewForConfig(w.api.server.Config())
	if err != nil {
		t.Fatalf("creating the dynamic client: %v", err)
	}
	ctx, cancel := context.WithCancel(t.Context())
	w.cancel, w.done = cancel, make(chan struct{})
	p := process{
		client:    apiclient.New(apiservertest.Host, w.api.server.Client(), "").WithWaitContext(ctx),
		watcher:   watcher,
		lease:     w.lease.Config(t),
		transport: w.recorders,
		pod:       pod,
		namespace: operatorNS,
		report:    func(line string) { t.Log(line) },
		eventLog:  io.Discard,
		exit:      func(code int) { t.Errorf("the process exited with code %d", code) },
	}
	go func() {
		defer close(w.done)
		w.err = p.operate(ctx)
	}()
	t.Cleanup(func() {
		cancel()
		<-w.done
	})
	return w
}

// shutdown stops the operator the way the kubelet's SIGTERM does, and
// returns what operate returned.
func (w *processWorld) shutdown() error {
	w.cancel()
	<-w.done
	return w.err
}

const ownImage = "ghcr.io/liken-sh/recording-operator:2026.12.21"

// A copy that is waiting for the Lease writes nothing. Stopping it ends it
// without an error and leaves the Lease alone.
func TestAWaitingCopyDoesNotAct(t *testing.T) {
	t.Parallel()
	synctest.Test(t, func(t *testing.T) {
		w := startProcess(t, operatorPodName, ownImage, anotherCopy)
		w.wait(20 * time.Second)
		if err := w.shutdown(); err != nil {
			t.Errorf("the waiting copy returned %v, want nil", err)
		}
		if writes := w.api.count(""); writes != 0 {
			t.Errorf("the waiting copy wrote %d times, want 0", writes)
		}
		if got := w.lease.Holder(); got != anotherCopy {
			t.Errorf("the Lease names %q, want %q", got, anotherCopy)
		}
	})
}

// A copy that is waiting takes the Lease when the holder stops renewing
// it, and then runs the recorder of its own release.
func TestAWaitingCopyActsWhenTheLeaseExpires(t *testing.T) {
	t.Parallel()
	synctest.Test(t, func(t *testing.T) {
		w := startProcess(t, operatorPodName, ownImage, anotherCopy)
		w.wait(time.Minute)
		if got := w.lease.Holder(); !strings.HasPrefix(got, operatorPodName+"_") {
			t.Errorf("the Lease names %q, want this process", got)
		}
		if got := stored[pod](t, w.api, podsKind, recorderKey).Spec.Containers[0].Image; got != testImage {
			t.Errorf("the recorder's image is %q, want %q", got, testImage)
		}
	})
}

// A stop during a status write waits for the write, and only then releases
// the Lease. The recorder keeps recording.
func TestTheLeaseIsReleasedLast(t *testing.T) {
	t.Parallel()
	synctest.Test(t, func(t *testing.T) {
		w := startProcess(t, operatorPodName, ownImage, "")
		w.wait(time.Second)
		heldAtWrite := ""
		w.api.change(func(a *fakeAPI) {
			a.statusDelay, a.afterStatusWrite = 5*time.Second, func() { heldAtWrite = w.lease.Holder() }
		})
		w.say(lineCapturing)
		if err := w.shutdown(); err != nil {
			t.Errorf("the process returned %v, want nil", err)
		}
		if heldAtWrite == "" || w.recording(t).Status.StartedAt == nil {
			t.Errorf("the last write happened while the Lease named %q, want it stored while this process held the Lease", heldAtWrite)
		}
		if got := w.lease.Holder(); got != "" {
			t.Errorf("the Lease names %q after the shutdown, want no holder", got)
		}
		if !w.api.exists(podsKind, recorderKey) {
			t.Error("the recorder's pod is gone after the operator stopped")
		}
	})
}

// A copy with no pod name has no identity to put in the Lease, and one
// whose image has no tag can't find the recorder's. Neither may keep the
// Lease.
func TestAProcessThatCantStart(t *testing.T) {
	t.Parallel()
	cases := []struct{ name, pod, image, want string }{
		{"no pod name", "", ownImage, ""},
		{"an image without a tag", operatorPodName, "ghcr.io/liken-sh/recording-operator", recorderImageVariable},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				w := startProcess(t, c.pod, c.image, "")
				<-w.done
				if w.err == nil || !strings.Contains(w.err.Error(), c.want) {
					t.Errorf("the process returned %v, want an error that contains %q", w.err, c.want)
				}
				if got := w.lease.Holder(); got != "" {
					t.Errorf("the Lease names %q, want no holder", got)
				}
			})
		})
	}
}
