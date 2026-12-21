package main

import (
	"fmt"
	"io"
	"net/http"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/liken-sh/liken/kubernetes/apiservertest"
)

// fakeAgent answers the two reads the catchup verdict makes of a
// Corrosion agent: its Prometheus metrics, and the counts of its
// bookkeeping through its query API. A test changes what it answers while the reader runs.
type fakeAgent struct {
	mu          sync.Mutex
	metrics     string
	gaps        int64
	unapplied   int64
	queryStatus int
	// riseBy, where it is set, serves an agent with a handshake whose
	// sync counter rises by that much on each read, as a refill does.
	riseBy int
	reads  int
	// noMembers serves an empty members table, as an agent does before
	// its first write of it.
	noMembers bool
	// handshakesRise serves one more handshake on each read.
	handshakesRise bool
}

func (f *fakeAgent) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	f.mu.Lock()
	defer f.mu.Unlock()
	switch r.URL.Path {
	case "/metrics":
		f.reads++
		if f.riseBy > 0 || f.handshakesRise {
			handshakes := 1
			if f.handshakesRise {
				handshakes = f.reads
			}
			_, _ = w.Write([]byte(agentMetrics(handshakes, f.reads*f.riseBy, 0)))
			return
		}
		_, _ = w.Write([]byte(f.metrics))
	case queriesPath:
		if f.queryStatus != 0 {
			w.WriteHeader(f.queryStatus)
			_, _ = w.Write([]byte("database is locked"))
			return
		}
		body, _ := io.ReadAll(r.Body)
		answer := int64(1)
		switch {
		case strings.Contains(string(body), "__corro_bookkeeping_gaps"):
			answer = f.gaps
		case strings.Contains(string(body), "__corro_seq_bookkeeping"):
			answer = f.unapplied
		case f.noMembers:
			answer = 0
		}
		_, _ = fmt.Fprintf(w, "{\"columns\":[\"n\"]}\n{\"row\":[1,[%d]]}\n{\"eoq\":{\"time\":0.0}}\n", answer)
	default:
		w.WriteHeader(http.StatusNotFound)
	}
}

// answer sets what the agent serves next.
func (f *fakeAgent) answer(metrics string, gaps int64) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.metrics, f.gaps = metrics, gaps
}

// agentMetrics renders the three series the verdict reads in the text
// format, with the labels Corrosion puts on them.
func agentMetrics(handshakes, syncChanges, queue int) string {
	return strings.Join([]string{
		"# HELP corro_sync_client_member Completed sync handshakes.",
		"# TYPE corro_sync_client_member counter",
		fmt.Sprintf(`corro_sync_client_member{id="peer-a"} %d`, handshakes),
		"# TYPE corro_sync_changes_recv counter",
		fmt.Sprintf(`corro_sync_changes_recv{actor_id="a",traffic="sync"} %d`, syncChanges),
		`corro_sync_changes_recv{actor_id="a",traffic="broadcast"} 9000`,
		"# TYPE corro_agent_changesets_in_queue gauge",
		fmt.Sprintf("corro_agent_changesets_in_queue %d 1764320000000", queue),
		"",
	}, "\n")
}

// startFakeAgent serves an agent and the reader that reads it. The
// metrics and the API answer on one host here, and on two ports of the
// pod's loopback in a real pod.
func startFakeAgent(t *testing.T) (*fakeAgent, agentReader) {
	agent := &fakeAgent{}
	server := apiservertest.Start(t, agent)
	client := server.Client()
	return agent, agentReader{
		client:  client,
		metrics: apiservertest.Host + "/metrics",
		catalog: NewCatalog(apiservertest.Host, client),
	}
}

func TestAReadingTakesTheThreeSeriesAndTheCounts(t *testing.T) {
	agent, reader := startFakeAgent(t)
	agent.answer(agentMetrics(3, 1200, 7), 42)
	agent.unapplied = 1128
	at := time.Date(2026, 11, 28, 9, 0, 0, 0, time.UTC)

	reading := reader.read(t.Context(), at)

	want := agentReading{at: at, handshakes: 3, syncChanges: 1200, queue: 7, gaps: 42, unapplied: 1128, members: 1}
	if reading != want {
		t.Errorf("reading = %+v, want %+v", reading, want)
	}
}

// A counter that never rose has no series, and reads as zero.
func TestASeriesTheAgentDoesNotServeReadsZero(t *testing.T) {
	agent, reader := startFakeAgent(t)
	agent.answer("# TYPE corro_sync_client_member counter\n", 0)

	reading := reader.read(t.Context(), time.Time{})

	if reading.err != nil || reading.handshakes != 0 || reading.syncChanges != 0 || reading.queue != 0 {
		t.Errorf("reading = %+v, want zeros and no error", reading)
	}
}

