package informer

import (
	"context"
	"net/http"
	"strings"
	"sync/atomic"
	"testing"
	"testing/synctest"
	"time"

	apierrors "k8s.io/apimachinery/pkg/api/errors"
	"k8s.io/client-go/dynamic"
	"k8s.io/client-go/tools/cache"

	"github.com/liken-sh/liken/kubernetes/apiservertest"
)

// undefined returns 404 to every request until defined is set, like the
// API server does for a kind that no CRD defines, and then passes each
// request to collection. plainWatches counts the watch requests it
// rejected that did not set sendInitialEvents.
type undefined struct {
	defined      atomic.Bool
	unavailable  atomic.Bool
	collection   http.Handler
	plainWatches atomic.Int64
}

func (u *undefined) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	if u.unavailable.Load() {
		http.Error(w, "the API server is starting", http.StatusServiceUnavailable)
		return
	}
	if !u.defined.Load() {
		query := r.URL.Query()
		if query.Get("watch") == "true" && query.Get("sendInitialEvents") == "" {
			u.plainWatches.Add(1)
		}
		http.NotFound(w, r)
		return
	}
	u.collection.ServeHTTP(w, r)
}

func undefinedWatcher(t *testing.T, server *undefined) dynamic.Interface {
	t.Helper()
	return dynamicClient(t, apiservertest.Start(t, server))
}

// While the CRD does not exist, the store is ready, empty, and Absent,
// and quietWatch sends no request to the API server. After the CRD is
// installed, the store has the collection's objects once the recheck
// time and the reflector's backoff have passed. quietWatch never counts
// as a reopened watch.
func TestAbsentCollectionIsEmptyUntilItsCRDIsInstalled(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		server := &undefined{collection: newWatchServer(thingsPath, [][]thing{{newThing("a", "7", 1)}})}
		var reopened atomic.Int64
		ctx, log := apiservertest.CaptureLog(t)
		c := Start(ctx, undefinedWatcher(t, server), Source{Resource: thingResource}, Options{
			Reopened: func() { reopened.Add(1) },
			Absent:   apierrors.IsNotFound,
		})
		synctest.Wait()
		if cached := CachedList[thing](c.View()); !c.View().Ready() || len(cached) != 0 {
			t.Errorf("the store of an absent collection contains %+v, ready: %v, want an empty store that is ready", cached, c.View().Ready())
		}
		if !c.View().Absent {
			t.Error("the store of an absent collection does not report Absent")
		}
		if server.plainWatches.Load() != 0 {
			t.Errorf("the informer sent %d plain watches for an absent collection", server.plainWatches.Load())
		}

		server.defined.Store(true)
		time.Sleep(defaultAbsentRecheck + time.Minute)
		synctest.Wait()
		if _, cached := Cached[thing](c.View(), "a"); !cached {
			t.Error("the store has no object a after the CRD was installed, want a")
		}
		if c.View().Absent {
			t.Error("the store reports Absent after the CRD was installed")
		}
		if reopened.Load() != 0 {
			t.Errorf("Reopened ran %d times, want 0", reopened.Load())
		}
		if lines := log.Lines(); len(lines) != 0 {
			t.Errorf("a kind that was never installed before logged %q, want no line", lines)
		}
	})
}

// The kind or the permission can come a moment after the pod.
func TestTheFirstMinuteHasItsOwnRecheck(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		const first = 3 * time.Second
		cases := []struct{ after, within time.Duration }{{0, first}, {2 * firstRechecks, defaultAbsentRecheck}}
		for _, c := range cases {
			server := &undefined{collection: newWatchServer(thingsPath, [][]thing{{newThing("a", "7", 1)}})}
			w := Start(t.Context(), undefinedWatcher(t, server), Source{Resource: thingResource}, Options{Absent: apierrors.IsNotFound, AbsentRecheckAtFirst: first})
			time.Sleep(c.after)
			synctest.Wait()
			server.defined.Store(true)
			time.Sleep(c.within / 2)
			synctest.Wait()
			if !w.View().Absent {
				t.Errorf("%s after Start, the informer listed again in less than %s", c.after, c.within)
			}
			// The reflector waits a moment before it lists.
			time.Sleep(c.within/2 + 2*time.Second)
			synctest.Wait()
			if w.View().Absent {
				t.Errorf("%s after Start, the informer didn't list again within %s", c.after, c.within)
			}
		}
	})
}

