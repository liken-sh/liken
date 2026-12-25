package main

// What these tests prove: the runs table against the shipped
// schema, and the run stream a reporter follows.

import (
	"bytes"
	"io"
	"net/http"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/liken-sh/liken/kubernetes/apiservertest"
)

// A run written twice is one row, so the finished write replaces
// the started one and every library's runs read back sorted by worker.
func TestUpsertRunAgainstTheRealSchema(t *testing.T) {
	catalog, _ := newSQLiteCatalog(t)
	ctx := t.Context()
	started := time.Unix(1_700_000_000, 0).UTC()
	finished := started.Add(time.Minute)

	if _, _, err := catalog.UpsertRun(ctx, "house/movies",
		libraryRun{Worker: workerScan, Job: "scan-1", Started: started}); err != nil {
		t.Fatal(err)
	}
	if _, _, err := catalog.UpsertRun(ctx, "house/movies", libraryRun{
		Worker: workerScan, Job: "scan-1", Started: started, Finished: finished,
		Unidentified: 3, Removed: 7,
	}); err != nil {
		t.Fatal(err)
	}
	if _, _, err := catalog.UpsertRun(ctx, "house/movies",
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

	if _, _, err := catalog.UpsertRun(t.Context(), "house/movies",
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
			if _, _, err := catalog.UpsertRun(ctx, library,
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

// A stream of the shapes a subscription sends: the columns, the
// rows of the opening snapshot, the end of the snapshot, and the changes
// after it.
func subscriptionServer(t *testing.T, status int, body string) *Catalog {
	t.Helper()
	server := apiservertest.Start(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(status)
		_, _ = w.Write([]byte(body))
	}))
	return NewCatalog(apiservertest.Host, server.Client())
}

// Every row of the snapshot and every change after it names its
// library, read by the column name because the agent's matcher prepends
// the primary key to the projection.
func TestSubscribeRunsNamesTheLibraryOfEveryRowAndChange(t *testing.T) {
	body := `{"columns":["library","worker","job","started","finished","unidentified","removed"]}` + "\n" +
		`{"row":[1,["house/movies","scan","scan-1",10,20,0,0]]}` + "\n" +
		`{"eoq":{"time":0.1,"change_id":4}}` + "\n" +
		`{"change":["update",1,["house/series","scan","scan-2",30,40,1,2],5]}` + "\n" +
		`{"change":["delete",2,["house/departed","cleanup","cleanup-1",30,40,0,0],6]}` + "\n"

	catalog := subscriptionServer(t, http.StatusOK, body)

	var named []string
	ready := 0
	if err := catalog.subscribeRuns(t.Context(), func() { ready++ }, func(library string) {
		named = append(named, library)
	}); err != nil {
		t.Fatal(err)
	}

	want := []string{"house/movies", "house/series", "house/departed"}
	if !slices.Equal(named, want) {
		t.Errorf("named = %v, want %v", named, want)
	}
	if ready != 1 {
		t.Errorf("the snapshot ended %d times, want once", ready)
	}
}

// The matcher prepends the primary key to the projection, so a
// reader that counted cells would read the wrong column.
func TestSubscribeRunsReadsTheLibraryPastPrependedKeyColumns(t *testing.T) {
	body := `{"columns":["worker","library","job","started","finished","unidentified","removed"]}` + "\n" +
		`{"change":["insert",1,["scan","house/movies","scan-1",10,20,0,0],5]}` + "\n"
	catalog := subscriptionServer(t, http.StatusOK, body)

	var named []string
	if err := catalog.subscribeRuns(t.Context(), func() {}, func(library string) {
		named = append(named, library)
	}); err != nil {
		t.Fatal(err)
	}
	if want := []string{"house/movies"}; !slices.Equal(named, want) {
		t.Errorf("named = %v, want %v", named, want)
	}
}

// A stream that carries no library, or that ends in an error or a
// refusal, is an error the caller answers with a fresh stream.
func TestSubscribeReadsWhatItCanAndSurfacesTheRest(t *testing.T) {
	cases := []struct {
		name    string
		status  int
		body    string
		named   []string
		wantErr bool
	}{
		{
			name:   "a row with no library column",
			status: http.StatusOK,
			body:   `{"columns":["worker"]}` + "\n" + `{"row":[1,["scan"]]}` + "\n",
		},
		{
			name:   "a row shorter than its columns",
			status: http.StatusOK,
			body:   `{"columns":["library","worker"]}` + "\n" + `{"row":[1,[]]}` + "\n",
		},
		{
			name:   "a row that is not a pair",
			status: http.StatusOK,
			body:   `{"columns":["library"]}` + "\n" + `{"row":[1]}` + "\n",
		},
		{
			name:   "an event of no kind the reader acts on",
			status: http.StatusOK,
			body:   `{"notify":["update",[1]]}` + "\n",
		},
		{
			name:    "an error event",
			status:  http.StatusOK,
			body:    `{"error":"no such table: runs"}` + "\n",
			wantErr: true,
		},
		{
			name:    "a line that is not JSON",
			status:  http.StatusOK,
			body:    "not json\n",
			wantErr: true,
		},
		{
			name:    "columns that are not a list",
			status:  http.StatusOK,
			body:    `{"columns":"library"}` + "\n",
			wantErr: true,
		},
		{
			name:    "cells that are not a list",
			status:  http.StatusOK,
			body:    `{"columns":["library"]}` + "\n" + `{"row":[1,"house/movies"]}` + "\n",
			wantErr: true,
		},
		{
			name:    "a refused subscription",
			status:  http.StatusInternalServerError,
			body:    "the agent is unwell",
			wantErr: true,
		},
	}
	for _, testCase := range cases {
		t.Run(testCase.name, func(t *testing.T) {
			catalog := subscriptionServer(t, testCase.status, testCase.body)
			var named []string
			err := catalog.subscribeRuns(t.Context(), func() {}, func(library string) {
				named = append(named, library)
			})
			if (err != nil) != testCase.wantErr {
				t.Errorf("error = %v, want an error: %v", err, testCase.wantErr)
			}
			if !slices.Equal(named, testCase.named) {
				t.Errorf("named = %v, want %v", named, testCase.named)
			}
		})
	}
}

// An agent that answers everything the catalog it fronts answers,
// except the requests the test refuses, so a test drives one failed write
// in the middle of a Job.
func proxyCatalog(t *testing.T, catalog *Catalog, refuse func(path string, body []byte) bool) *Catalog {
	t.Helper()
	agent := agentOf(t, catalog.copy)
	server := apiservertest.Start(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		body, _ := io.ReadAll(r.Body)
		if refuse(r.URL.Path, body) {
			w.WriteHeader(http.StatusInternalServerError)
			return
		}
		// The forwarded request carries the caller's own context, so a
		// caller that gives up ends the request behind the proxy too. Without
		// it, a subscription the caller dropped holds this server open for
		// ever and the test's own shutdown waits on it.
		forward, err := http.NewRequestWithContext(r.Context(), http.MethodPost,
			agent.base+r.URL.Path, bytes.NewReader(body))
		if err != nil {
			w.WriteHeader(http.StatusBadGateway)
			return
		}
		forward.Header.Set("Content-Type", "application/json")
		answer, err := agent.http.Do(forward)
		if err != nil {
			w.WriteHeader(http.StatusBadGateway)
			return
		}
		defer answer.Body.Close()
		w.WriteHeader(answer.StatusCode)
		streamBack(w, answer.Body)
	}))
	return NewCatalog(apiservertest.Host, server.Client())
}

