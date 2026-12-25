package main

// What these tests run: the cleanup Job against a catalog it can
// reach and one it cannot, with no pod.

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

// the sweeper reads its library from the environment, because it holds no
// credential, and logs that one line.
func TestNewSweeperReadsItsLibraryFromTheEnvironment(t *testing.T) {
	t.Setenv(libraryNamespaceVariable, "house")
	t.Setenv(libraryNameVariable, "movies")
	t.Setenv(catalogAPIVariable, "")
	t.Setenv(jobNameVariable, "movies-cleanup-1")
	t.Setenv(handoffTimeoutVariable, "90s")
	var logged bytes.Buffer

	sweep := newSweeper(&logged)

	if sweep.library != "house/movies" {
		t.Errorf("library = %q, want house/movies", sweep.library)
	}
	if agentOf(t, sweep.catalog.copy).base != defaultCatalogAPI {
		t.Errorf("catalog = %q, want the loopback agent %s", agentOf(t, sweep.catalog.copy).base, defaultCatalogAPI)
	}
	if !strings.Contains(logged.String(), "house/movies") {
		t.Errorf("log = %q, want the library it sweeps", logged.String())
	}
	if sweep.job != "movies-cleanup-1" || sweep.handoffTimeout != 90*time.Second {
		t.Errorf("job = %q with a %s wait, want the Job and the wait the environment names",
			sweep.job, sweep.handoffTimeout)
	}
}

// a catalog address in the environment is the one it posts to, which is
// how a test drives the role.
func TestNewSweeperTakesTheCatalogAddressItIsGiven(t *testing.T) {
	t.Setenv(libraryNamespaceVariable, "house")
	t.Setenv(libraryNameVariable, "movies")
	t.Setenv(catalogAPIVariable, "http://127.0.0.1:9999")

	sweep := newSweeper(&bytes.Buffer{})

	if agentOf(t, sweep.catalog.copy).base != "http://127.0.0.1:9999" {
		t.Errorf("catalog = %q, want the address the environment named", agentOf(t, sweep.catalog.copy).base)
	}
}

// One cleanup Job over a catalog loaded with the shipped schema, so
// the sweep and the hand-off run with no pod.
func cleanupJob(t *testing.T, catalog *Catalog) *sweeper {
	t.Helper()
	return &sweeper{
		library:        "house/movies",
		job:            "cleanup-1",
		catalog:        catalog,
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

// The Job takes every row the departing library holds, the runs and
// confirmations of every other worker with them, and its own run and
// confirmation last, so the library's key leaves the catalog. A real
// confirmer answers it, the way the standing catalog pod does. The
// surviving library is untouched.
func TestTheCleanupJobLeavesNoRowOfItsLibrary(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		catalog, agent := newSQLiteCatalog(t)
		seedTwoLibrariesInEveryTable(t, catalog)
		finishedRunOf(t, catalog, "house/movies", workerScan, "scan-1")
		if err := catalog.UpsertConfirmation(t.Context(), "house/movies", workerScan, "scan-1",
			"movies-catalog-0", 1, time.Unix(20, 0)); err != nil {
			t.Fatal(err)
		}
		serving(t, testConfirmer(t, catalog, io.Discard))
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
		if !strings.Contains(sweep.log.(*syncLog).String(), "holds the delete of the cleanup run") {
			t.Errorf("log = %q, want the release named", sweep.log.(*syncLog).String())
		}
	})
}

// A confirmation that no pod drops after the Job deletes its run fails
// the Job, because an agent that exits before a standing pod holds the
// delete leaves the run in the catalog for good.
func TestTheCleanupJobFailsWhenNoPodHoldsTheDelete(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		catalog, agent := newSQLiteCatalog(t)
		sweep := cleanupJob(t, catalog)
		sweep.handoffTimeout = time.Minute

		done := make(chan error, 1)
		go func() { done <- sweep.runJob(t.Context()) }()
		confirmTheRun(t, catalog, workerCleanup, "cleanup-1")
		err := <-done

		if err == nil || !strings.Contains(err.Error(), "dropped the confirmation of the cleanup run cleanup-1") {
			t.Errorf("error = %v, want the release's timeout", err)
		}
		if got := agent.rowsFor(t, "runs", "house/movies"); got != 0 {
			t.Errorf("the library holds %d runs, want the Job's own run deleted", got)
		}
	})
}