// A CRD can be installed before any object of its kind exists. No Handler
// call follows then, so Recovered is what tells the operator that the
// kind is there. Before that, it runs at each recheck, because the API
// server refuses the streaming list that starts one.
func TestRecoveredRunsWhenAnAbsentCollectionAppearsEmpty(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		server := &undefined{collection: newWatchServer(thingsPath, [][]thing{{}})}
		var recovered atomic.Int64
		c := Start(t.Context(), undefinedWatcher(t, server), Source{Resource: thingResource}, Options{
			Absent:    apierrors.IsNotFound,
			Recovered: func() { recovered.Add(1) },
		})
		time.Sleep(3 * (defaultAbsentRecheck + time.Minute))
		synctest.Wait()
		beforeInstall := recovered.Load()

		server.defined.Store(true)
		time.Sleep(defaultAbsentRecheck + time.Minute)
		synctest.Wait()
		if got := recovered.Load() - beforeInstall; got != 1 {
			t.Errorf("Recovered ran %d times after the CRD was installed, want 1", got)
		}
		if c.View().Absent {
			t.Error("the store reports Absent after the CRD was installed")
		}
	})
}

func TestA404IsAFailureWhenOptionsAbsentIsNil(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		server := &undefined{collection: newWatchServer(thingsPath, [][]thing{{}})}
		c := Start(t.Context(), undefinedWatcher(t, server), Source{Resource: thingResource}, Options{})
		time.Sleep(time.Minute)
		synctest.Wait()

		if c.Synced() {
			t.Error("the store of a collection that returns 404 synced")
		}
	})
}

// A stopped watch leaves no quietWatch goroutine running.
func TestQuietWatchClosesWhenItsContextEnds(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		ctx, cancel := context.WithCancel(t.Context())
		w := quietWatch(ctx, time.Hour)
		cancel()
		synctest.Wait()

		select {
		case _, open := <-w.ResultChan():
			if open {
				t.Error("quietWatch sent an event after its context ended, want none")
			}
		default:
			t.Fatal("quietWatch is still open after its context ended, want it closed")
		}
	})
}

// A kind that the operator has read can be missing from the API server's
// answers for a moment, while the server starts. The API server deletes the
// objects of a kind before the kind itself, so while the store has objects, a
// 404 says little.
func TestTheStoreKeepsItsObjectsThroughABriefAbsence(t *testing.T) {
	for _, lasts := range []time.Duration{2 * time.Second, heldAbsentAfter - time.Minute} {
		t.Run(lasts.String(), func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				server := &undefined{collection: newWatchServer(thingsPath, [][]thing{{newThing("a", "7", 1)}})}
				server.defined.Store(true)
				fake := apiservertest.Start(t, server)
				var deleted atomic.Int64
				c := Start(t.Context(), dynamicClient(t, fake), Source{Resource: thingResource}, Options{
					Absent:  apierrors.IsNotFound,
					Handler: cache.ResourceEventHandlerFuncs{DeleteFunc: func(any) { deleted.Add(1) }},
				})
				time.Sleep(time.Minute)

				server.defined.Store(false)
				fake.SetDown(true)
				fake.SetDown(false)
				time.Sleep(lasts)
				synctest.Wait()
				if c.View().Absent || len(c.View().Store.List()) != 1 {
					t.Errorf("Absent is %t with %d objects, want false with 1", c.View().Absent, len(c.View().Store.List()))
				}

				server.defined.Store(true)
				time.Sleep(2 * time.Minute)
				synctest.Wait()
				if !c.Synced() || c.View().Absent || len(c.View().Store.List()) != 1 || deleted.Load() != 0 {
					t.Errorf("Synced is %t, Absent is %t, and the handler heard of %d deletions, want true, false, and 0", c.Synced(), c.View().Absent, deleted.Load())
				}
			})
		})
	}
}

// Somebody can remove a CRD while no watch is open, and then no event reports
// the end of its objects.
func TestAKindThatStaysAwayIsAbsent(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		server := &undefined{collection: newWatchServer(thingsPath, [][]thing{{newThing("a", "7", 1)}})}
		server.defined.Store(true)
		fake := apiservertest.Start(t, server)
		ctx, log := apiservertest.CaptureLog(t)
		c := Start(ctx, dynamicClient(t, fake), Source{Resource: thingResource}, Options{Absent: apierrors.IsNotFound})
		time.Sleep(time.Minute)

		server.defined.Store(false)
		fake.SetDown(true)
		fake.SetDown(false)
		time.Sleep(heldAbsentAfter + time.Hour)
		synctest.Wait()
		if !c.View().Absent || !c.Synced() || len(c.View().Store.List()) != 0 {
			t.Errorf("Absent is %t and Synced is %t with %d objects, want true and true with none", c.View().Absent, c.Synced(), len(c.View().Store.List()))
		}
		if gone := log.About("The kind can't be read any more"); len(gone) != 1 || !strings.Contains(gone[0], "things") {
			t.Errorf("an hour without the kind logged %q, want one line that names it", gone)
		}

		server.defined.Store(true)
		time.Sleep(defaultAbsentRecheck + time.Minute)
		synctest.Wait()
		if c.View().Absent || len(c.View().Store.List()) != 1 {
			t.Errorf("Absent is %t with %d objects after the kind returned, want false with 1", c.View().Absent, len(c.View().Store.List()))
		}
		if back := log.About("The kind can be read again"); len(back) != 1 || len(log.About("The kind can't be read any more")) != 1 {
			t.Errorf("the log is %q, want one line for the end of the kind and one for its return", log.Lines())
		}
	})
}

