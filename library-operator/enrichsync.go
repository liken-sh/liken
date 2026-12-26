package main

// enrichsync.go is the wait every container of a Job makes before it reads the
// catalog. The copy of this machine can lack rows that other machines wrote. A
// gap query against such a copy reports work that is not there, or asks a
// provider again about a title whose attempt has not arrived.

import (
	"context"
	"fmt"
	"time"
)

// The bound on the wait, as an environment variable. The default leaves room
// for the first copy of a whole namespace on a machine that never had one. The
// failed waits of every pod a Job may start fit in libraryJobDeadline, but a
// last pod that follows them has less than an hour for its own work.
const (
	syncTimeoutVariable = "SYNC_TIMEOUT"
	defaultSyncTimeout  = 30 * time.Minute
)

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

// walkedBeforeVariable is "true" in a Job of a library whose last full walk
// ended well and is safe on other machines (walkedBefore). A Job without it is
// on the first walk, which posts no webhook and removes no file.
const walkedBeforeVariable = "LIBRARY_WALKED_BEFORE"

// Every phase container makes this wait before its first gap read, and the
// close container before it reads or derives anything.
func (e *enricher) awaitCatalogSync(ctx context.Context) error {
	return awaitSyncedCopy(ctx, e.catalog, e.syncTimeout)
}

// awaitSyncedCopy is the wait a Job's container makes before it reads the
// catalog. Every container of a Job starts at the same time, and a phase works
// on the titles the catalog holds while the scan still runs, so each container
// makes the whole wait. The timeout is a failure exit, so the Job retries
// instead of working from a short list.
func awaitSyncedCopy(ctx context.Context, catalog *Catalog, timeout time.Duration) error {
	caughtUp, err := awaitEditsOfOthers(ctx, catalog, timeout)
	if err != nil {
		return err
	}
	return catalog.noteCopy(ctx, caughtUp)
}

// awaitEditsOfOthers waits until this copy has every edit that was safe on
// other machines when the wait began.
func awaitEditsOfOthers(ctx context.Context, catalog *Catalog, timeout time.Duration) (cursor, error) {
	waiting, cancel := context.WithTimeout(ctx, timeout)
	defer cancel()
	caughtUp, err := catalog.copy.catchUp(waiting)
	if ctx.Err() != nil {
		return cursor{}, ctx.Err()
	}
	if err != nil && waiting.Err() != nil {
		return cursor{}, fmt.Errorf("the catalog of this machine did not get the edits of the others within %s: %w", timeout, err)
	}
	return caughtUp, err
}
