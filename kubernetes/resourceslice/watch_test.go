package resourceslice

import (
	"slices"
	"testing"
	"testing/synctest"
	"time"
)

func TestUnchangedPassesReadOnlyTheWatch(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		s := newServer(t, published("10", "screen", 2))
		for range 60 {
			s.ensure(Unchanged, device{"screen"})
		}
		direct := len(s.sent())
		s.start()
		for range 60 {
			s.ensure(Unchanged, device{"screen"})
		}
		watched := s.sent()
		t.Logf("60 unchanged passes without a watch sent %d GETs. With a watch the requests were %v", direct, watched)
		if direct != 60 || !slices.Equal(watched, []string{"WATCH"}) {
			t.Fatal("expected 60 direct GETs and one streaming list")
		}
	})
}

func TestTheWatchWakesForAnotherPublishersChanges(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		s := newServer(t, nil)
		s.start()
		s.checkWakes(1)
		s.deliver("ADDED", published("11", "one", 1))
		s.checkWakes(1)
		s.deliver("MODIFIED", published("12", "one", 1))
		s.checkWakes(0)
		s.deliver("MODIFIED", published("13", "two", 2))
		s.checkWakes(1)
		s.ensure(Unchanged, device{"two"})
		s.deliver("DELETED", published("14", "two", 2))
		s.checkWakes(1)
		s.ensure(Absent)
		s.checkRequests("WATCH")
	})
}

func TestAForbiddenWatchUsesDirectReadsUntilRecovery(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		s := newServer(t, published("10", "one", 1))
		s.watchFailure.Store(403)
		s.start()
		s.checkWakes(1)
		s.checkRequests("WATCH", "LIST", "WATCH")
		s.current = published("11", "two", 2)
		s.ensure(Unchanged, device{"two"})
		s.checkRequests("GET")

		s.watchFailure.Store(0)
		time.Sleep(time.Minute)
		synctest.Wait()
		s.sent()
		s.ensure(Unchanged, device{"two"})
		s.ensure(Unchanged, device{"two"})
		s.checkRequests("GET")
	})
}

func TestARecoveredWatchReadsAheadOfItsStream(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		s := newServer(t, published("10", "one", 1))
		s.start()
		s.checkWakes(1)
		time.Sleep(2 * time.Second)
		s.watchFailure.Store(503)
		s.events <- ""
		time.Sleep(time.Minute)
		synctest.Wait()
		s.sent()
		s.ensure(Unchanged, device{"one"})
		s.checkRequests("GET")

		s.watchFailure.Store(0)
		time.Sleep(time.Minute)
		synctest.Wait()
		s.checkWakes(1)
		s.current = published("11", "two", 2)
		s.sent()
		s.ensure(Unchanged, device{"two"})
		s.checkRequests("GET")
		s.deliver("MODIFIED", s.current)
		s.ensure(Unchanged, device{"two"})
		s.checkRequests()
	})
}

func TestWatchResumesAndRelistsAfterExpiry(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		s := newServer(t, published("10", "one", 1))
		s.start()
		s.checkWakes(1)
		time.Sleep(2 * time.Second)
		s.events <- ""
		time.Sleep(time.Minute)
		synctest.Wait()
		s.checkWakes(0)
		s.ensure(Unchanged, device{"one"})
		s.checkRequests("WATCH", "WATCH")

		s.current = nil
		s.events <- `{"type":"ERROR","object":{"apiVersion":"v1","kind":"Status","status":"Failure","reason":"Expired","code":410}}`
		time.Sleep(time.Minute)
		synctest.Wait()
		s.checkWakes(1)
		s.ensure(Absent)
		if got := s.reopens.Load(); got != 2 {
			t.Fatalf("watch reopened %d times, want 2", got)
		}
	})
}