// The API server deletes the objects of a kind before the kind, so the store of
// a removed kind is empty. A server that starts can lack the kind for a moment.
func TestTheEndOfAnEmptyKindIsLoggedWhenItLasts(t *testing.T) {
	for _, tc := range []struct {
		lasts time.Duration
		lines int
	}{{time.Minute, 0}, {time.Hour, 1}} {
		t.Run(tc.lasts.String(), func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				server := &undefined{collection: newWatchServer(thingsPath, [][]thing{{}})}
				server.defined.Store(true)
				fake := apiservertest.Start(t, server)
				ctx, log := apiservertest.CaptureLog(t)
				Start(ctx, dynamicClient(t, fake), Source{Resource: thingResource}, Options{Absent: apierrors.IsNotFound})
				time.Sleep(time.Minute)

				server.defined.Store(false)
				fake.SetDown(true)
				fake.SetDown(false)
				time.Sleep(tc.lasts)
				server.defined.Store(true)
				time.Sleep(2 * defaultAbsentRecheck)
				synctest.Wait()
				for _, text := range []string{"The kind can't be read any more", "The kind can be read again"} {
					if lines := log.About(text); len(lines) != tc.lines {
						t.Errorf("the log has %q, want %d lines with %q", lines, tc.lines, text)
					}
				}
			})
		})
	}
}

// An operator that starts while the API server starts has no objects to keep.
func TestAbsentAfterWaitsForASecondAnswer(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		server := &undefined{collection: newWatchServer(thingsPath, [][]thing{{newThing("a", "7", 1)}})}
		options := Options{Absent: apierrors.IsNotFound, AbsentAfter: 10 * time.Second}
		client := undefinedWatcher(t, server)
		c := Start(t.Context(), client, Source{Resource: thingResource}, options)
		time.Sleep(options.AbsentAfter - time.Second)
		synctest.Wait()
		if c.View().Absent || c.Synced() {
			t.Errorf("Absent is %t and Synced is %t before the end of AbsentAfter, want false and false", c.View().Absent, c.Synced())
		}
		time.Sleep(2 * time.Second)
		synctest.Wait()
		if !c.View().Absent || !c.Synced() {
			t.Errorf("Absent is %t and Synced is %t after AbsentAfter, want true and true", c.View().Absent, c.Synced())
		}
	})
}

// A store that is empty because the kind is missing says nothing about the objects
// when the API server then answers with another error, as while it restarts.
func TestAnotherErrorDoesntEndAnAbsence(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		server := &undefined{collection: newWatchServer(thingsPath, [][]thing{{newThing("a", "7", 1)}})}
		fake := apiservertest.Start(t, server)
		c := Start(t.Context(), dynamicClient(t, fake), Source{Resource: thingResource}, Options{Absent: apierrors.IsNotFound})
		time.Sleep(time.Second)
		synctest.Wait()
		if !c.View().Absent {
			t.Fatal("Absent is false, want true while the kind is missing")
		}
		server.unavailable.Store(true)
		time.Sleep(defaultAbsentRecheck + time.Minute)
		synctest.Wait()
		if !c.View().Absent {
			t.Errorf("Absent is false with %d objects, want true until the API server says something about the kind", len(c.View().Store.List()))
		}
		server.defined.Store(true)
		server.unavailable.Store(false)
		time.Sleep(2 * time.Minute)
		synctest.Wait()
		if c.View().Absent || len(c.View().Store.List()) != 1 {
			t.Errorf("Absent is %t with %d objects after the kind came, want false with 1", c.View().Absent, len(c.View().Store.List()))
		}
	})
}

func dynamicClient(t *testing.T, server *apiservertest.Server) dynamic.Interface {
	t.Helper()
	client, err := dynamic.NewForConfig(server.Config())
	if err != nil {
		t.Fatalf("creating the dynamic client: %v", err)
	}
	return client
}