// A confirmation that never arrives fails the Job, so the rows stay
// on its own claim and the retry carries them.
func TestTheCleanupJobFailsWithNoConfirmation(t *testing.T) {
	catalog, _ := newSQLiteCatalog(t)
	sweep := cleanupJob(t, catalog)
	sweep.handoffTimeout = 20 * time.Millisecond

	err := sweep.runJob(t.Context())

	if err == nil {
		t.Fatal("the job returned no error, want the timeout")
	}
	if !strings.Contains(err.Error(), "cleanup-1") {
		t.Errorf("error = %v, want the Job named", err)
	}
}

// A failed sweep names the failure in the log and fails the Job,
// because a Job that waited to be confirmed for rows it never deleted would
// time out with nothing to show.
func TestTheSweepLogsAFailureAndFailsTheJob(t *testing.T) {
	unwell := apiservertest.Start(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusInternalServerError)
		_, _ = w.Write([]byte("the agent is unwell"))
	}))
	var logged bytes.Buffer
	sweep := &sweeper{
		library: "house/movies",
		job:     "cleanup-1",
		catalog: NewCatalog(apiservertest.Host, unwell.Client()),
		log:     &logged,
	}

	if err := sweep.runJob(t.Context()); err == nil {
		t.Error("the job returned no error, want the failed sweep")
	}

	if !strings.Contains(logged.String(), "could not sweep house/movies") {
		t.Errorf("log = %q, want the failure named", logged.String())
	}
	if !strings.Contains(logged.String(), "the agent is unwell") {
		t.Errorf("log = %q, want the agent's own message", logged.String())
	}
}

// A catalog that answers the sweep and refuses the runs delete
// fails the Job, so a library that kept another worker's run is never
// reported as departed.
func TestTheSweepFailsWhenTheRunsStay(t *testing.T) {
	catalog, _ := newSQLiteCatalog(t)
	seedTwoLibrariesInEveryTable(t, catalog)
	var logged bytes.Buffer
	sweep := &sweeper{
		library: "house/movies",
		job:     "cleanup-1",
		catalog: refusingRunDeletes(t, catalog),
		log:     &logged,
	}

	if err := sweep.runJob(t.Context()); err == nil {
		t.Error("the job returned no error, want the refused delete")
	}
	if !strings.Contains(logged.String(), "could not sweep the runs of house/movies") {
		t.Errorf("log = %q, want the failure named", logged.String())
	}
}

// An agent that answers every write but the delete of the runs,
// which is the one write of the sweep with no batch behind it.
func refusingRunDeletes(t *testing.T, catalog *Catalog) *Catalog {
	t.Helper()
	return proxyCatalog(t, catalog, func(path string, body []byte) bool {
		return bytes.Contains(body, []byte("DELETE FROM runs"))
	})
}

// A catalog that refuses the cleanup's own run fails the Job,
// because a Job whose run never landed waits for a confirmation that
// cannot come.
func TestTheCleanupJobFailsWhenItCannotWriteItsRun(t *testing.T) {
	catalog, _ := newSQLiteCatalog(t)
	seedTwoLibrariesInEveryTable(t, catalog)
	sweep := &sweeper{
		library: "house/movies",
		job:     "cleanup-1",
		catalog: proxyCatalog(t, catalog, func(path string, body []byte) bool {
			return bytes.Contains(body, []byte("INSERT INTO runs"))
		}),
		log: &bytes.Buffer{},
	}

	if err := sweep.runJob(t.Context()); err == nil {
		t.Error("the job returned no error, want the refused run")
	}
}
