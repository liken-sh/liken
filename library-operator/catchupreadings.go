package main

// The readings of one Corrosion agent that the catchup verdict takes:
// three series from the agent's Prometheus metrics, and the counts of the
// versions its bookkeeping records as missing and as received but not
// applied. The pod build must not
// link client-go, and the agent serves the plain text format, so the
// reader parses the few lines it needs itself.

import (
	"bufio"
	"context"
	"fmt"
	"io"
	"net/http"
	"strconv"
	"strings"
	"time"
)

// The series the verdict reads. The handshake counter rises on each
// completed sync with a peer, also one that had nothing to offer. The
// changes counter with the sync label counts the changes that sync
// delivered, and not the broadcasts. The queue is the changesets that
// wait to be applied.
const (
	handshakeSeries   = "corro_sync_client_member"
	syncChangesSeries = "corro_sync_changes_recv"
	syncTrafficLabel  = `traffic="sync"`
	applyQueueSeries  = "corro_agent_changesets_in_queue"
)

// The versions below the newest the copy holds of each writer that it
// lacks, counted for the writers that are Alive members of the cluster.
// Each row of the gaps table is a range of one writer's versions. A
// writer with no member row, such as the agent of a Job that ended, or a
// member that is Down, took its unsent versions with it, so its gaps
// never fill; Corrosion's own corro_db_gaps_sum labels such gaps orphan
// or Down by the same join (corro-agent/src/agent/metrics.rs).
const gapCountSQL = `SELECT coalesce(sum(g."end" - g.start + 1), 0)
FROM __corro_bookkeeping_gaps g JOIN __corro_members m ON m.actor_id = g.actor_id
WHERE json_extract(m.foca_state, '$.state') = 'Alive'`

// The versions the agent has received in full and not applied. An agent
// buffers a version that arrives in more than one piece, and applies it
// in the background once it holds every piece. Its rows are not in the
// catalog's tables until then, and neither the gaps nor the apply queue
// counts it. The agent deletes a version's bookkeeping in the transaction
// that applies it.
//
// The count takes every writer, because an agent needs no peer to apply
// what it holds, and most of the versions a new copy receives were
// written by the agents of Jobs that ended. A version received in part is
// left out, because its writer can be gone, and then no peer ever sends
// the rest.
const unappliedCountSQL = `SELECT count(*) FROM __corro_seq_bookkeeping WHERE start_seq = 0 AND end_seq = last_seq`

// The members of the cluster that are Alive. The agent reads its members
// table fresh at each start (restore_members is false in
// corrosion/config.toml) and writes it about once a minute after, so
// until the first write the table is empty, and the join above reads no
// gap of any writer. A gap count is trusted only beside an Alive member.
const aliveMembersSQL = `SELECT count(*) FROM __corro_members WHERE json_extract(foca_state, '$.state') = 'Alive'`

// The limit on a metrics body, far above what an agent serves, so a
// wrong address that streams for ever cannot fill the container's memory.
const agentMetricsReadLimit = 4 << 20

// agentReader reads one agent: its metrics address and its query API.
type agentReader struct {
	client  *http.Client
	metrics string
	catalog *Catalog
	// caughtUpAtStart is set for the agent of a Job that the operator
	// created while every durable copy had caught up.
	caughtUpAtStart bool
}

// read takes one reading. A read that the agent does not answer sets
// the reading's error, and the verdict reads the copy as unreachable.
func (a agentReader) read(ctx context.Context, at time.Time) agentReading {
	reading := agentReading{at: at}
	handshakes, changes, queue, err := a.readMetrics(ctx)
	if err != nil {
		return agentReading{at: at, err: err}
	}
	gaps, err := a.catalog.queryInt(ctx, gapCountSQL, nil)
	if err != nil {
		return agentReading{at: at, err: fmt.Errorf("reading the gap count: %w", err)}
	}
	unapplied, err := a.catalog.queryInt(ctx, unappliedCountSQL, nil)
	if err != nil {
		return agentReading{at: at, err: fmt.Errorf("reading the unapplied versions: %w", err)}
	}
	members, err := a.catalog.queryInt(ctx, aliveMembersSQL, nil)
	if err != nil {
		return agentReading{at: at, err: fmt.Errorf("reading the members: %w", err)}
	}
	reading.handshakes, reading.syncChanges, reading.queue, reading.gaps = handshakes, changes, int64(queue), int64(gaps)
	reading.unapplied, reading.members = int64(unapplied), int64(members)
	return reading
}

func (a agentReader) readMetrics(ctx context.Context) (float64, float64, float64, error) {
	request, err := http.NewRequestWithContext(ctx, http.MethodGet, a.metrics, nil)
	if err != nil {
		return 0, 0, 0, err
	}
	response, err := a.client.Do(request)
	if err != nil {
		return 0, 0, 0, fmt.Errorf("reading the agent's metrics: %w", err)
	}
	defer drain(response.Body)
	if response.StatusCode != http.StatusOK {
		return 0, 0, 0, fmt.Errorf("reading the agent's metrics: the agent answers %s", response.Status)
	}
	handshakes, changes, queue := parseAgentMetrics(io.LimitReader(response.Body, agentMetricsReadLimit))
	return handshakes, changes, queue, nil
}

// parseAgentMetrics sums each series over its labels. A series the agent
// does not serve reads zero, because Corrosion serves a counter only once
// it has risen.
func parseAgentMetrics(body io.Reader) (handshakes, changes, queue float64) {
	scanner := bufio.NewScanner(body)
	for scanner.Scan() {
		line := scanner.Text()
		if line == "" || strings.HasPrefix(line, "#") {
			continue
		}
		name, labels, value, ok := splitSample(line)
		if !ok {
			continue
		}
		switch {
		case name == handshakeSeries:
			handshakes += value
		case name == syncChangesSeries && strings.Contains(labels, syncTrafficLabel):
			changes += value
		case name == applyQueueSeries:
			queue += value
		}
	}
	return handshakes, changes, queue
}

// splitSample splits one sample line into its name, its labels, and its
// value. A timestamp after the value is ignored.
func splitSample(line string) (string, string, float64, bool) {
	name, rest, labels := line, "", ""
	if open := strings.IndexByte(line, '{'); open >= 0 {
		closing := strings.LastIndexByte(line, '}')
		if closing < open {
			return "", "", 0, false
		}
		name, labels, rest = line[:open], line[open+1:closing], line[closing+1:]
	} else if space := strings.IndexByte(line, ' '); space >= 0 {
		name, rest = line[:space], line[space:]
	}
	fields := strings.Fields(rest)
	if len(fields) == 0 {
		return "", "", 0, false
	}
	value, err := strconv.ParseFloat(fields[0], 64)
	if err != nil {
		return "", "", 0, false
	}
	return name, labels, value, true
}