// Copies an answer back as it arrives and flushes each piece, so a
// subscription that stays open reaches the caller through the proxy the
// way it reaches it from the agent.
func streamBack(w http.ResponseWriter, body io.Reader) {
	flusher, _ := w.(http.Flusher)
	buffer := make([]byte, 4096)
	for {
		read, err := body.Read(buffer)
		if read > 0 {
			if _, err := w.Write(buffer[:read]); err != nil {
				return
			}
			if flusher != nil {
				flusher.Flush()
			}
		}
		if err != nil {
			return
		}
	}
}

// A catalog that records every statement a Job posts and forwards
// every request to a real agent, so one test reads the writes and the
// subscription both.
func recordingProxy(t *testing.T, catalog *Catalog) (*Catalog, *catalogRecorder) {
	t.Helper()
	recorder := &catalogRecorder{}
	return proxyCatalog(t, catalog, func(path string, body []byte) bool {
		if strings.HasSuffix(path, transactionsPath) {
			recorder.mu.Lock()
			recorder.requests = append(recorder.requests, parseStatements(body))
			recorder.mu.Unlock()
		}
		return false
	}), recorder
}

// A row the read cannot make a run of is skipped, so one row of a
// shape this operator did not write never costs the reporter the rest of
// the table.
func TestRunsSkipsARowItCannotRead(t *testing.T) {
	cases := []struct {
		name string
		row  string
	}{
		{name: "a row shorter than the columns", row: `{"row":[1,["house/movies","scan"]]}`},
		{name: "a library that is not a string", row: `{"row":[1,[7,"scan","scan-1",10,20,0,0,"","",0]]}`},
	}
	for _, testCase := range cases {
		t.Run(testCase.name, func(t *testing.T) {
			body := `{"columns":["library","worker","job","started","finished","unidentified","removed","failure","actor","version"]}` + "\n" +
				testCase.row + "\n" +
				`{"row":[2,["house/series","scan","scan-2",10,20,0,0,"","",0]]}` + "\n" +
				`{"eoq":{"time":0.1}}` + "\n"
			catalog := subscriptionServer(t, http.StatusOK, body)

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
