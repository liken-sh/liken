package informer

import (
	"context"
	"io"
	"sync/atomic"
	"syscall"
	"testing"
	"testing/synctest"
	"time"
)

// closeWatches ends each open watch, as an API server does that restarts.
func (s *watchServer) closeWatches() {
	s.server.SetDown(true)
	s.server.SetDown(false)
}

// client-go hides these failures of a watch request: after its retries it
// returns a watch with no events and no error. A caller that needs a current
// store must still learn of each one, and the watch must work again without
// help once the API server does.
func TestAWatchThatIsNeverAnsweredIsNotSynced(t *testing.T) {
	cases := []struct {
		name    string
		failure error
	}{
		{"the API server accepts the request and never answers", nil},
		{"each connection times out", context.DeadlineExceeded},
		{"each connection ends without an answer", io.EOF},
		{"each connection is reset", syscall.ECONNRESET},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				server := newWatchServer(thingsPath, [][]thing{{newThing("a", "7", 1)}})
				client := testWatcher(t, server)
				var reopened, recovered atomic.Int64
				c := Start(t.Context(), client, Source{Resource: thingResource}, Options{
					UnreadyOnWatchError: true,
					Reopened:            func() { reopened.Add(1) },
					Recovered:           func() { recovered.Add(1) },
				})
				// A watch that ends within its first second is a failure of
				// its own, and the reflector waits after it.
				time.Sleep(time.Minute)
				synctest.Wait()

				server.failing(serverSilent)
				server.network.failing(tc.failure)
				server.closeWatches()
				for second := range 120 {
					time.Sleep(time.Second)
					synctest.Wait()
					if after := time.Duration(second+1) * time.Second; after > answerTime && c.Synced() {
						t.Fatalf("Synced() = true %s after the watch ended, want false until the API server accepts another", after)
					}
				}
				if server.failed()+server.network.failed() < 2 || reopened.Load() != 0 || recovered.Load() != 0 {
					t.Errorf("the API server is silent, and there were %d requests, %d reopened watches, and %d recoveries; want at least 2, 0, and 0",
						server.failed()+server.network.failed(), reopened.Load(), recovered.Load())
				}

				server.failing(0)
				server.network.failing(nil)
				time.Sleep(time.Minute)
				synctest.Wait()
				if !c.Synced() || reopened.Load() != 1 || recovered.Load() != 1 {
					t.Errorf("a minute after the API server returned, Synced() = %v with %d reopened watches and %d recoveries; want true, 1, and 1",
						c.Synced(), reopened.Load(), recovered.Load())
				}
			})
		})
	}
}

// Without the option, the operator works on from the store. It still has to
// get a watch that works once the API server answers again.
func TestAnUnansweredWatchKeepsAnOrdinaryCollectionSynced(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		server := newWatchServer(thingsPath, [][]thing{{newThing("a", "7", 1)}})
		client := testWatcher(t, server)
		var reopened atomic.Int64
		c := Start(t.Context(), client, Source{Resource: thingResource}, Options{Reopened: func() { reopened.Add(1) }})
		time.Sleep(time.Minute)
		synctest.Wait()
		server.failing(serverSilent)
		server.closeWatches()
		time.Sleep(2 * time.Minute)
		synctest.Wait()
		if !c.Synced() {
			t.Error("Synced() = false while the API server is silent, want true without UnreadyOnWatchError")
		}
		server.failing(0)
		time.Sleep(time.Minute)
		synctest.Wait()
		if reopened.Load() != 1 {
			t.Errorf("a minute after the API server returned, %d watches were reopened, want 1", reopened.Load())
		}
	})
}

// An answer that is only slow makes the store out of date for a while too. A
// caller can have put off work in that time, so Recovered has to run.
func TestALateAnswerCallsRecovered(t *testing.T) {
	cases := []struct {
		name                string
		unreadyOnWatchError bool
		wantRecovered       int64
	}{
		{"UnreadyOnWatchError set", true, 1},
		{"UnreadyOnWatchError unset", false, 0},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				server := newWatchServer(thingsPath, [][]thing{{newThing("a", "7", 1)}}, []string{awaitGate})
				var recovered atomic.Int64
				c := Start(t.Context(), testWatcher(t, server), Source{Resource: thingResource}, Options{
					UnreadyOnWatchError: tc.unreadyOnWatchError,
					Recovered:           func() { recovered.Add(1) },
				})
				time.Sleep(time.Minute)
				synctest.Wait()

				server.watchGate = make(chan struct{})
				close(server.gate)
				time.Sleep(answerTime + time.Second)
				synctest.Wait()
				if c.Synced() == tc.unreadyOnWatchError {
					t.Errorf("Synced() = %v while the answer is late, want %v", c.Synced(), !tc.unreadyOnWatchError)
				}
				close(server.watchGate)
				synctest.Wait()
				if !c.Synced() || recovered.Load() != tc.wantRecovered {
					t.Errorf("after the answer, Synced() = %v and Recovered ran %d times, want true and %d", c.Synced(), recovered.Load(), tc.wantRecovered)
				}
			})
		})
	}
}

// The API server ends each watch after some minutes, and a quiet collection
// sends nothing in between. Neither is a failure.
func TestAHealthyWatchStaysSynced(t *testing.T) {
	cases := []struct {
		name         string
		script       []string
		wantReopened int64
	}{
		{"the watch expires", []string{awaitGate}, 1},
		{"the watch is idle", []string{holdOpen}, 0},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				server := newWatchServer(thingsPath, [][]thing{{newThing("a", "7", 1)}}, tc.script)
				var reopened, recovered atomic.Int64
				c := Start(t.Context(), testWatcher(t, server), Source{Resource: thingResource}, Options{
					UnreadyOnWatchError: true,
					Reopened:            func() { reopened.Add(1) },
					Recovered:           func() { recovered.Add(1) },
				})
				time.AfterFunc(5*time.Minute, func() { close(server.gate) })
				for check := range 60 {
					time.Sleep(10 * time.Second)
					synctest.Wait()
					if !c.Synced() {
						t.Fatalf("Synced() = false after %d checks of 10 seconds, want true throughout", check+1)
					}
				}
				if reopened.Load() != tc.wantReopened || recovered.Load() != 0 {
					t.Errorf("%d watches were reopened and %d recovered, want %d and 0", reopened.Load(), recovered.Load(), tc.wantReopened)
				}
			})
		})
	}
}
