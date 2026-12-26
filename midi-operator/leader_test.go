package main

// These tests run a whole matcher, from the election to the release of
// the Lease, against the fake Lease server of electiontest.

import (
	"context"
	"io"
	"testing"
	"testing/synctest"
	"time"

	"k8s.io/client-go/dynamic"

	"github.com/liken-sh/liken/kubernetes/apiclient"
	"github.com/liken-sh/liken/kubernetes/election/electiontest"
)

func startProcess(t *testing.T, w *world, lease *electiontest.Server) (stop func()) {
	return w.start(t, func(ctx context.Context, client *apiclient.Client, watcher dynamic.Interface) {
		err := process{
			client: client.WithContext(context.Background()).WithWaitContext(ctx), watcher: watcher, lease: lease.Config(t),
			pod: "midi-operator-0", namespace: "liken-system",
			report: func(line string) { t.Log(line) }, eventLog: io.Discard,
			exit: func(code int) { t.Errorf("the process exited with code %d", code) },
		}.operate(ctx)
		if err != nil {
			t.Errorf("the process returned %v, want nil", err)
		}
	})
}

// A copy that waits for the Lease writes nothing until the holder stops
// renewing it, and releases the Lease when it ends.
func TestOnlyTheHolderOfTheLeaseMatches(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		w := newWorld(t)
		w.declare("keys-to-synth", keysSelector, synthSelector)
		lease := electiontest.New(component, "liken-system")
		lease.HoldAs("midi-operator-1_0a0b0c0d")
		stop := startProcess(t, w, lease)
		if got := w.api.writeCount(); got != 0 {
			t.Errorf("the waiting copy wrote %d times, want none", got)
		}
		time.Sleep(time.Minute)
		synctest.Wait()
		if got := w.api.writeCount(); got == 0 {
			t.Error("the copy wrote nothing after the Lease expired")
		}
		stop()
		if got := lease.Holder(); got != "" {
			t.Errorf("the Lease names %q after the end, want no holder", got)
		}
	})
}

func TestACopyThatNeverLeadsEndsQuietly(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		w := newWorld(t)
		lease := electiontest.New(component, "liken-system")
		const other = "midi-operator-1_0a0b0c0d"
		lease.HoldAs(other)
		startProcess(t, w, lease)()
		if got := lease.Holder(); got != other {
			t.Errorf("the Lease names %q, want %q", got, other)
		}
	})
}