func TestAnAgentThatDoesNotAnswerReadsUnreachable(t *testing.T) {
	cases := []struct {
		name    string
		reader  func(agentReader) agentReader
		refuses int
	}{
		{
			name: "the metrics port is down",
			reader: func(reader agentReader) agentReader {
				reader.client = &http.Client{Transport: routedHosts{"apiserver.test": reader.client.Transport}}
				reader.catalog = NewCatalog(apiservertest.Host, reader.client)
				reader.metrics = unreachableAddress + "/metrics"
				return reader
			},
		},
		{
			name:    "the query answers an error",
			reader:  func(reader agentReader) agentReader { return reader },
			refuses: http.StatusServiceUnavailable,
		},
		{
			name: "the metrics answer an error",
			reader: func(reader agentReader) agentReader {
				reader.metrics = apiservertest.Host + "/nothing"
				return reader
			},
		},
	}
	for _, testCase := range cases {
		t.Run(testCase.name, func(t *testing.T) {
			agent, reader := startFakeAgent(t)
			agent.answer(agentMetrics(1, 0, 0), 0)
			agent.queryStatus = testCase.refuses

			reading := testCase.reader(reader).read(t.Context(), time.Time{})

			if reading.err == nil {
				t.Fatalf("reading = %+v, want an error", reading)
			}
			if state := newCatchupVerdict(testThresholds()).observe(reading); state != stateAgentUnreachable {
				t.Errorf("state = %s, want %s", state, stateAgentUnreachable)
			}
		})
	}
}

// Lines the reader cannot take are skipped, and the series around them
// still read.
func TestTheMetricsParserSkipsLinesItCannotRead(t *testing.T) {
	body := strings.Join([]string{
		"corro_sync_client_member{broken 4",
		"corro_sync_client_member{id=\"a\"}",
		"corro_sync_client_member many",
		"corro_sync_client_member",
		"corro_sync_client_member 2",
		"corro_agent_changesets_in_queue{} 3",
	}, "\n")

	handshakes, changes, queue := parseAgentMetrics(strings.NewReader(body))

	if handshakes != 2 || changes != 0 || queue != 3 {
		t.Errorf("handshakes, changes, queue = %v, %v, %v, want 2, 0, 3", handshakes, changes, queue)
	}
}

// The gap count reads only the writers that are Alive members of the
// cluster. A writer that left, such as the agent of a Job that ended,
// takes its unsent versions with it, so its gaps never fill and would
// hold every copy behind for ever.
func TestTheGapCountReadsOnlyTheWritersThatAreAlive(t *testing.T) {
	const (
		alivePeer = aliveWriter
		downPeer  = "0d0d0d0d-0000-4000-8000-000000000002"
		endedJob  = "0e0e0e0e-0000-4000-8000-000000000003"
	)
	catalog, agent := newSQLiteCatalog(t)
	agent.recordMember(t, alivePeer, "Alive")
	agent.recordMember(t, downPeer, "Down")
	agent.recordGap(t, alivePeer, 10, 12)
	agent.recordGap(t, downPeer, 1, 7000)
	agent.recordGap(t, endedJob, 1, 300000)

	gaps, err := catalog.queryInt(t.Context(), gapCountSQL, nil)

	if err != nil {
		t.Fatal(err)
	}
	if gaps != 3 {
		t.Errorf("gaps = %d, want 3: the Alive writer's alone", gaps)
	}
}

// A version the agent received in full is applied from its own disk, so
// it counts whether or not its writer still runs. Most of the versions a
// new copy receives were written by the agents of Jobs that ended. A
// version received in part waits for a peer, and can wait for ever when
// its writer is gone, so it does not count.
func TestTheUnappliedCountReadsTheVersionsReceivedInFull(t *testing.T) {
	const endedJob = "0e0e0e0e-0000-4000-8000-000000000003"
	catalog, agent := newSQLiteCatalog(t)
	agent.recordMember(t, aliveWriter, "Alive")
	agent.buffer(t, aliveWriter, 7, lastBuffered)
	agent.buffer(t, endedJob, 40, lastBuffered)
	agent.buffer(t, endedJob, 41, lastBuffered)
	agent.buffer(t, endedJob, 42, lastBuffered-1)

	unapplied, err := catalog.queryInt(t.Context(), unappliedCountSQL, nil)

	if err != nil {
		t.Fatal(err)
	}
	if unapplied != 3 {
		t.Errorf("unapplied = %d, want the 3 versions received in full", unapplied)
	}
}
