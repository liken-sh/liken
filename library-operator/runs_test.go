package main

// What these tests prove: the runs table against the shipped
// schema, and the run stream a reporter follows.

import (
	"testing"
	"time"
)

// A run written twice is one row, so the finished write replaces
// the started one and every library's runs read back sorted by worker.
func TestUpsertRunAgainstTheRealSchema(t *testing.T) {
	catalog, _ := newSQLiteCatalog(t)
	ctx := t.Context()
	started := time.Unix(1_700_000_000, 0).UTC()
	finished := started.Add(time.Minute)

	if err := catalog.UpsertRun(ctx, "house/movies",
		libraryRun{Worker: workerScan, Job: "scan-1", Started: started}); err != nil {
		t.Fatal(err)
	}
	if err := catalog.UpsertRun(ctx, "house/movies", libraryRun{
		Worker: workerScan, Job: "scan-1", Started: started, Finished: finished,
		Unidentified: 3, Removed: 7,
	}); err != nil {
		t.Fatal(err)
	}
	if err := catalog.UpsertRun(ctx, "house/movies",
		libraryRun{Worker: workerCleanup, Job: "cleanup-1", Started: started}); err != nil {
		t.Fatal(err)
	}

	runs, err := catalog.Runs(ctx)
	if err != nil {
		t.Fatal(err)
	}
	held := runs["house/movies"]
	if len(held) != 2 {
		t.Fatalf("runs = %+v, want the scan and the cleanup", held)
	}
	if held[0].Worker != workerCleanup || held[1].Worker != workerScan {
		t.Errorf("runs = %+v, want them sorted by worker", held)
	}
	want := libraryRun{
		Worker: workerScan, Job: "scan-1", Started: started, Finished: finished,
		Unidentified: 3, Removed: 7,
	}
	if held[1] != want {
		t.Errorf("scan run = %+v, want %+v", held[1], want)
	}
}

// A run that has not finished carries no finish time, so the
// reporter reads a walk that is still running.
func TestARunningRunHasNoFinishTime(t *testing.T) {
	catalog, _ := newSQLiteCatalog(t)
	started := time.Unix(1_700_000_000, 0).UTC()

	if err := catalog.UpsertRun(t.Context(), "house/movies",
		libraryRun{Worker: workerScan, Job: "scan-1", Started: started}); err != nil {
		t.Fatal(err)
	}

	runs, err := catalog.Runs(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	run := runs["house/movies"][0]
	if !run.Started.Equal(started) {
		t.Errorf("started = %v, want %v", run.Started, started)
	}
	if !run.Finished.IsZero() {
		t.Errorf("finished = %v, want no finish time", run.Finished)
	}
}

// The delete takes every worker's row for one library and leaves
// every other library's runs where they are.
func TestDeleteRunsTakesOneLibrary(t *testing.T) {
	catalog, _ := newSQLiteCatalog(t)
	ctx := t.Context()
	for _, library := range []string{"house/movies", "house/series"} {
		for _, worker := range []string{workerScan, workerCleanup} {
			if err := catalog.UpsertRun(ctx, library,
				libraryRun{Worker: worker, Job: "job-1", Started: time.Unix(10, 0)}); err != nil {
				t.Fatal(err)
			}
		}
	}

	removed, err := catalog.DeleteRuns(ctx, "house/movies")
	if err != nil {
		t.Fatal(err)
	}
	if removed != 2 {
		t.Errorf("removed = %d, want the two runs of the departed library", removed)
	}

	runs, err := catalog.Runs(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if len(runs["house/movies"]) != 0 {
		t.Errorf("the departed library holds %+v, want no runs", runs["house/movies"])
	}
	if len(runs["house/series"]) != 2 {
		t.Errorf("the surviving library holds %+v, want both runs", runs["house/series"])
	}
}

// A row the read cannot make a run of is skipped, so one row of a
// shape this operator did not write never costs the reporter the rest of
// the table.
func TestRunsSkipsARowItCannotRead(t *testing.T) {
	cases := []struct {
		name string
		row  []any
	}{
		{name: "a row shorter than the columns", row: []any{"house/movies", "scan"}},
		{name: "a library that is not a string", row: []any{int64(7), "scan", "scan-1", int64(10), int64(20), int64(0), int64(0), ""}},
	}
	for _, testCase := range cases {
		t.Run(testCase.name, func(t *testing.T) {
			catalog := catalogOver(&stubCopy{read: func(statement) ([][]any, error) {
				return [][]any{testCase.row,
					{"house/series", "scan", "scan-2", int64(10), int64(20), int64(0), int64(0), ""}}, nil
			}})

			runs, err := catalog.Runs(t.Context())
			if err != nil {
				t.Fatal(err)
			}
			if len(runs) != 1 || len(runs["house/series"]) != 1 {
				t.Errorf("runs = %+v, want the one row the read could make a run of", runs)
			}
		})
	}
}
