package main

// What these tests run: the confirmer against a catalog loaded with
// the shipped schema and the cr-sqlite bookkeeping a real agent holds, so
// the run stream, the version read, and the row it writes all run with no
// pod.

import (
	"bytes"
	"context"
	"io"
	"net/http"
	"strings"
	"testing"
	"testing/synctest"
	"time"

	"github.com/liken-sh/liken/kubernetes/apiservertest"
)

// The name every confirmer in these tests writes its row under.
const testConfirmerPod = "movies-catalog-0"

// One confirmer over this catalog. Each test runs in a synctest bubble,
// so the recheck and the backoff take no real time.
func testConfirmer(t *testing.T, catalog *Catalog, log io.Writer) *confirmer {
	t.Helper()
	return &confirmer{
		name:      testConfirmerPod,
		catalog:   catalog,
		log:       log,
		confirmed: map[string]bool{},
		pending:   map[string]finishedRun{},
	}
}

// Runs one confirmer for the life of the test, the way the
// container runs it for the life of the pod.
func serving(t *testing.T, work *confirmer) {
	t.Helper()
	ctx, stop := context.WithCancel(context.Background())
	done := make(chan struct{})
	go func() {
		defer close(done)
		work.serve(ctx)
	}()
	t.Cleanup(func() {
		stop()
		<-done
	})
}

// Writes the two rows a finished Job leaves: the run, and the run
// again naming the write that made it.
func finishedRunOf(t *testing.T, catalog *Catalog, library, worker, job string) libraryRun {
	t.Helper()
	run := libraryRun{Worker: worker, Job: job,
		Started: time.Unix(10, 0).UTC(), Finished: time.Unix(20, 0).UTC()}
	actor, version, err := catalog.UpsertRun(t.Context(), library, run)
	if err != nil {
		t.Fatal(err)
	}
	run.Actor, run.Version = actor, version
	if _, _, err := catalog.UpsertRun(t.Context(), library, run); err != nil {
		t.Fatal(err)
	}
	return run
}

// Stands until the catalog holds this pod's confirmation of one run
// at one version, and fails when it never does.
func awaitConfirmation(t *testing.T, catalog *Catalog, library, worker, job string, version int64) {
	t.Helper()
	deadline := time.After(scanTestTimeout)
	for {
		held, err := catalog.confirmedBy(t.Context(), library, worker, job, testConfirmerPod, version)
		if err == nil && held {
			return
		}
		select {
		case <-deadline:
			t.Fatalf("no confirmation of the %s run %s of %s", worker, job, library)
		case <-time.After(time.Millisecond):
		}
	}
}

// A finished run whose versions this copy holds is confirmed, and
// the confirmer names it in one log line.
func TestTheConfirmerConfirmsARunItsCopyHolds(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		catalog, _ := newSQLiteCatalog(t)
		log := &syncLog{}
		serving(t, testConfirmer(t, catalog, log))

		run := finishedRunOf(t, catalog, "house/movies", workerScan, "scan-1")

		awaitConfirmation(t, catalog, "house/movies", workerScan, "scan-1", run.Version)
		waitForLog(t, log, "confirmed the scan run scan-1 of house/movies")
	})
}

// A run whose versions this copy is missing stands unconfirmed
// until the gap fills, which is what keeps a Job from exiting before a
// standing copy holds its rows.
func TestTheConfirmerWaitsUntilItsCopyHoldsTheVersions(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		catalog, agent := newSQLiteCatalog(t)
		other := "1a2b3c4d-5e6f-4a7b-8c9d-0e1f2a3b4c5d"
		if _, _, err := catalog.UpsertRun(t.Context(), "house/movies", libraryRun{
			Worker: workerScan, Job: "scan-1", Finished: time.Unix(20, 0),
			Actor: other, Version: 12,
		}); err != nil {
			t.Fatal(err)
		}
		work := testConfirmer(t, catalog, io.Discard)
		serving(t, work)

		held, err := catalog.confirmedBy(t.Context(), "house/movies", workerScan, "scan-1", testConfirmerPod, 12)
		if err != nil {
			t.Fatal(err)
		}
		if held {
			t.Fatal("the confirmer confirmed a run whose versions its copy does not hold")
		}

		agent.holdVersion(t, other, 12)

		awaitConfirmation(t, catalog, "house/movies", workerScan, "scan-1", 12)
	})
}

