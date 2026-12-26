package main

// The cleanup role is the container of one cleanup Job. It deletes
// one departed library's rows out of the namespace's catalog. A pod does this
// work and the operator cannot, because only a pod mounts the Database.
//
// The sweep is one pass, not a loop. The Job exits zero only when its deletes
// are safe on other machines, and the operator releases the Library's finalizer
// on that exit.

import (
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"os/signal"
	"syscall"
	"time"
)

// The argument that selects this role, the way scanMode selects the
// scanner. The operator writes it over the image's entrypoint.
const cleanupMode = "cleanup"

// One cleanup container: the library it deletes, the catalog it deletes from,
// how long it waits for its copy and for its deletes to be safe, and the log it
// writes.
type sweeper struct {
	library        string
	catalog        *Catalog
	syncTimeout    time.Duration
	handoffTimeout time.Duration
	log            io.Writer
}

// The role's whole program: read the environment, sweep once, and
// end the process with what the Job left. A failure is a non-zero exit,
// so the Job fails and Kubernetes retries it.
func runCleanup() {
	stopped, stop := signal.NotifyContext(context.Background(), syscall.SIGTERM, syscall.SIGINT)
	defer stop()

	sweep, err := newSweeper(os.Stdout)
	if err == nil {
		err = sweep.runJob(stopped)
	}
	if err != nil {
		fmt.Fprintf(os.Stdout, "library.liken.sh: the cleanup job failed: %v\n", err)
		stop()
		os.Exit(1)
	}
}

// newSweeper reads the library to sweep from the environment, the
// only place a container with no API credential can learn it, and
// says so in the pod log before the first sweep.
func newSweeper(log io.Writer) (*sweeper, error) {
	namespace := os.Getenv(libraryNamespaceVariable)
	name := os.Getenv(libraryNameVariable)
	catalog, err := openContainerCatalog()
	if err != nil {
		return nil, err
	}
	fmt.Fprintf(log, "library.liken.sh: sweeping %s/%s out of the catalog\n", namespace, name)
	return &sweeper{
		library:        libraryKey(namespace, name),
		catalog:        catalog,
		syncTimeout:    syncTimeout(os.Getenv(syncTimeoutVariable)),
		handoffTimeout: handoffTimeout(os.Getenv(handoffTimeoutVariable)),
		log:            log,
	}, nil
}

// The whole of a cleanup Job: wait until this copy has every row of the
// library, delete them, and wait until the deletes are safe on other machines.
// A copy that lacks rows would leave them for the other machines to bring back.
func (s *sweeper) runJob(ctx context.Context) error {
	if err := awaitSyncedCopy(ctx, s.catalog, s.syncTimeout); err != nil {
		return err
	}
	if err := s.sweep(ctx); err != nil {
		return err
	}
	waiting, cancel := context.WithTimeout(ctx, s.handoffTimeout)
	defer cancel()
	err := untilDurable(waiting, s.catalog.copy, writeMade{}, rewrite{
		again: func(ctx context.Context, _ []storeRow) (writeMade, error) { return writeMade{}, s.sweep(ctx) },
		own:   func(row storeRow) bool { return len(row.key) > 0 && row.key[0] == s.library },
	})
	if err != nil {
		return errors.Join(fmt.Errorf("the deletes of %s are not safe on other machines", s.library), err)
	}
	return s.catalog.stillSameCopy(waiting)
}

// Deletes every row of the library in every table, with the runs of every
// worker.
func (s *sweeper) sweep(ctx context.Context) error {
	removed, err := s.catalog.SweepLibrary(ctx, s.library)
	if err != nil {
		return fmt.Errorf("sweeping %s: %w", s.library, err)
	}
	runs, err := s.catalog.DeleteRuns(ctx, s.library)
	if err != nil {
		return fmt.Errorf("sweeping the runs of %s: %w", s.library, err)
	}
	fmt.Fprintf(s.log, "library.liken.sh: swept %s: %d rows removed\n", s.library, removed+runs)
	return nil
}
