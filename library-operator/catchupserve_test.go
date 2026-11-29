package main

import (
	"bytes"
	"io"
	"net/http"
	"strings"
	"sync"
	"testing"
	"testing/synctest"
	"time"

	"github.com/liken-sh/liken/kubernetes/apiservertest"
)

// lockedBuffer is a log that the role writes from its own goroutine and
// the test reads.
type lockedBuffer struct {
	mu  sync.Mutex
	buf bytes.Buffer
}

func (b *lockedBuffer) Write(p []byte) (int, error) {
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.buf.Write(p)
}

func (b *lockedBuffer) String() string {
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.buf.String()
}

// startCatchup runs the role against a fake agent on a pipe listener,
// with the arguments the operator writes, and returns the agent, a client
// of the role, and its log. The role stops when the test ends.
func startCatchup(t *testing.T) (*fakeAgent, *http.Client, *lockedBuffer) {
	agent := &fakeAgent{}
	server := apiservertest.Start(t, agent)
	listener := newPipeListener()
	log := &lockedBuffer{}
	done := make(chan error, 1)
	args := catchupArgs(apiservertest.Host, apiservertest.Host+"/metrics")
	go func() { done <- serveCatchup(t.Context(), args, listener, server.Client(), log) }()
	t.Cleanup(func() {
		if err := <-done; err != nil {
			t.Errorf("the role ended with %v", err)
		}
	})
	return agent, listener.Client(), log
}

// get answers the status and the body of one request to the role.
func get(t *testing.T, client *http.Client, path string) (int, string) {
	t.Helper()
	request, _ := http.NewRequestWithContext(t.Context(), http.MethodGet, "http://catchup.test"+path, nil)
	response, err := client.Do(request)
	if err != nil {
		t.Fatal(err)
	}
	defer response.Body.Close()
	body, _ := io.ReadAll(response.Body)
	return response.StatusCode, string(body)
}

func TestTheRoleServesTheVerdictOfItsAgent(t *testing.T) {
	cases := []struct {
		name    string
		metrics string
		gaps    int64
		status  int
		line    string
	}{
		{name: "a quiet copy", metrics: agentMetrics(4, 10, 0), gaps: 2, status: http.StatusOK, line: "CaughtUp: 2 versions missing\n"},
		{name: "a copy with no handshake", metrics: agentMetrics(0, 0, 0), status: http.StatusServiceUnavailable, line: "NoHandshake: 0 versions missing\n"},
		{name: "a behind copy", metrics: agentMetrics(4, 10, 0), gaps: 600, status: http.StatusServiceUnavailable, line: "Behind: 600 versions missing\n"},
	}
	for _, testCase := range cases {
		t.Run(testCase.name, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				agent, client, _ := startCatchup(t)
				agent.answer(testCase.metrics, testCase.gaps)

				time.Sleep(2 * time.Minute)
				status, line := get(t, client, catchupReadyPath)

				if status != testCase.status || line != testCase.line {
					t.Errorf("GET /ready = %d %q, want %d %q", status, line, testCase.status, testCase.line)
				}
			})
		})
	}
}

// A copy that is refilling receives changes on every read, and the
// role logs the state once and exports it as a gauge.
func TestTheRoleLogsAndExportsEachStateChange(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		agent, client, log := startCatchup(t)
		agent.answer(agentMetrics(0, 0, 0), 0)
		time.Sleep(time.Minute)
		agent.answer(agentMetrics(1, 0, 0), 0)
		time.Sleep(2 * time.Minute)

		_, metrics := get(t, client, "/metrics")

		want := "library.liken.sh: the copy is NoHandshake, 0 versions missing\n" +
			"library.liken.sh: the copy is Receiving, 0 versions missing\n" +
			"library.liken.sh: the copy is CaughtUp, 0 versions missing\n"
		if got := strings.SplitN(log.String(), "\n", 2)[1]; got != want {
			t.Errorf("log =\n%s\nwant\n%s", got, want)
		}
		for _, series := range []string{
			catchupStateMetric + `{state="CaughtUp"} 1`,
			catchupStateMetric + `{state="Receiving"} 0`,
		} {
			if !strings.Contains(metrics, series) {
				t.Errorf("the metrics lack %s:\n%s", series, metrics)
			}
		}
	})
}

// A verdict that the role has not renewed answers 503, so a copy whose
// reads stopped does not stay ready on its last verdict.
func TestAVerdictOlderThanItsAgeAnswersUnavailable(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		role := newCatchupRole(agentReader{}, testThresholds(), io.Discard)
		run := newReadingRun().hold(2*time.Minute, 1, 0, 0, 0)
		for _, reading := range run.readings {
			role.record(reading)
		}
		last := run.last().at

		fresh, _ := role.answer(last.Add(catchupVerdictMaxAge))
		stale, line := role.answer(last.Add(catchupVerdictMaxAge + time.Second))

		if fresh != http.StatusOK || stale != http.StatusServiceUnavailable {
			t.Errorf("fresh = %d, stale = %d %q, want 200 and 503", fresh, stale, line)
		}
	})
}

func TestTheRoleRefusesArgumentsItCannotRead(t *testing.T) {
	err := serveCatchup(t.Context(), []string{"--max-gaps=many"}, newPipeListener(), http.DefaultClient, io.Discard)
	if err == nil {
		t.Error("the role took --max-gaps=many")
	}
}