// Hands one run to the confirmer the way the run stream does.
func streamRun(t *testing.T, work *confirmer, run finishedRun) {
	t.Helper()
	work.noteRun(t.Context(), []string{"library", "worker", "job", "actor", "version"},
		[]any{run.library, run.worker, run.job, run.actor, float64(run.version)}, false)
}

// A cleanup Job deletes the runs of its library, and the run stream
// carries each delete with the cells of the removed row. A delete is no
// run to confirm, so it writes no confirmation that would outlive the
// library, and it holds nothing for the recheck.
func TestADeletedRunIsNotConfirmed(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		catalog, _ := newSQLiteCatalog(t)
		run := finishedRunOf(t, catalog, "house/departed", workerScan, "scan-1")
		work := testConfirmer(t, catalog, io.Discard)

		work.noteRun(t.Context(), []string{"library", "worker", "job", "actor", "version"},
			[]any{"house/departed", workerScan, "scan-1", run.Actor, float64(run.Version)}, true)

		held, err := catalog.confirmedBy(t.Context(), "house/departed", workerScan, "scan-1",
			testConfirmerPod, run.Version)
		if err != nil {
			t.Fatal(err)
		}
		if held || len(work.waiting()) != 0 {
			t.Errorf("confirmed = %v, waiting = %v, want no confirmation and nothing held",
				held, work.waiting())
		}
	})
}

// A run the confirmer holds leaves the pending set when its runs row is
// deleted, because no Job waits on a run whose row is gone.
func TestADeletedRowTakesItsPendingRun(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		catalog, _ := newSQLiteCatalog(t)
		work := testConfirmer(t, catalog, io.Discard)
		run := finishedRun{library: "house/departed", worker: workerScan, job: "scan-1",
			actor: "1a2b3c4d-5e6f-4a7b-8c9d-0e1f2a3b4c5d", version: 12}
		streamRun(t, work, run)

		work.noteRun(t.Context(), []string{"library", "worker", "job", "actor", "version"},
			[]any{run.library, run.worker, run.job, run.actor, float64(run.version)}, true)

		if waiting := work.waiting(); len(waiting) != 0 {
			t.Errorf("waiting = %+v, want nothing once the row is deleted", waiting)
		}
	})
}

// A cleanup Job deletes a run the confirmer holds. The agent streams the
// delete, and the run leaves the pending set with no confirmation.
func TestARunDeletedFromTheCatalogLeavesThePendingSet(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		catalog, _ := newSQLiteCatalog(t)
		if _, _, err := catalog.UpsertRun(t.Context(), "house/departed", libraryRun{
			Worker: workerScan, Job: "scan-1", Finished: time.Unix(20, 0),
			Actor: "1a2b3c4d-5e6f-4a7b-8c9d-0e1f2a3b4c5d", Version: 12,
		}); err != nil {
			t.Fatal(err)
		}
		work := testConfirmer(t, catalog, io.Discard)
		serving(t, work)
		awaitWaiting(t, work, 1)

		if _, err := catalog.DeleteRuns(t.Context(), "house/departed"); err != nil {
			t.Fatal(err)
		}

		awaitWaiting(t, work, 0)
	})
}

// A delete clears its row's pending run, whatever run the delete
// carries. The pending run and the deleted one can differ, because the
// agent streams a row that moves from one run to the next as one change.
func TestADeleteClearsTheRowWhateverRunItCarries(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		catalog, _ := newSQLiteCatalog(t)
		work := testConfirmer(t, catalog, io.Discard)
		older := finishedRun{library: "house/movies", worker: workerScan, job: "scan-1",
			actor: "1a2b3c4d-5e6f-4a7b-8c9d-0e1f2a3b4c5d", version: 12}
		newer := finishedRun{library: "house/movies", worker: workerScan, job: "scan-2",
			actor: "2b3c4d5e-6f7a-4b8c-9d0e-1f2a3b4c5d6e", version: 15}
		streamRun(t, work, older)

		streamDelete(t, work, newer)

		awaitWaiting(t, work, 0)
	})
}

