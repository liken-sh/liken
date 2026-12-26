package main

// What these tests run: the cleanup Job against a catalog it can
// reach and one it cannot, with no pod.

import (
	"bytes"
	"context"
	"errors"
	"strings"
	"sync"
	"testing"
	"testing/synctest"
	"time"

	"github.com/liken-sh/liken/sqlite-operator/notify/notifytest"
)

// the sweeper reads its library from the environment, because it holds no
// credential, and logs that one line.
func TestNewSweeperReadsItsLibraryFromTheEnvironment(t *testing.T) {
	t.Setenv(libraryNamespaceVariable, "house")
	t.Setenv(libraryNameVariable, "movies")
	t.Setenv(catalogDatabaseVariable, testDatabase(t, catalogSchemaPath))
	t.Setenv(handoffTimeoutVariable, "90s")
	var logged bytes.Buffer

	sweep, err := newSweeper(&logged)

	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(sweep.catalog.copy.(*storeFile).close)
	if sweep.library != "house/movies" {
		t.Errorf("library = %q, want house/movies", sweep.library)
	}
	if !strings.Contains(logged.String(), "house/movies") {
		t.Errorf("log = %q, want the library it sweeps", logged.String())
	}
	if sweep.handoffTimeout != 90*time.Second {
		t.Errorf("the job waits for %s, want the wait that the environment names", sweep.handoffTimeout)
	}
}

// One cleanup Job over a catalog loaded with the shipped schema, so
// the sweep and the hand-off run with no pod.
func cleanupJob(t *testing.T, catalog *Catalog) *sweeper {
	t.Helper()
	return &sweeper{
		library:        "house/movies",
		catalog:        catalog,
		syncTimeout:    scanTestTimeout,
		handoffTimeout: scanTestTimeout,
		log:            &syncLog{},
	}
}

// a log written from the job's goroutine and read by the test, with the
// lock that makes that safe.
type syncLog struct {
	mutex sync.Mutex
	text  strings.Builder
}

func (l *syncLog) Write(line []byte) (int, error) {
	l.mutex.Lock()
	defer l.mutex.Unlock()
	return l.text.Write(line)
}

func (l *syncLog) String() string {
	l.mutex.Lock()
	defer l.mutex.Unlock()
	return l.text.String()
}

// The Job takes every row the departing library holds, the runs of every other
// worker with them, and its own run last, so the library's key leaves the
// catalog. The surviving library is untouched.
func TestTheCleanupJobLeavesNoRowOfItsLibrary(t *testing.T) {
	catalog, agent := newSQLiteCatalog(t)
	seedTwoLibrariesInEveryTable(t, catalog)
	sweep := cleanupJob(t, catalog)

	if err := sweep.runJob(t.Context()); err != nil {
		t.Fatalf("the job failed: %v", err)
	}

	for _, table := range catalogTables {
		if got := agent.rowsFor(t, table, "house/movies"); got != 0 {
			t.Errorf("the departed library holds %d rows in %s, want none", got, table)
		}
	}
	if got := agent.rowsFor(t, "movies", "house/series"); got == 0 {
		t.Error("the surviving library lost its rows")
	}
}

// A Job whose deletes are not safe on other machines fails, so the Library
// keeps its finalizer and the retry sweeps again.
func TestTheCleanupJobFailsWhereItsDeletesAreNotSafe(t *testing.T) {
	dir := testDatabase(t, catalogSchemaPath)
	synctest.Test(t, func(t *testing.T) {
		catalog, agent := databaseCatalog(t, dir)
		wrote(t, catalog.copy, writeGenre("movie:tmdb:1", "Drama"))
		agent.Changed()
		catalog.copy = aloneAfterwards{catalog.copy, agent}
		sweep := cleanupJob(t, catalog)

		err := sweep.runJob(t.Context())

		if err == nil || !strings.Contains(err.Error(), "not safe on other machines") {
			t.Errorf("err = %v, want a Job that names what it waited for", err)
		}
	})
}

// aloneAfterwards loses the other nodes once the copy has caught up.
type aloneAfterwards struct {
	storeCopy
	agent *notifytest.Server
}

func (a aloneAfterwards) catchUp(ctx context.Context) (cursor, error) {
	defer a.agent.Hold()
	return a.storeCopy.catchUp(ctx)
}

// A failed delete fails the Job, or the Library would lose its finalizer with
// rows left behind.
func TestAFailedSweepFailsTheJob(t *testing.T) {
	cases := []struct{ name, refused, want string }{
		{name: "the rows", refused: "DELETE FROM movies", want: "sweeping house/movies"},
		{name: "the runs", refused: "DELETE FROM runs", want: "sweeping the runs of house/movies"},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			catalog, _ := newSQLiteCatalog(t)
			seedTwoLibrariesInEveryTable(t, catalog)
			sweep := cleanupJob(t, proxyCatalog(t, catalog, func(call, said string) bool {
				return strings.Contains(said, c.refused)
			}))

			err := sweep.runJob(t.Context())

			if !errors.Is(err, errRefused) || !strings.Contains(err.Error(), c.want) {
				t.Errorf("err = %v, want one that has %q and the catalog's own message", err, c.want)
			}
		})
	}
}
