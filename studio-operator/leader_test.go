package main

// These tests run a whole copy of the operator, from the election to
// the release of the Lease, against the fake API server, a fake mixer,
// and the fake Lease server from electiontest. Each test runs in a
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
	"github.com/liken-sh/liken/studio-operator/studio"
)

// anotherCopy is the Lease identity of a copy running in another pod.
const anotherCopy = "studio-operator-1_0a0b0c0d"

// processWorld is one copy of the operator and the servers it talks to.
type processWorld struct {
	*world
	lease *electiontest.Server

	stop context.CancelFunc
	done chan struct{}
	err  error
}

// startProcess runs a copy in the named pod, with one Mixer in the
// cluster, until shutdown or the end of the test. When holder is not
// empty, that copy has the Lease already.
func startProcess(t *testing.T, pod, holder string) *processWorld {
	w := &processWorld{world: newWorld(t), lease: electiontest.New(leaseName, operatorNS)}
	if holder != "" {
		w.lease.HoldAs(holder)
	}
	w.api.put(studio.MixersPath, rackMixer())
	watcher, err := dynamic.NewForConfig(w.api.server.Config())
	if err != nil {
		t.Fatalf("creating the dynamic client: %v", err)
	}
	ctx, cancel := context.WithCancel(t.Context())
	w.stop, w.done = cancel, make(chan struct{})
	p := process{
		client:    apiclient.New(apiservertest.Host, w.api.server.Client(), "").WithWaitContext(ctx),
		watcher:   watcher,
		lease:     w.lease.Config(t),
		dial:      w.network.Dial,
		metrics:   w.metrics,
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
	w.stop()
	<-w.done
	return w.err
}

// A copy that is waiting for the Lease writes nothing and connects to no
// mixer. Stopping it ends it without an error and leaves the Lease alone.
func TestAWaitingCopyDoesNotAct(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		w := startProcess(t, operatorPodName, anotherCopy)
		time.Sleep(20 * time.Second)
		synctest.Wait()
		if err := w.shutdown(); err != nil {
			t.Errorf("the waiting copy returned %v, want nil", err)
		}
		if writes, dials := w.api.writeCount(), w.mixer.Dials(); writes != 0 || dials != 0 {
			t.Errorf("the waiting copy wrote %d statuses and opened %d connections, want none", writes, dials)
		}
		if got := w.lease.Holder(); got != anotherCopy {
			t.Errorf("the Lease names %q, want %q", got, anotherCopy)
		}
	})
}

// A copy that is waiting takes the Lease when the holder stops renewing
// it, and then starts acting.
func TestAWaitingCopyActsWhenTheLeaseExpires(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		w := startProcess(t, operatorPodName, anotherCopy)
		time.Sleep(time.Minute)
		synctest.Wait()
		if got := w.lease.Holder(); !strings.HasPrefix(got, operatorPodName+"_") {
			t.Errorf("the Lease names %q, want this process", got)
		}
		if got := w.api.mixer(t, "rack").Status.Model; got != "XR18" {
			t.Errorf("the model is %q, want XR18 from the copy that took the Lease", got)
		}
	})
}

// A stop during a status write waits for the write, closes the
// connection to the mixer, and only then releases the Lease.
func TestTheLeaseIsReleasedLast(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		w := startProcess(t, operatorPodName, "")
		time.Sleep(time.Second)
		synctest.Wait()
		heldAtWrite := ""
		w.api.change(func(a *fakeAPI) {
			a.statusDelay, a.afterStatusWrite = 5*time.Second, func() { heldAtWrite = w.lease.Holder() }
		})
		w.mixer.Set("/ch/01/config/name", "Vocal")
		time.Sleep(time.Second)
		if err := w.shutdown(); err != nil {
			t.Errorf("the process returned %v, want nil", err)
		}
		if heldAtWrite == "" || w.api.mixer(t, "rack").Status.Inputs[0].Name != "Vocal" {
			t.Errorf("the last write happened while the Lease named %q, want it stored while this process held the Lease", heldAtWrite)
		}
		if got := w.mixer.Open(); got != 0 {
			t.Errorf("%d connections to the mixer are open, want 0", got)
		}
		if got := w.lease.Holder(); got != "" {
			t.Errorf("the Lease names %q after the shutdown, want no holder", got)
		}
	})
}

// A copy with no pod name has no identity to put in the Lease, so the
// election refuses to start.
func TestAProcessWithNoPodDoesNotStart(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		w := startProcess(t, "", "")
		<-w.done
		if w.err == nil {
			t.Error("the process returned nil, want the election's error")
		}
	})
}