// A cleanup Job deletes its own run once a pod confirmed it. The
// confirmer drops its confirmation in answer, so the departed library
// keeps no row, and the drop is what tells the Job a standing pod holds
// the delete.
func TestTheConfirmerDropsTheConfirmationOfADeletedRun(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		catalog, agent := newSQLiteCatalog(t)
		serving(t, testConfirmer(t, catalog, io.Discard))
		run := finishedRunOf(t, catalog, "house/departed", workerCleanup, "departed-cleanup")
		awaitConfirmation(t, catalog, "house/departed", workerCleanup, "departed-cleanup", run.Version)

		if _, err := catalog.DeleteRun(t.Context(), "house/departed", workerCleanup); err != nil {
			t.Fatal(err)
		}

		awaitRowCount(t, agent, "confirmations", 0)
	})
}

// A confirmer can confirm a run in the moment after a cleanup Job
// deleted its row and before the stream carried the delete. The delete
// arrives after the confirmation, and it takes the confirmation.
func TestAConfirmationWrittenAfterItsRunWentIsDropped(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		catalog, agent := newSQLiteCatalog(t)
		work := testConfirmer(t, catalog, io.Discard)
		gone := finishedRun{library: "house/departed", worker: workerScan, job: "scan-1",
			actor: sqliteAgentActor, version: 12}
		if err := catalog.UpsertConfirmation(t.Context(), gone.library, gone.worker, gone.job,
			testConfirmerPod, gone.version, time.Unix(30, 0)); err != nil {
			t.Fatal(err)
		}

		streamDelete(t, work, gone)

		if got := agent.rowCount(t, "confirmations"); got != 0 {
			t.Errorf("confirmations holds %d rows, want the late one dropped", got)
		}
	})
}

// A delete made while no stream was open never reaches the confirmer
// as a delete. The next stream drops the confirmation when it opens.
func TestTheConfirmerDropsOrphansWhenItsStreamOpens(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		catalog, agent := newSQLiteCatalog(t)
		if err := catalog.UpsertConfirmation(t.Context(), "house/departed", workerCleanup,
			"departed-cleanup", "movies-catalog-1", 12, time.Unix(30, 0)); err != nil {
			t.Fatal(err)
		}

		serving(t, testConfirmer(t, catalog, io.Discard))

		awaitRowCount(t, agent, "confirmations", 0)
	})
}

// A delete drops only the confirmations whose run is gone. The
// confirmation of a run that stands is the proof a Job may still wait on.
func TestADeleteKeepsTheConfirmationOfARunThatStands(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		catalog, agent := newSQLiteCatalog(t)
		serving(t, testConfirmer(t, catalog, io.Discard))
		kept := finishedRunOf(t, catalog, "house/movies", workerScan, "scan-1")
		awaitConfirmation(t, catalog, "house/movies", workerScan, "scan-1", kept.Version)
		gone := finishedRunOf(t, catalog, "house/departed", workerScan, "scan-1")
		awaitConfirmation(t, catalog, "house/departed", workerScan, "scan-1", gone.Version)

		if _, err := catalog.DeleteRuns(t.Context(), "house/departed"); err != nil {
			t.Fatal(err)
		}

		awaitRowCount(t, agent, "confirmations", 1)
		awaitConfirmation(t, catalog, "house/movies", workerScan, "scan-1", kept.Version)
	})
}

// Hands one delete to the confirmer the way the run stream does.
func streamDelete(t *testing.T, work *confirmer, run finishedRun) {
	t.Helper()
	work.noteRun(t.Context(), []string{"library", "worker", "job", "actor", "version"},
		[]any{run.library, run.worker, run.job, run.actor, float64(run.version)}, true)
}

