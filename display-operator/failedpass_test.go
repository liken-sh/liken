package main

import (
	"net/http"
	"strings"
	"sync"
	"testing"
	"testing/synctest"
	"time"

	"github.com/liken-sh/liken/kubernetes/apiservertest"
	"github.com/liken-sh/liken/kubernetes/failurelog"
	"github.com/liken-sh/liken/kubernetes/resourceslice"
)

// refusedWrites answers each write with its status code, until the test sets
// the code to 0.
type refusedWrites struct {
	mu      sync.Mutex
	code    int
	refused int
}

func (s *refusedWrites) answer(code int) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.code = code
}

func (s *refusedWrites) count() int {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.refused
}

func (s *refusedWrites) around(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		s.mu.Lock()
		defer s.mu.Unlock()
		if r.Method == http.MethodGet || s.code == 0 {
			next.ServeHTTP(w, r)
			return
		}
		s.refused++
		w.WriteHeader(s.code)
	})
}

// The output loop retries a refused slice after writeRetryDelay, and the
// Display controller retries a refused status at each pollInterval.
func TestWritesThatKeepFailingAreLoggedOnce(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		writes := &refusedWrites{code: http.StatusForbidden}
		client := testClient(t, writes.around((&slicePublishFixture{}).handler(t)))
		f := newDisplayFixture(t, recordedPanel(t, "lg-hdr-wqhd"))
		f.declare(DisplaySpec{})
		f.control.client = testClient(t, writes.around(f.handler()))
		f.control.displays.client = f.control.client
		f.control.now, f.control.controls.now = time.Now, time.Now
		log := &apiservertest.Log{}
		f.control.failures = failurelog.Lines(DriverName, failurelog.To(log))

		retries := make(chan struct{}, 1)
		requestPass := func() {
			select {
			case retries <- struct{}{}:
			default:
			}
		}
		passes := &outputPasses{failures: failurelog.Lines(DriverName, failurelog.To(log)), requestPass: requestPass}
		store := newObjectStore(t, resourceslice.Path, "resource.k8s.io/v1", "ResourceSlice")
		devices := sliceDevices(testOutputs(t))
		publish := slicePublisher(t.Context(), store.watcher(), "liken-1", requestPass, nil, func(watch *resourceslice.Watch) {
			passes.published(EnsureResourceSlice(watch, client, "liken-1", testOwner(), devices))
			f.control.wake()
		})
		go f.control.run(t.Context())
		go func() {
			_ = runOutputLoop(t.Context(), outputEvents{retries: retries}, outputEvents{}, publish, func() { passes.placed(nil) })
		}()

		time.Sleep(10 * time.Minute)
		synctest.Wait()
		if refused := writes.count(); refused < 300 {
			t.Fatalf("the operator tried %d writes in ten minutes, want one of the slice each 3.5 s and one of the Display at least as often", refused)
		}
		if lines := log.Lines(); len(lines) != 2 || len(log.About("ResourceSlice")) != 1 || len(log.About("/status")) != 1 {
			t.Errorf("ten minutes of refused writes logged %d lines, want one for each kind of write:\n%s", len(lines), strings.Join(lines, "\n"))
		}

		// Another cause shows at once.
		writes.answer(http.StatusInternalServerError)
		time.Sleep(pollInterval)
		synctest.Wait()
		if lines := log.About("500 Internal Server Error"); len(lines) != 2 {
			t.Errorf("a new cause logged %d lines, want one for each kind of write", len(lines))
		}

		writes.answer(0)
		time.Sleep(3 * backstopInterval)
		synctest.Wait()
		if lines := log.Lines(); len(log.About("works again")) != 2 || len(lines) != 6 {
			t.Errorf("the log after the writes succeed is\n%s\nwant a line of each loop that it works again", strings.Join(lines, "\n"))
		}
	})
}
