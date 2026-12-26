package main

import (
	"context"
	"math"
	"net/http"
	"strings"
	"sync"
	"testing"
	"testing/synctest"
	"time"

	"k8s.io/apimachinery/pkg/apis/meta/v1/unstructured"

	"github.com/liken-sh/liken/kubernetes/apiclient"
	"github.com/liken-sh/liken/kubernetes/apiservertest"
	"github.com/liken-sh/liken/kubernetes/conditions"
	"github.com/liken-sh/liken/kubernetes/events"
	"github.com/liken-sh/liken/kubernetes/informer"
	"github.com/liken-sh/liken/sqlite-operator/sqlite"
)

// reporter writes the DatabaseCopy of a copy that the test plays, so it runs on the fake
// clock.
type reporter struct {
	t   *testing.T
	api *controlPlane
	d   *database
}

// aReporter has just written a status that makes both promises, and the pause begins.
func aReporter(t *testing.T) *reporter {
	api := newControlPlane(t)
	api.put("databases", aDatabase(firstSchema))
	api.put("nodes", aNode("a", false))
	watcher, err := informer.ForConfig(api.Config())
	check(t, err)
	ctx, cancel := context.WithCancel(t.Context())
	a := &nodeAgent{state: newState(t), databases: map[uid]*database{}, mounted: map[uid]bool{}, metrics: newMetrics(),
		cfg:   agentConfig{Node: "a", Client: apiclient.New(apiservertest.Host, api.Client(), ""), Watcher: watcher, Pace: agentPace{}.orDefaults()},
		space: &space{free: func(string) (int64, error) { return math.MaxInt64 / 2, nil }}}
	a.cfg.StateDir = string(a.state)
	a.recorder = events.New(ctx, a.cfg.Client, agentComponent, events.Options{Instance: "pod-a"})
	a.cluster = a.watchCluster(ctx)
	d := newDatabase(ctx, a, facts{UID: mustUID(databaseUID), Namespace: "test", Name: "progress", Copies: 2})
	r := &reporter{t, api, d}
	var running sync.WaitGroup
	running.Go(func() { d.report(ctx) })
	running.Go(func() {
		for {
			select {
			case <-ctx.Done():
				return
			case <-a.cluster.wake: // as reconcile does
				nudge(d.publish)
			}
		}
	})
	t.Cleanup(func() {
		cancel()
		running.Wait()
		for _, done := range a.cluster.stopped {
			<-done
		}
	})
	r.counts(true, true)
	time.Sleep(time.Minute)
	r.counts(true, false)
	synctest.Wait()
	r.says("True", "False")
	time.Sleep(time.Minute)
	r.counts(true, true)
	synctest.Wait()
	r.says("True", "True")
	return r
}

// counts shows what the copy found.
func (r *reporter) counts(safe, evictable bool) {
	r.d.board.update(func(s *shown) {
		s.open, s.measured, s.safe, s.safeAt, s.evictable = true, true, safe, time.Now(), evictable
	})
	nudge(r.d.publish)
}

// says compares the two promises of the object.
func (r *reporter) says(remove, evict conditions.Status) {
	r.t.Helper()
	list := r.api.copies(r.t)["a"].Status.Conditions
	safe, _ := conditions.Find(list, sqlite.SafeToRemove)
	away, _ := conditions.Find(list, sqlite.SafeToEvict)
	if safe.Status != remove || away.Status != evict {
		r.t.Errorf("SafeToRemove is %q and SafeToEvict %q, want %q and %q", safe.Status, away.Status, remove, evict)
	}
}

// writes counts the versions of the object.
func (r *reporter) writes() (n int) {
	r.api.mu.Lock()
	defer r.api.mu.Unlock()
	for _, change := range r.api.history {
		if change.resource == "databasecopies" {
			n++
		}
	}
	return n
}