// The agent buffers changes before it streams them, so a hand-off's two
// quick writes arrive as one change from run A to run B. Run A waits on
// versions that have not arrived, and run B is confirmed at once. A
// cleanup Job then deletes the row, and A's versions arrive after it. The
// confirmer writes no confirmation for A, and B's confirmation stays.
func TestARunReplacedByARunConfirmedAtOnceIsNotConfirmedLater(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		catalog, agent := newSQLiteCatalog(t)
		b := finishedRunOf(t, catalog, "house/departed", workerScan, "scan-2")
		work := testConfirmer(t, catalog, io.Discard)
		runA := finishedRun{library: "house/departed", worker: workerScan, job: "scan-1",
			actor: "1a2b3c4d-5e6f-4a7b-8c9d-0e1f2a3b4c5d", version: 12}
		runB := finishedRun{library: "house/departed", worker: workerScan, job: "scan-2",
			actor: b.Actor, version: b.Version}
		streamRun(t, work, runA)
		streamRun(t, work, runB)
		streamDelete(t, work, runB)
		agent.holdVersion(t, runA.actor, runA.version)

		for _, run := range work.waiting() {
			work.recheck(t.Context(), run)
		}

		confirmedA, err := catalog.confirmedBy(t.Context(), runA.library, runA.worker, runA.job,
			testConfirmerPod, runA.version)
		if err != nil {
			t.Fatal(err)
		}
		confirmedB, err := catalog.confirmedBy(t.Context(), runB.library, runB.worker, runB.job,
			testConfirmerPod, runB.version)
		if err != nil {
			t.Fatal(err)
		}
		if confirmedA || !confirmedB {
			t.Errorf("confirmed A = %v, B = %v, want only B", confirmedA, confirmedB)
		}
	})
}

// Stands until the confirmer holds this many runs, and fails when it
// never does.
func awaitWaiting(t *testing.T, work *confirmer, want int) {
	t.Helper()
	deadline := time.After(scanTestTimeout)
	for len(work.waiting()) != want {
		select {
		case <-deadline:
			t.Fatalf("waiting = %+v, want %d runs", work.waiting(), want)
		case <-time.After(time.Millisecond):
		}
	}
}

// The recheck reads a copy of the pending set, and a delete can take the
// run out of the set while the recheck reads the catalog. The recheck
// then writes no confirmation, even when the copy holds the versions.
func TestTheRecheckConfirmsOnlyARunThatIsStillPending(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		catalog, _ := newSQLiteCatalog(t)
		written := finishedRunOf(t, catalog, "house/departed", workerScan, "scan-1")
		work := testConfirmer(t, catalog, io.Discard)
		run := finishedRun{library: "house/departed", worker: workerScan, job: "scan-1",
			actor: written.Actor, version: written.Version}

		work.recheck(t.Context(), run)

		held, err := catalog.confirmedBy(t.Context(), "house/departed", workerScan, "scan-1",
			testConfirmerPod, written.Version)
		if err != nil {
			t.Fatal(err)
		}
		if held {
			t.Error("the recheck confirmed a run that left the pending set")
		}
	})
}

// The events between one run stream and the next are gone, deletes
// among them. The confirmer forgets its pending runs when it opens the
// stream again, and the snapshot holds every run that still exists.
func TestTheConfirmerForgetsPendingRunsWhenTheStreamOpensAgain(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		catalog, _ := newSQLiteCatalog(t)
		log := &syncLog{}
		refusing := proxyCatalog(t, catalog, func(path string, body []byte) bool {
			return strings.HasSuffix(path, subscriptionsPath)
		})
		work := testConfirmer(t, refusing, log)
		work.place(finishedRun{library: "house/departed", worker: workerScan, job: "scan-1",
			actor: "1a2b3c4d-5e6f-4a7b-8c9d-0e1f2a3b4c5d", version: 12}, false)
		serving(t, work)

		waitForLog(t, log, "the run stream ended")

		awaitWaiting(t, work, 0)
	})
}

// A run stream that ends leaves no pending run behind for the backoff
// before the next stream, because the deletes in that time are lost.
func TestTheConfirmerForgetsPendingRunsWhenTheStreamEnds(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		// The agent streams one run and ends the stream. It refuses every
		// read, so the run stays pending and the failed read is in the log.
		agent := apiservertest.Start(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			if !strings.HasSuffix(r.URL.Path, subscriptionsPath) {
				w.WriteHeader(http.StatusInternalServerError)
				return
			}
			_, _ = w.Write([]byte(`{"columns":["library","worker","job","actor","version"]}` + "\n" +
				`{"row":[1,["house/movies","scan","scan-1","1a2b3c4d-5e6f-4a7b-8c9d-0e1f2a3b4c5d",12]]}` + "\n" +
				`{"eoq":{"time":0.1}}` + "\n"))
		}))
		log := &syncLog{}
		work := testConfirmer(t, NewCatalog(apiservertest.Host, agent.Client()), log)
		serving(t, work)

		waitForLog(t, log, "could not confirm the scan run scan-1")

		awaitWaiting(t, work, 0)
	})
}

