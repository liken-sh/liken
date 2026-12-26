package main

import (
	"sync"
	"testing"
	"testing/synctest"
	"time"
)

func TestFollowUpdatesFailsOnACatalogThatRefuses(t *testing.T) {
	if err := refusingEverything().followUpdates(t.Context(), "movies", func() {}, func() {}); err == nil {
		t.Error("the stream returned no error, want the refusal")
	}
}

// A row written to a table reaches that table's stream, which is the
// signal the reporter republishes on, and no other table's stream.
func TestAWriteReachesItsOwnTablesUpdateStream(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		catalog, _ := newSQLiteCatalog(t)
		movies := make(chan struct{}, 4)
		series := make(chan struct{}, 4)
		var streams sync.WaitGroup
		for table, changes := range map[string]chan struct{}{"movies": movies, "series": series} {
			streams.Add(1)
			opened := make(chan struct{})
			go func() {
				defer streams.Done()
				_ = catalog.followUpdates(t.Context(), table,
					sync.OnceFunc(func() { close(opened) }),
					func() { changes <- struct{}{} })
			}()
			<-opened
		}
		t.Cleanup(streams.Wait)

		if err := upsertWalk(t.Context(), catalog,
			walkOfOneTitle("house/movies", "movie:tmdb:1", "One (2001)", "movie:path:one-2001")); err != nil {
			t.Fatal(err)
		}

		select {
		case <-movies:
		case <-time.After(scanTestTimeout):
			t.Fatal("the write never reached the movies stream")
		}
		select {
		case <-series:
			t.Error("the write reached the stream of a table it did not name")
		case <-time.After(50 * time.Millisecond):
		}
	})
}
