package main

import (
	"net/http"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"testing/synctest"
	"time"

	"github.com/liken-sh/liken/bluetooth-operator/bonds"
	"github.com/liken-sh/liken/kubernetes/apiclient"
	"github.com/liken-sh/liken/kubernetes/apiservertest"
	"github.com/liken-sh/liken/kubernetes/failurelog"
)

// refusedWrites is an API server that refuses each write of a
// ResourceSlice, a Secret, and a status until the test allows them. The
// test can allow the statuses first.
type refusedWrites struct {
	allowed       atomic.Bool
	allowedStatus atomic.Bool
	refused       atomic.Int32
	mu            sync.Mutex
	objects       *apiFixture
	slices        *slicePublishFixture
	secrets       *bondSecretFixture
}

func (s *refusedWrites) handler(t *testing.T) http.Handler {
	objects, slices, secrets := s.objects.handler(t), s.slices.handler(t), s.secrets.handler(t)
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		s.mu.Lock()
		defer s.mu.Unlock()
		next := objects
		switch {
		case strings.Contains(r.URL.Path, "/resourceslices"):
			next = slices
		case strings.Contains(r.URL.Path, "/secrets"):
			next = secrets
		case !strings.HasSuffix(r.URL.Path, "/status"):
			objects.ServeHTTP(w, r)
			return
		}
		status := strings.HasSuffix(r.URL.Path, "/status")
		if r.Method != http.MethodGet && !s.allowed.Load() && !(status && s.allowedStatus.Load()) {
			s.refused.Add(1)
			http.Error(w, "the ClusterRole does not allow it", http.StatusForbidden)
			return
		}
		next.ServeHTTP(w, r)
	})
}

func TestWritesThatKeepFailingAreLoggedOnce(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		cdiTempDir(t)
		sysfsFor(t)
		api := &refusedWrites{objects: newAPIFixture(), slices: &slicePublishFixture{}, secrets: &bondSecretFixture{}}
		client := apiclient.New(apiservertest.Host, apiservertest.Start(t, api.handler(t)).Client(), "")
		log := &apiservertest.Log{}
		failures := failurelog.Lines(DriverName, failurelog.To(log))
		inputRelays := relaysFor(t)
		inputRelays.failures = failures
		objects := newInventory(client, testRadio(t, pairedDevice(t, testDevice)), inputRelays, "liken-1", "liken-system", newMetrics())
		objects.settings = t.TempDir()
		retries, quiet := make(chan struct{}, 1), make(chan struct{})
		publish := &publisher{client: client, nodeName: "liken-1", owner: testOwner(), relays: inputRelays, failures: failures}
		steps := &passes{
			objects: objects,
			publish: publish,
			keep: &bondStore{client: client, namespace: "liken-system", relays: inputRelays, failures: failures,
				root: bondTree(t, map[string]bonds.Files{testDevice: oneBond})},
			restart:       &privacyRestart{client: client, failures: failures, log: log},
			failures:      failures,
			readPairedSet: pairedSet(connectedController()),
			readAdapter:   adapterIs(t),
			wake: func() {
				select {
				case retries <- struct{}{}:
				default:
				}
			},
		}
		woken, attaches := wakes(t.Context(), make(chan kernelEvent), quiet, retries, quiet, quiet)
		settled := settle(t.Context(), woken, settleWindow, settleLimit)
		steps.pass()
		go func() { _ = loop(t.Context(), settled, attaches, nil, steps.pass, publish.attach) }()

		// The log names a cause again after an hour, so the test ends sooner.
		time.Sleep(time.Hour - 10*time.Minute)
		synctest.Wait()
		if refused := api.refused.Load(); refused < 90 {
			t.Fatalf("the operator tried %d writes in 50 minutes, want one of each kind per pass", refused)
		}
		// The Secret waits for the Peripheral, which waits for the status of
		// the Adapter.
		if lines := log.Lines(); len(lines) != 2 || len(log.About("ResourceSlice")) != 1 || len(log.About("Adapter")) != 1 {
			t.Errorf("50 minutes of refused writes logged %d lines, want one for each kind of write:\n%s", len(lines), strings.Join(lines, "\n"))
		}

		// The next cause is new, so it shows at once.
		api.allowedStatus.Store(true)
		time.Sleep(backstopInterval + settleWindow)
		synctest.Wait()
		if got := log.About("creating the Secret"); len(got) != 1 {
			t.Errorf("the first refused Secret logged %d lines, want 1", len(got))
		}

		api.allowed.Store(true)
		time.Sleep(3 * backstopInterval)
		synctest.Wait()
		if got := log.About("works again"); len(got) != 1 || len(log.Lines()) != 4 {
			t.Errorf("the log after the permission is\n%s\nwant one line that the operator works again", strings.Join(log.Lines(), "\n"))
		}
	})
}