// An agent that stops answering fails one confirmation after a bound,
// and never holds the run stream for ever.
func TestAnAgentThatHangsFailsTheConfirmation(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		// The handler also ends when the test does, because a server whose
		// caller gave up on a request body it never read can miss the cancel.
		stop := make(chan struct{})
		hung := apiservertest.Start(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			select {
			case <-r.Context().Done():
			case <-stop:
			}
		}))
		t.Cleanup(func() { close(stop) })
		work := testConfirmer(t, NewCatalog(apiservertest.Host, hung.Client()), io.Discard)
		started := time.Now()

		confirmed := work.settle(t.Context(), finishedRun{library: "house/movies", worker: workerScan,
			job: "scan-1", actor: "1a2b3c4d-5e6f-4a7b-8c9d-0e1f2a3b4c5d", version: 12})

		if confirmed {
			t.Error("the confirmer confirmed a run against an agent that never answered")
		}
		if waited := time.Since(started); waited != catalogWriteTimeout {
			t.Errorf("gave up after %s, want the write timeout of %s", waited, catalogWriteTimeout)
		}
	})
}

// The recheck can confirm a run while the stream's read of the same run
// still runs. The stream's hold that follows keeps nothing, because the
// run is already confirmed.
func TestAConfirmedRunIsNotHeldAgain(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		catalog, _ := newSQLiteCatalog(t)
		work := testConfirmer(t, catalog, io.Discard)
		run := finishedRun{library: "house/movies", worker: workerScan, job: "scan-1",
			actor: "1a2b3c4d-5e6f-4a7b-8c9d-0e1f2a3b4c5d", version: 12}
		work.mark(run)

		work.place(run, false)

		if waiting := work.waiting(); len(waiting) != 0 {
			t.Errorf("waiting = %+v, want nothing for a confirmed run", waiting)
		}
	})
}

// A retried pod of a Job that timed out writes the same runs row with
// a write of its own. The confirmer then waits on the newer run alone,
// because no pod waits on the older one.
func TestTheConfirmerWaitsOnTheNewestRunOfARow(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		catalog, _ := newSQLiteCatalog(t)
		work := testConfirmer(t, catalog, io.Discard)
		timedOut := finishedRun{library: "house/movies", worker: workerScan, job: "scan-1",
			actor: "1a2b3c4d-5e6f-4a7b-8c9d-0e1f2a3b4c5d", version: 12}
		retried := finishedRun{library: "house/movies", worker: workerScan, job: "scan-1",
			actor: "2b3c4d5e-6f7a-4b8c-9d0e-1f2a3b4c5d6e", version: 15}

		streamRun(t, work, timedOut)
		streamRun(t, work, retried)

		waiting := work.waiting()
		if len(waiting) != 1 || waiting[0] != retried {
			t.Errorf("waiting = %+v, want only %+v", waiting, retried)
		}
	})
}

// A recheck of the older run can end after the stream replaced it
// with the newer one. A recheck that cannot confirm the older run leaves
// the newer run pending.
func TestARecheckKeepsTheNewerRunOfARow(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		catalog, _ := newSQLiteCatalog(t)
		work := testConfirmer(t, catalog, io.Discard)
		timedOut := finishedRun{library: "house/movies", worker: workerScan, job: "scan-1",
			actor: "1a2b3c4d-5e6f-4a7b-8c9d-0e1f2a3b4c5d", version: 12}
		retried := finishedRun{library: "house/movies", worker: workerScan, job: "scan-1",
			actor: "2b3c4d5e-6f7a-4b8c-9d0e-1f2a3b4c5d6e", version: 15}
		streamRun(t, work, retried)

		work.settle(t.Context(), timedOut)

		waiting := work.waiting()
		if len(waiting) != 1 || waiting[0] != retried {
			t.Errorf("waiting = %+v, want only %+v", waiting, retried)
		}
	})
}

