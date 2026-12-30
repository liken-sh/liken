package main

import (
	"net/http"
	"strings"
	"sync/atomic"
	"testing"
	"testing/synctest"
	"time"

	"github.com/liken-sh/liken/kubernetes/apiservertest"
	"github.com/liken-sh/liken/kubernetes/failurelog"
)

// refusedWrites answers each write of the ResourceSlice and of a status with
// its status code, until the test sets the code to 0.
type refusedWrites struct {
	code    atomic.Int32
	refused atomic.Int32
}

func (s *refusedWrites) around(slices, endpoints http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		slice := strings.HasPrefix(r.URL.Path, ResourceSlicesPath)
		if (slice || strings.HasSuffix(r.URL.Path, "/status")) && r.Method != http.MethodGet && s.code.Load() != 0 {
			s.refused.Add(1)
			w.WriteHeader(int(s.code.Load()))
			return
		}
		if slice {
			slices.ServeHTTP(w, r)
			return
		}
		endpoints.ServeHTTP(w, r)
	})
}

func TestWritesThatKeepFailingAreLoggedOnce(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		writes, slices := &refusedWrites{}, &slicePublishFixture{}
		writes.code.Store(http.StatusForbidden)
		api := writes.around(slices.handler(t), newEndpointAPI().handler(t))
		graph := staticGraph(outputGraph(map[pcmAddress]string{{Card: 0, PCM: 0}: sinkNodeName(0, 0)}))
		operator := testReconciler(t, slices, graph, "pcmC0D0p")
		outputs, err := readEndpoints()
		if err != nil {
			t.Fatal(err)
		}
		operator.cardRead = func() ([]alsaEndpoint, error) { return outputs, nil }
		log := &apiservertest.Log{}
		operator.failures = failurelog.Lines(DriverName, failurelog.To(log))
		operator.client = testClient(t, api)
		operator.control = controlOver(t, api, &writeRecord{})
		operator.control.now = time.Now

		settled := settle(t.Context(), wakes(t.Context(), nil, nil, nil, nil), settleWindow, settleLimit)
		if err := operator.pass(t.Context()); err != nil {
			t.Fatal(err)
		}
		go func() { _ = run(t.Context(), operator, settled) }()

		// The log names a cause again after an hour, so the test ends sooner.
		time.Sleep(time.Hour - 10*time.Minute)
		synctest.Wait()
		if refused := writes.refused.Load(); refused < 140 {
			t.Fatalf("the operator tried %d writes in 50 minutes, want two of the slice and one of the Sink per pass", refused)
		}
		if lines := log.Lines(); len(lines) != 2 || len(log.About("publishing the slice")) != 1 || len(log.About("/status")) != 1 {
			t.Errorf("50 minutes of refused writes logged %d lines, want one for each kind of write:\n%s", len(lines), strings.Join(lines, "\n"))
		}
		if lines := log.About(DriverName + ": reconciling the Sink "); len(lines) != 1 {
			t.Errorf("the log is\n%s\nwant a line that says what the operator was doing to which Sink", strings.Join(log.Lines(), "\n"))
		}

		// Another cause shows at once.
		writes.code.Store(http.StatusInternalServerError)
		time.Sleep(backstopInterval + settleWindow + writeRetryDelay)
		synctest.Wait()
		if lines := log.About("500 Internal Server Error"); len(lines) != 2 {
			t.Errorf("a new cause logged %d lines, want one for each kind of write", len(lines))
		}

		writes.code.Store(0)
		time.Sleep(3 * backstopInterval)
		synctest.Wait()
		if lines := log.Lines(); len(log.About("works again")) != 1 || len(lines) != 5 {
			t.Errorf("the log after the writes succeed is\n%s\nwant one line that the operator works again", strings.Join(lines, "\n"))
		}
	})
}

// Each part of a failed sweep says what the operator was doing to which
// object, because the error of the request has only its path.
func TestAFailedSweepNamesEachEndpoint(t *testing.T) {
	api, writes := newEndpointAPI(), &refusedWrites{}
	writes.code.Store(http.StatusForbidden)
	api.sinks["old-speaker"] = &Sink{}
	api.sinks["old-speaker"].Metadata.Name, api.sinks["old-speaker"].Status.Node = "old-speaker", "liken-1"
	api.sources["old-microphone"] = &Source{}
	api.sources["old-microphone"].Metadata.Name, api.sources["old-microphone"].Status.Node = "old-microphone", "liken-1"
	control := controlOver(t, writes.around(http.NotFoundHandler(), api.handler(t)), &writeRecord{})

	err := control.sweep(map[string]bool{})
	for _, want := range []string{"marking the Sink old-speaker absent: ", "marking the Source old-microphone absent: "} {
		if err == nil || !strings.Contains(err.Error(), want) {
			t.Errorf("the sweep returned %v, want %q in it", err, want)
		}
	}
}