// TestAPromiseIsTakenBackAtOnce is about the pause between two writes. Somebody erases a
// disk because the object says True.
func TestAPromiseIsTakenBackAtOnce(t *testing.T) {
	for _, tc := range []struct {
		name            string
		safe, evictable bool
		remove, evict   conditions.Status
	}{
		{"SafeToRemove", false, true, "False", "True"},
		{"SafeToEvict", true, false, "True", "False"},
		{"both", false, false, "False", "False"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				r := aReporter(t)
				r.counts(tc.safe, tc.evictable)
				synctest.Wait()
				r.says(tc.remove, tc.evict)

				// Nobody waits for a True.
				r.counts(true, true)
				time.Sleep(r.d.agent.cfg.Pace.Status - time.Millisecond)
				synctest.Wait()
				r.says(tc.remove, tc.evict)
				time.Sleep(time.Millisecond)
				synctest.Wait()
				r.says("True", "True")
			})
		})
	}
	t.Run("the other one is not made early", func(t *testing.T) {
		synctest.Test(t, func(t *testing.T) {
			r := aReporter(t)
			r.counts(false, true)
			synctest.Wait()
			r.counts(true, false)
			synctest.Wait()
			r.says("False", "False")
			time.Sleep(r.d.agent.cfg.Pace.Status)
			synctest.Wait()
			r.says("True", "False")
		})
	})
	t.Run("both, one after the other", func(t *testing.T) {
		synctest.Test(t, func(t *testing.T) {
			r := aReporter(t)
			r.counts(false, true)
			synctest.Wait()
			r.counts(false, false)
			synctest.Wait()
			r.says("False", "False")
		})
	})
}

// TestAPromiseIsTakenBackBeforeTheWatchShowsIt has a watch that is behind the writes of
// the agent.
func TestAPromiseIsTakenBackBeforeTheWatchShowsIt(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		r := aReporter(t)
		r.api.mu.Lock()
		r.api.late = 2 * time.Second
		r.api.mu.Unlock()
		for _, evictable := range []bool{false, true} {
			time.Sleep(time.Minute)
			r.counts(true, evictable)
			synctest.Wait()
		}
		r.says("True", "True")
		r.counts(true, false)
		synctest.Wait()
		r.says("True", "False")
	})
}

// TestALinkThatGoesUpAndDown changes both answers 100 times in each second.
func TestALinkThatGoesUpAndDown(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		r := aReporter(t)
		before := r.writes()
		const long = 5 * time.Minute
		for i := range int(long / (10 * time.Millisecond)) {
			r.counts(i%2 == 1, i%4 > 1)
			time.Sleep(10 * time.Millisecond)
		}
		// Each pause has its one write, and one early write for each promise.
		if got, most := r.writes()-before, 3*(int(long/r.d.agent.cfg.Pace.Status)+1); got > most {
			t.Errorf("the agent wrote %d times, want at most %d", got, most)
		}
	})
}

// TestAPromiseThatTheAPIServerDoesNotTakeBack has a server that refuses the writes for a
// while, as when the node that went away had it.
func TestAPromiseThatTheAPIServerDoesNotTakeBack(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		r := aReporter(t)
		tries := 0
		refuse := func(yes bool) {
			r.api.mu.Lock()
			defer r.api.mu.Unlock()
			r.api.refuse = func(q *http.Request) bool {
				if q.Method == http.MethodPut && strings.HasSuffix(q.URL.Path, "/status") && yes {
					tries++
					return true
				}
				return false
			}
		}
		refuse(true)
		for range 300 { // Each count nudges the writer.
			r.counts(false, true)
			time.Sleep(time.Second)
		}
		r.says("True", "True")
		if tries < 30 || tries > 45 {
			t.Errorf("the agent tried %d times in 5 minutes", tries)
		}
		refuse(false)
		time.Sleep(refusedLongest)
		synctest.Wait()
		r.says("False", "True")
	})
}

// TestAPromiseThatWasMadeWithoutAnAnswer has a write that the API server took, and whose
// answer was lost.
func TestAPromiseThatWasMadeWithoutAnAnswer(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		r := aReporter(t)
		time.Sleep(time.Minute)
		r.counts(true, false)
		synctest.Wait()
		time.Sleep(time.Minute)
		r.api.mu.Lock()
		r.api.hold = func(resource string, u *unstructured.Unstructured) bool {
			r.api.hold = nil
			next := r.api.objects[resource][u.GetName()].DeepCopy()
			next.Object["status"] = u.Object["status"]
			r.api.save(resource, next, false)
			return true
		}
		r.api.mu.Unlock()
		r.counts(true, true)
		synctest.Wait()
		r.says("True", "True")
		r.counts(true, false)
		time.Sleep(firstRetry)
		synctest.Wait()
		r.says("True", "False")
	})
}