// A run that names no write is a run whose Job has not answered for
// itself yet, so no confirmer acts on it.
func TestTheConfirmerSkipsARunThatNamesNoWrite(t *testing.T) {
	cases := []struct {
		name    string
		columns []string
		cells   []any
	}{
		{
			name:    "a run with no version",
			columns: []string{"library", "worker", "job", "actor", "version"},
			cells:   []any{"house/movies", "scan", "scan-1", sqliteAgentActor, float64(0)},
		},
		{
			name:    "a row with no version column",
			columns: []string{"library", "worker", "job", "actor"},
			cells:   []any{"house/movies", "scan", "scan-1", sqliteAgentActor},
		},
		{
			name:    "a row with no library",
			columns: []string{"library", "worker", "job", "actor", "version"},
			cells:   []any{"", "scan", "scan-1", sqliteAgentActor, float64(4)},
		},
		{
			name:    "a row with no Job",
			columns: []string{"library", "worker", "job", "actor", "version"},
			cells:   []any{"house/movies", "scan", "", sqliteAgentActor, float64(4)},
		},
		{
			name:    "a library that is not a string",
			columns: []string{"library", "worker", "job", "actor", "version"},
			cells:   []any{float64(7), "scan", "scan-1", sqliteAgentActor, float64(4)},
		},
	}
	for _, testCase := range cases {
		t.Run(testCase.name, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				if _, ok := decodeFinishedRun(testCase.columns, testCase.cells); ok {
					t.Error("the confirmer read a run out of a row that names no write")
				}
			})
		})
	}
}

// The matcher prepends the primary key to the projection, so the
// confirmer reads every column by name.
func TestTheConfirmerReadsItsColumnsByName(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		run, ok := decodeFinishedRun(
			[]string{"worker", "library", "job", "actor", "version"},
			[]any{"scan", "house/movies", "scan-1", sqliteAgentActor, float64(4)})

		if !ok {
			t.Fatal("the confirmer read no run out of a row with its key columns first")
		}
		want := finishedRun{library: "house/movies", worker: "scan", job: "scan-1",
			actor: sqliteAgentActor, version: 4}
		if run != want {
			t.Errorf("run = %+v, want %+v", run, want)
		}
	})
}

// The confirmation of the Job before this one leaves with this
// one's arrival, so the table holds the newest run of each worker.
func TestTheConfirmerTakesTheOlderJobOfTheSameWorker(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		catalog, agent := newSQLiteCatalog(t)
		if err := catalog.UpsertConfirmation(t.Context(), "house/movies", workerScan, "scan-0",
			testConfirmerPod, 1, time.Unix(10, 0)); err != nil {
			t.Fatal(err)
		}
		serving(t, testConfirmer(t, catalog, io.Discard))

		run := finishedRunOf(t, catalog, "house/movies", workerScan, "scan-1")

		awaitConfirmation(t, catalog, "house/movies", workerScan, "scan-1", run.Version)
		awaitRowCount(t, agent, "confirmations", 1)
	})
}

// A retried pod of one Job carries the Job's name and writes a version
// of its own, so the confirmer confirms that run again and moves its row
// to the newer version. Without this, the retry would read the dead pod's
// confirmation as its own and exit with its rows unproved.
func TestTheConfirmerConfirmsARunAgainWhenItsVersionMoves(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		catalog, agent := newSQLiteCatalog(t)
		serving(t, testConfirmer(t, catalog, io.Discard))
		first := finishedRunOf(t, catalog, "house/movies", workerScan, "scan-1")
		awaitConfirmation(t, catalog, "house/movies", workerScan, "scan-1", first.Version)

		second := finishedRunOf(t, catalog, "house/movies", workerScan, "scan-1")

		if second.Version <= first.Version {
			t.Fatalf("the retry wrote version %d, want one past the pod before it", second.Version)
		}
		awaitConfirmation(t, catalog, "house/movies", workerScan, "scan-1", second.Version)
		awaitRowCount(t, agent, "confirmations", 1)
	})
}

// Stands until one table holds this many rows. The confirmer writes
// its row and takes the older Job's in two writes, so the count a test
// reads settles one write after the confirmation arrives.
func awaitRowCount(t *testing.T, agent *sqliteAgent, table string, want int) {
	t.Helper()
	deadline := time.After(scanTestTimeout)
	for {
		got := agent.rowCount(t, table)
		if got == want {
			return
		}
		select {
		case <-deadline:
			t.Fatalf("%s holds %d rows, want %d", table, got, want)
		case <-time.After(time.Millisecond):
		}
	}
}

