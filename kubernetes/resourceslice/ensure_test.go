package resourceslice

import (
	"errors"
	"slices"
	"testing"
	"testing/synctest"

	"github.com/liken-sh/liken/kubernetes/apiclient"
	"github.com/liken-sh/liken/kubernetes/memo"
)

func TestAPassReadsItsWriteUntilTheEchoArrives(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		s := newServer(t, nil)
		s.start()
		s.checkWakes(1)
		s.ensure(Absent)
		created := s.ensure(Created, device{"one"})
		if key := memo.Key(s.current.GetObjectMeta()); key != name {
			t.Fatalf("created slice %q, want %q", key, name)
		}
		if created.Generation != 1 || !slices.Equal(s.current.Metadata.OwnerReferences, []OwnerReference{{UID: "node-uid"}}) {
			t.Fatalf("created %+v, want generation 1 owned by the Node", s.current)
		}
		s.ensure(Unchanged, device{"one"})
		s.checkRequests("WATCH", "POST", "GET")
		s.deliver("ADDED", s.current)
		s.checkWakes(0)
		updated := s.ensure(Updated, device{"two"})
		if updated.Generation != 2 || !slices.Equal(updated.Previous, []device{{"one"}}) || s.current.Spec.Pool.Generation != 2 {
			t.Fatalf("update = %+v, want generation 2 replacing one", updated)
		}
		s.ensure(Unchanged, device{"two"})
		s.checkRequests("PUT", "GET")
		s.deliver("MODIFIED", s.current)
		s.checkWakes(0)
		s.ensure(Unchanged, device{"two"})
		s.checkRequests()
	})
}

func TestADeletedSliceStaysGoneBeforeTheEchoArrives(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		s := newServer(t, published("10", "one", 1))
		s.start()
		s.ensure(Deleted)
		s.ensure(Absent)
		s.ensure(Created, device{"one"})
		s.checkRequests("WATCH", "DELETE", "GET", "GET", "POST")
	})
}

func (s *sliceServer) attempt(devices ...device) error {
	_, err := Ensure(s.watch, s.client, node, driver, OwnerReference{}, devices, slices.Equal)
	return err
}

func TestAStaleWriterLeavesTheNewSliceAlone(t *testing.T) {
	for _, tc := range []struct {
		name    string
		devices []device
		method  string
	}{
		{"update", []device{{"other"}}, "PUT"},
		{"delete", nil, "DELETE"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				s := newServer(t, published("10", "one", 1))
				s.start()
				s.current = published("11", "two", 2)
				if err := s.attempt(tc.devices...); !errors.Is(err, apiclient.ErrConflict) {
					t.Fatalf("a stale %s returned %v, want conflict", tc.method, err)
				}
				s.ensure(Unchanged, device{"two"})
				s.checkRequests("WATCH", tc.method, "GET")
			})
		})
	}
}

func TestAnAlreadyDeletedSliceNeedsNoRetry(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		s := newServer(t, published("10", "one", 1))
		s.start()
		s.current = nil
		s.ensure(Deleted)
		s.checkRequests("WATCH", "DELETE")
	})
}

func TestAWatchedWriteWithoutAVersionForcesTheNextRead(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		s := newServer(t, published("10", "one", 1))
		s.start()
		s.writeReply = "{}"
		s.ensure(Updated, device{"two"})
		s.ensure(Unchanged, device{"two"})
		s.deliver("MODIFIED", s.current)
		s.ensure(Unchanged, device{"two"})
		s.checkRequests("WATCH", "PUT", "GET")
	})
}

func TestARefreshSeesChangesTheWatchHasNotDelivered(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		s := newServer(t, published("10", "one", 1))
		s.start()
		s.current = published("11", "two", 2)
		s.watch.Refresh()
		s.readFailure = 403
		if err := s.attempt(device{"two"}); !errors.Is(err, apiclient.ErrForbidden) {
			t.Fatalf("read returned %v, want forbidden", err)
		}
		s.readFailure = 0
		s.ensure(Unchanged, device{"two"})
		s.deliver("MODIFIED", s.current)
		s.ensure(Unchanged, device{"two"})
		s.checkRequests("WATCH", "GET", "GET")
	})
}

func TestADirectWriteNeedsNoResponse(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		s := newServer(t, nil)
		s.watch.Refresh()
		s.writeReply = "not JSON"
		s.ensure(Created, device{"one"})
		s.ensure(Updated, device{"two"})
		s.ensure(Deleted)
		s.ensure(Absent)
		s.checkRequests("GET", "POST", "GET", "PUT", "GET", "DELETE", "GET")
	})
}

func TestAWatchCannotPublishAnotherSlice(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		s := newServer(t, nil)
		s.start()
		_, err := Ensure(s.watch, s.client, "other", driver, OwnerReference{}, []device{{"one"}}, slices.Equal)
		if err == nil {
			t.Fatal("published a slice from the wrong watch")
		}
		s.checkRequests("WATCH")
	})
}

func (s *sliceServer) delayResponse() <-chan error {
	s.beforeReply = make(chan struct{})
	done := make(chan error, 1)
	go func() { done <- s.attempt(device{"two"}) }()
	synctest.Wait()
	return done
}

func TestAnEchoArrivesBeforeTheWriteReturns(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		s := newServer(t, published("10", "one", 1))
		s.start()
		s.checkWakes(1)
		done := s.delayResponse()
		s.deliver("MODIFIED", s.current)
		close(s.beforeReply)
		if err := <-done; err != nil {
			t.Fatal(err)
		}
		s.ensure(Unchanged, device{"two"})
		s.checkRequests("WATCH", "PUT")
		s.checkWakes(0)
	})
}

func TestALostResponseDoesNotHideAnEarlyWatchEvent(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		s := newServer(t, published("10", "one", 1))
		s.start()
		s.checkWakes(1)
		s.writeReply = "{"
		done := s.delayResponse()
		s.deliver("MODIFIED", s.current)
		close(s.beforeReply)
		if err := <-done; err == nil {
			t.Fatal("the server cut the response short but Ensure succeeded")
		}
		s.checkWakes(1)
		s.ensure(Unchanged, device{"two"})
		s.checkRequests("WATCH", "PUT", "GET")
	})
}

func TestAConcurrentPrepareSeesThePassThatJustPublished(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		s := newServer(t, published("10", "one", 1))
		s.start()
		done := s.delayResponse()
		prepared := make(chan error, 1)
		go func() { prepared <- s.attempt(device{"two"}) }()
		close(s.beforeReply)
		if err := <-done; err != nil {
			t.Fatal(err)
		}
		if err := <-prepared; err != nil {
			t.Fatal(err)
		}
		s.checkRequests("WATCH", "PUT", "GET")
	})
}

func TestAnUnencodableDeviceLeavesTheSliceAlone(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		s := newServer(t, nil)
		s.start()
		_, err := Ensure(s.watch, s.client, node, driver, OwnerReference{}, []complex128{1i}, slices.Equal)
		if err == nil {
			t.Fatal("Ensure accepted a device JSON cannot encode")
		}
		s.checkRequests("WATCH")
	})
}
