package main

// enrichsync.go is the wait every phase container makes before it reads its
// gap. A fresh or stale claim answers SELECT 1 long before the standing pod's
// rows have reached it, and a gap query against an empty copy reports work
// that is not there, or asks a provider again about a title whose attempt
// has not arrived. On the first drill the probe read zero files where the
// reporter counted 24.
//
// The copy is synced when it holds the write that the Library's last
// confirmed run made: every version of that run's agent up to the version
// the run names. The operator reads that run off the reporter's report and
// writes it into the Job, because the local copy cannot tell a library with
// no history from a copy that has not synced its history yet. Ranges missing
// from other writers do not count, because a copy carries the gaps of agents
// that died with versions unsent, and those never fill.

import (
	"context"
	"fmt"
	"os"
	"strconv"
	"time"
)

// The bound on the wait, as an environment variable. Ten minutes is the
// default because a first sync of a whole library onto a fresh claim takes
// minutes on the testbed.
const (
	syncTimeoutVariable = "SYNC_TIMEOUT"
	defaultSyncTimeout  = 10 * time.Minute
)

// How often the wait reads the local copy again. The wait is a clock with
// a deadline: it runs once, when a phase container starts, and ends at the
// sync or at the timeout. No event covers the sync. The proof is in the
// cr-sqlite bookkeeping, and a subscription or an update stream follows
// only the catalog's own tables. Each read is two small queries against
// the agent in the same pod.
const catalogSyncInterval = time.Second

// An empty, unreadable, or negative value takes the default, the
// rule handoffTimeout follows, because the wait is a bound and not a fact.
func syncTimeout(raw string) time.Duration {
	if raw == "" {
		return defaultSyncTimeout
	}
	timeout, err := time.ParseDuration(raw)
	if err != nil || timeout <= 0 {
		return defaultSyncTimeout
	}
	return timeout
}

// The write a copy must hold: the agent that made it and the db version the
// agent gave it. An empty actor is a Library with no confirmed run, which
// has nothing to wait for.
//
// caughtUp says that every durable copy of the catalog had caught up with
// its peers when the operator created the Job, so the Job's own agent
// syncs from copies that hold the catalog.
type syncTarget struct {
	actor    string
	version  int64
	caughtUp bool
}

// The environment that carries the target into a phase container.
const (
	copiesCaughtUpVariable = "LIBRARY_COPIES_CAUGHT_UP"
	syncActorVariable      = "LIBRARY_SYNC_ACTOR"
	syncVersionVariable    = "LIBRARY_SYNC_VERSION"
)

// A version this image cannot read is version zero, which every copy of that
// agent holds, so a bad value costs the wait and never blocks the Job.
func syncTargetOf(actor, version string) syncTarget {
	number, _ := strconv.ParseInt(version, 10, 64)
	return syncTarget{actor: actor, version: number}
}

// The newest confirmed run of one library: the finished run with a version
// that finished last, whatever its worker. Its write covers every row the
// Job that wrote it made, and every Job of a Library writes on one claim.
func syncTargetFor(runs []libraryRun) syncTarget {
	var newest libraryRun
	for _, run := range runs {
		if run.Version == 0 || run.Finished.IsZero() || !run.Finished.After(newest.Finished) {
			continue
		}
		newest = run
	}
	return syncTarget{actor: newest.Actor, version: newest.Version}
}

// Whether this copy holds the target.
func catalogSynced(ctx context.Context, catalog *Catalog, target syncTarget) (bool, error) {
	if target.actor == "" {
		return true, nil
	}
	return versionsHeld(ctx, catalog, target.actor, target.version)
}

// The wait polls the local copy until it holds the target. The timeout
// is a failure exit, so the Job retries instead of working from a short list.
func awaitCatalogSync(ctx context.Context, catalog *Catalog, target syncTarget, timeout time.Duration) error {
	deadline := time.NewTimer(timeout)
	defer deadline.Stop()
	ticker := time.NewTicker(catalogSyncInterval)
	defer ticker.Stop()
	for {
		synced, err := catalogSynced(ctx, catalog, target)
		if err != nil {
			return err
		}
		if synced {
			return nil
		}
		select {
		case <-ticker.C:
		case <-deadline.C:
			return fmt.Errorf("the catalog did not reach version %d of %s on this claim within %s",
				target.version, target.actor, timeout)
		case <-ctx.Done():
			return ctx.Err()
		}
	}
}

// Every phase container makes this wait before its first gap read.
func (e *enricher) awaitCatalogSync(ctx context.Context) error {
	return awaitSyncedCopy(ctx, e.catalog, e.sync, e.verdictAgent, e.syncTimeout)
}

// The reader of a Job's own agent that the verdict takes. The Job's agent
// is the catalog sidecar, which opens the catalog's metrics port.
func jobAgentReader(catalog *Catalog) agentReader {
	return agentReader{client: catalog.http, metrics: agentMetricsURL(catalogMetricsPort), catalog: catalog,
		caughtUpAtStart: os.Getenv(copiesCaughtUpVariable) == "true"}
}

