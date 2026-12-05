package podcertificates_test

import (
	"net/http"
	"sync/atomic"
	"testing"
	"testing/synctest"
	"time"

	"k8s.io/client-go/dynamic"

	"github.com/liken-sh/liken/kubernetes/apiservertest"
	"github.com/liken-sh/liken/kubernetes/podcertificates"
	"github.com/liken-sh/liken/kubernetes/podcertificates/podcertificatestest"
)

// Signer.Watch lists and watches the requests, the bundles, and the
// Secret, and the signer answers from them. A list of the requests
// that the API server answers with NotFound or Forbidden is reported as
// a kind that the cluster does not serve, and the CA still runs.
func TestWatchFeedsTheSignerFromTheAPIServer(t *testing.T) {
	cases := []struct {
		name         string
		listStatus   int
		wantListed   bool
		wantUnserved bool
		want         string
	}{
		{"a cluster that serves the requests", 0, true, false, "Issued Issued"},
		{"a cluster that does not serve them", http.StatusNotFound, false, true, "none"},
		{"a role that does not grant them", http.StatusForbidden, false, true, "none"},
		{"an API server that is unwell", http.StatusInternalServerError, false, false, "none"},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				w := newWorld(t)
				var listed, unserved atomic.Bool
				w.config.Reports.RequestsListed = func() { listed.Store(true) }
				w.config.Reports.RequestsUnserved = func() { unserved.Store(true) }
				w.api.failLists("/apis/certificates.k8s.io/v1/podcertificaterequests", c.listStatus)
				pod := clientPod("player-0")
				request := podcertificatestest.Request(pod, signerName)
				w.api.putPod(pod)
				w.api.putRequest(request)
				w.watch(t, func() bool { return true })

				time.Sleep(time.Minute)
				synctest.Wait()
				if listed.Load() != c.wantListed || unserved.Load() != c.wantUnserved {
					t.Errorf("the reports are listed %v and unserved %v, want %v and %v",
						listed.Load(), unserved.Load(), c.wantListed, c.wantUnserved)
				}
				if got := condition(w.api.request(t, request)); got != c.want {
					t.Errorf("the request is %s, want %s", got, c.want)
				}
				if len(w.api.bundleNames()) != 1 {
					t.Errorf("the bundles are %v, want the CA's", w.api.bundleNames())
				}
			})
		})
	}
}

// The signer waits for the operator's own watches that CachedPod reads.
func TestWatchWaitsForTheOperatorsWatches(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		w := newWorld(t)
		w.watch(t, func() bool { return false })
		time.Sleep(time.Minute)
		synctest.Wait()
		if w.api.secret(namespace, secretName) != nil {
			t.Errorf("the signer minted a CA before the operator's watches read their collections")
		}
	})
}

// watch starts the signer on Signer.Watch, and waits for the watches
// to stop at the end of the test.
func (w *world) watch(t *testing.T, ready func() bool) {
	server := apiservertest.Start(t, w.api)
	client, err := dynamic.NewForConfig(server.Config())
	if err != nil {
		t.Fatalf("creating the dynamic client: %v", err)
	}
	w.config.Sources = podcertificates.Sources{}
	w.beforeRun = func() {
		done := w.signer.Watch(t.Context(), client, ready)
		t.Cleanup(func() { <-done })
	}
	w.start(t)
}