// A run this pod already confirmed is left where it is, so a
// confirmer that started again writes no version for a row that stands.
func TestTheConfirmerLeavesAConfirmationItAlreadyWrote(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		catalog, agent := newSQLiteCatalog(t)
		run := finishedRunOf(t, catalog, "house/movies", workerScan, "scan-1")
		if err := catalog.UpsertConfirmation(t.Context(), "house/movies", workerScan, "scan-1",
			testConfirmerPod, run.Version, time.Unix(30, 0)); err != nil {
			t.Fatal(err)
		}
		before := agent.version
		work := testConfirmer(t, catalog, io.Discard)

		work.settle(t.Context(), finishedRun{library: "house/movies", worker: workerScan,
			job: "scan-1", actor: run.Actor, version: run.Version})

		if agent.version != before {
			t.Errorf("the catalog took %d writes, want none for a confirmation that stands",
				agent.version-before)
		}
	})
}

// A run the confirmer has already settled in this process is read
// no further, so one stream of changes costs one read per run.
func TestTheConfirmerSettlesEachRunOnce(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		catalog, _ := newSQLiteCatalog(t)
		run := finishedRunOf(t, catalog, "house/movies", workerScan, "scan-1")
		work := testConfirmer(t, catalog, io.Discard)
		held := finishedRun{library: "house/movies", worker: workerScan, job: "scan-1",
			actor: run.Actor, version: run.Version}

		work.settle(t.Context(), held)
		before := len(work.pending)
		work.settle(t.Context(), held)

		if before != 0 || len(work.pending) != 0 {
			t.Errorf("the confirmer holds %d runs, want none after it confirmed them", len(work.pending))
		}
		if !work.done(held.key()) {
			t.Error("the confirmer did not mark the run it confirmed")
		}
	})
}

// An agent that will not answer is one log line and a run held for
// the next recheck, never a run read as confirmed.
func TestAnAgentThatWillNotAnswerHoldsTheRun(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		catalog, agent := newSQLiteCatalog(t)
		run := finishedRunOf(t, catalog, "house/movies", workerScan, "scan-1")
		log := &bytes.Buffer{}
		work := testConfirmer(t, catalog, log)
		agent.queriesLeft = 1

		streamRun(t, work, finishedRun{library: "house/movies", worker: workerScan,
			job: "scan-1", actor: run.Actor, version: run.Version})

		if len(work.pending) != 1 {
			t.Errorf("the confirmer holds %d runs, want the one it could not read", len(work.pending))
		}
		if !strings.Contains(log.String(), "could not confirm the scan run scan-1") {
			t.Errorf("log = %q, want the failed read named", log.String())
		}
	})
}

// A confirmer built without a log writes nowhere, so the role runs
// in a test with no output of its own.
func TestAConfirmerWithNoLogWritesNothing(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		work := &confirmer{}

		work.logf("confirmed nothing")
	})
}

// The confirmer reads its pod name and the agent's address out of
// the environment, the only place a pod with no API credential learns them.
func TestTheConfirmerReadsItsPodOutOfTheEnvironment(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		t.Setenv(podNameVariable, testConfirmerPod)
		t.Setenv(catalogAPIVariable, "")
		log := &bytes.Buffer{}

		work := newConfirmer(log)

		if work.name != testConfirmerPod {
			t.Errorf("name = %q, want the pod the environment names", work.name)
		}
		if agentOf(t, work.catalog.copy).base != defaultCatalogAPI {
			t.Errorf("catalog = %q, want the loopback agent %s", agentOf(t, work.catalog.copy).base, defaultCatalogAPI)
		}
		if !strings.Contains(log.String(), testConfirmerPod) {
			t.Errorf("log = %q, want the copy it confirms against", log.String())
		}
	})
}

// A run stream that ends is opened again, so a confirmer whose
// agent dropped the stream keeps confirming.
func TestTheConfirmerOpensTheRunStreamAgain(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		catalog, _ := newSQLiteCatalog(t)
		log := &syncLog{}
		refused := 0
		flaky := proxyCatalog(t, catalog, func(path string, body []byte) bool {
			if !strings.HasSuffix(path, subscriptionsPath) {
				return false
			}
			refused++
			return refused == 1
		})
		work := testConfirmer(t, flaky, log)
		serving(t, work)
		waitForLog(t, log, "the run stream ended")

		run := finishedRunOf(t, catalog, "house/movies", workerScan, "scan-1")

		awaitConfirmation(t, catalog, "house/movies", workerScan, "scan-1", run.Version)
	})
}