// awaitSyncedCopy is the wait a Job's container makes before it reads the
// catalog: the sync target, and then, for a container that starts with
// the Job, the verdict on its own agent, both within the one timeout.
//
// The sync target proves that the copy holds one writer's versions, and a
// copy can hold them and lack every other writer's. The Job's agent syncs
// from the durable copies, so the verdict proves that it has nearly
// stopped receiving from them. A container that starts after another
// container of the Job has ended reads an agent that by then holds what
// its peers had, so it waits for the target alone. An agent with no
// metrics address takes no verdict.
func awaitSyncedCopy(ctx context.Context, catalog *Catalog, target syncTarget, agent agentReader, timeout time.Duration) error {
	deadline := time.Now().Add(timeout)
	if err := awaitCatalogSync(ctx, catalog, target, timeout); err != nil {
		return err
	}
	if agent.metrics == "" {
		return nil
	}
	return awaitCaughtUp(ctx, agent, time.Until(deadline), timeout)
}

// awaitCaughtUp reads the agent until the verdict reads ready, and fails
// once the time left ends, so the Job retries as it does when the sync
// target does not arrive.
//
// A Job created while every durable copy had caught up waits for its gap
// count alone. Its agent is new, so the whole verdict would wait a quiet
// minute on every Job, and the copies it syncs from held the catalog.
//
// The verdict's wait for gaps no peer holds is cut to fit in the time
// left, so a copy whose gaps no peer holds ends the wait before the
// timeout. The ceiling is not: a Job whose agent is still receiving from
// its peers fails at the timeout and retries, and never reads a copy that
// is still filling.
func awaitCaughtUp(ctx context.Context, agent agentReader, left, timeout time.Duration) error {
	if agent.caughtUpAtStart {
		return awaitGaps(ctx, agent, left, timeout)
	}
	verdict := newCatchupVerdict(catchupThresholds{
		maxGaps: catchupMaxGaps, maxQueue: catchupMaxQueue, quietChanges: catchupQuietChanges,
		noPeerWait: min(catchupNoPeerWait, left/2), ceiling: catchupCeiling,
	})
	deadline := time.NewTimer(left)
	defer deadline.Stop()
	ticker := time.NewTicker(catchupReadInterval)
	defer ticker.Stop()
	for {
		reading, cancel := context.WithTimeout(ctx, catchupReadInterval)
		taken := agent.read(reading, time.Now())
		cancel()
		state := verdict.observe(taken)
		if state.ready() {
			return nil
		}
		select {
		case <-ticker.C:
		case <-deadline.C:
			return fmt.Errorf("the catalog on this claim did not catch up with its peers within %s: it is %s, %s",
				timeout, state, catchupDetail(taken))
		case <-ctx.Done():
			return ctx.Err()
		}
	}
}

// awaitGaps reads the agent until it lacks at most the verdict's limit of
// versions with a short apply queue, and fails once the time left ends.
// The gap count counts only with an Alive member beside it. The agent
// must also complete two handshakes after its first, with fewer changes
// by sync than the quiet threshold between the two, because a new agent
// that has synced once can still lack whole writers. An agent that does
// not answer fails at the timeout, as the whole verdict does.
func awaitGaps(ctx context.Context, agent agentReader, left, timeout time.Duration) error {
	deadline := time.NewTimer(left)
	defer deadline.Stop()
	ticker := time.NewTicker(catchupReadInterval)
	defer ticker.Stop()
	var settle handshakeSettle
	for {
		reading, cancel := context.WithTimeout(ctx, catchupReadInterval)
		taken := agent.read(reading, time.Now())
		cancel()
		settled := taken.err == nil && settle.observe(taken)
		if settled && taken.members > 0 && taken.gaps <= catchupMaxGaps && taken.queue <= catchupMaxQueue {
			return nil
		}
		select {
		case <-ticker.C:
		case <-deadline.C:
			return fmt.Errorf("the catalog on this claim did not catch up with its peers within %s: %s",
				timeout, catchupDetail(taken))
		case <-ctx.Done():
			return ctx.Err()
		}
	}
}

// handshakeSettle follows the handshakes of a new agent: the count of its
// first, and the sync counter at the next one. It settles at the second
// handshake after the first, when the changes since the first of those
// two are under the quiet threshold, and starts again from that
// handshake otherwise.
type handshakeSettle struct {
	first   float64
	next    float64
	changes float64
	seen    bool
	counted bool
}

func (s *handshakeSettle) observe(reading agentReading) bool {
	switch {
	case reading.handshakes == 0:
		return false
	case !s.seen || reading.handshakes < s.first:
		*s = handshakeSettle{first: reading.handshakes, seen: true}
		return false
	case !s.counted && reading.handshakes > s.first:
		s.next, s.changes, s.counted = reading.handshakes, reading.syncChanges, true
		return false
	case s.counted && reading.handshakes > s.next:
		if reading.syncChanges-s.changes < catchupQuietChanges {
			return true
		}
		s.next, s.changes = reading.handshakes, reading.syncChanges
	}
	return false
}

// The scan reads the catalog before the walk for two reasons, and each
// waits for the copy. The wait runs once, so a copy that never catches up
// costs the scan one timeout and not two.
func (s *scanner) awaitSyncedCopy(ctx context.Context) error {
	if !s.copyWaited {
		s.copyWait = awaitSyncedCopy(ctx, s.catalog, s.sync, s.verdictAgent, s.syncTimeout)
		s.copyWaited = true
	}
	return s.copyWait
}
