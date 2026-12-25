package main

import (
	"testing"
	"testing/synctest"
	"time"
)

func TestMissingChangedCannotPassAtTheDeadline(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		db := fixture(t)
		var f follower
		must(t, f.advance(t.Context(), db, "7", 0))
		editForTest(t, t.Context(), db, "end-1", "node-1")
		editForTest(t, t.Context(), db, "end-2", "node-2")
		s, err := f.dump(t.Context(), db, 2)
		must(t, err)
		if s.Cursor != 0 || s.Seq != 2 || len(s.Rows) != 2 || len(s.Followed) != 0 {
			t.Fatal(s)
		}
	})
}

func TestCoalescedChangedReleasesBarrier(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		db := fixture(t)
		var f follower
		must(t, f.advance(t.Context(), db, "7", 0))
		editForTest(t, t.Context(), db, "end-1", "node-1")
		editForTest(t, t.Context(), db, "end-2", "node-2")
		// Both markers are already visible but the follower has not advanced.
		done := make(chan error, 1)
		go func() { synctest.Wait(); done <- f.advance(t.Context(), db, "7", 2) }()
		start := time.Now()
		s, err := f.dump(t.Context(), db, 2)
		must(t, err)
		// Join the fake notifier before the database is closed.
		select {
		case err := <-done:
			must(t, err)
		case <-time.After(time.Second):
			t.Fatal("notification blocked")
		}
		if s.Cursor != 2 || len(s.Followed) != 2 || time.Since(start) != 0 {
			t.Fatal(s)
		}
	})
}
