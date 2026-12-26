package main

// The hand-off is the last thing a worker Job does. The rows of the Job are in
// the copy of its machine at first, and the machine can be lost. So a Job ends
// only when they are safe on other machines, and it writes its finished run
// after them.

import (
	"context"
	"errors"
	"fmt"
	"io"
	"time"
)

// The environment every Job container carries: the Job's own name, which its
// runs row carries, and how long the Job waits for its rows to be safe before
// it fails.
const (
	jobNameVariable        = "JOB_NAME"
	handoffTimeoutVariable = "HANDOFF_TIMEOUT"
)

// defaultHandoffTimeout is how long a Job waits until its rows are safe on
// another machine. The first walk of a library makes all of its rows at once,
// and the agent sends them more slowly than the walk writes them.
const defaultHandoffTimeout = 30 * time.Minute

// HandoffTimeout reads the wait out of the environment. An empty,
// unreadable, or negative value takes the default rather than failing the
// Job, because the wait is a bound and not a fact about the volume.
func handoffTimeout(raw string) time.Duration {
	if raw == "" {
		return defaultHandoffTimeout
	}
	timeout, err := time.ParseDuration(raw)
	if err != nil || timeout <= 0 {
		return defaultHandoffTimeout
	}
	return timeout
}

// handOff waits until everything that this copy has is safe on other
// machines, writes the finished run, and waits for that write too. So a
// finished run says that the rows of its Job are safe.
func handOff(ctx context.Context, catalog *Catalog, library string, run libraryRun,
	log io.Writer, timeout time.Duration) error {
	waiting, cancel := context.WithTimeout(ctx, timeout)
	defer cancel()
	safe := func(made writeMade) error {
		err := catalog.copy.waitDurable(waiting, made, func(row storeRow) bool {
			return len(row.key) > 0 && row.key[0] == library
		})
		if ctx.Err() != nil {
			return ctx.Err()
		}
		if err != nil && waiting.Err() != nil {
			return fmt.Errorf("the rows of the %s run of %s are not safe on other machines after %s: %w",
				run.Worker, run.Job, timeout, err)
		}
		return withoutDoubts(err, run, log)
	}
	if err := safe(writeMade{}); err != nil {
		return err
	}
	// In another copy, that wait said nothing of the rows that the Job wrote
	// into the first one.
	if err := catalog.stillSameCopy(waiting); err != nil {
		return err
	}
	made, err := catalog.writeRun(ctx, library, run)
	if err != nil {
		return fmt.Errorf("writing the finished run of %s: %w", library, err)
	}
	return safe(made)
}

// withoutDoubts lets a hand-off go on when all rows are safe and some were
// damaged or lost to another machine. The next walk of the library writes them
// again. A copy that became another one is no such case: nobody knows which
// rows of the Job it has, so the Job fails, and Kubernetes starts it again.
func withoutDoubts(err error, run libraryRun, log io.Writer) error {
	doubted, ok := errors.AsType[*writeAgainError](err)
	if !ok || (len(doubted.rows) == 0 && !doubted.counted) {
		return err
	}
	if log != nil {
		fmt.Fprintf(log, "library.liken.sh: after the %s run of %s: %v\n", run.Worker, run.Job, err)
	}
	return nil
}
