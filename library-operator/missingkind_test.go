//go:build !pod

package main

import (
	"net/http"
	"strings"
	"testing"
	"testing/synctest"
	"time"

	"k8s.io/client-go/dynamic"

	"github.com/liken-sh/liken/kubernetes/apiclient"
	"github.com/liken-sh/liken/kubernetes/apiservertest"
	"github.com/liken-sh/liken/kubernetes/failurelog"
)

// passesForAnHour runs the passes of an operator on its own watches while the
// API server answers status for the paths. It returns the lines of the watches
// and of the failures of the passes.
func passesForAnHour(t *testing.T, cluster *fakeCluster, status int, paths ...string) (watches, reads []string) {
	for _, path := range paths {
		cluster.broken[path] = status
	}
	operator := testOperator(t, cluster)
	server := cluster.start(t)
	client, err := dynamic.NewForConfig(server.Config())
	if err != nil {
		t.Fatalf("creating the dynamic client: %v", err)
	}
	ctx, log := apiservertest.CaptureLog(t)
	watched := startWatches(ctx, client, operator.wake, nil, apiclient.New(apiservertest.Host, server.Client(), ""), operator.versions)
	t.Cleanup(watched.wait)
	if err := watched.settle(ctx); err != nil {
		t.Fatalf("reading the kinds that the operator needs: %v", err)
	}
	failed := &apiservertest.Log{}
	operator.watched, operator.failures = watched, failurelog.Lines(operatorDeployment, failurelog.To(failed))
	for range time.Hour / backstopInterval {
		operator.pass()
		time.Sleep(backstopInterval)
	}
	return log.Lines(), failed.Lines()
}

// Someone may run only library-operator. The scans go on, the Catalog says what
// to install for the Databases, and a kind that isn't installed is no failure.
func TestTheOperatorRunsWithoutTheOtherComponents(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		cluster := newFakeCluster()
		boundHouse(cluster)
		watches, reads := passesForAnHour(t, cluster, http.StatusNotFound,
			playersPath, mediaPreferencesPath, playsAllPath, peoplePath, databasesAllPath)
		if len(watches) != 0 || len(reads) != 0 {
			t.Errorf("the watches logged %q and the reads %q, want no line", watches, reads)
		}
		if library := cluster.heldLibrary("movies"); len(library.Status.Conditions) == 0 {
			t.Error("the Library has no condition, want a status")
		}
		ready := catalogConditionOf(t, cluster.heldCatalog("house"), catalogConditionReady)
		if ready.Reason != catalogReasonDatabasesNotServed || !strings.Contains(ready.Message, "Install sqlite-operator") {
			t.Errorf("Ready = %+v, want a message that says to install sqlite-operator", ready)
		}
	})
}

// The pass runs each ten seconds and reads the Players each time.
func TestAReadThatFailsForAnHourIsLoggedOnce(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		cluster := newFakeCluster()
		boundHouse(cluster)
		if _, reads := passesForAnHour(t, cluster, http.StatusForbidden, playersPath); len(reads) != 1 {
			t.Errorf("the reads logged %d lines, want one: %q", len(reads), reads[:min(len(reads), 3)])
		}
		if library := cluster.heldLibrary("movies"); len(library.Status.Conditions) == 0 {
			t.Error("the Library has no condition, want the passes to go on without the Players")
		}
	})
}

// A pass goes on with the next object after a write that the API server refused,
// and tries it again ten seconds later.
func TestAWriteThatFailsForAnHourIsLoggedOnce(t *testing.T) {
	for _, test := range []struct{ name, path string }{
		{"the status of a Library", http.MethodPut + " " + libraryPath("house", "movies") + "/status"},
		{"the status of a Catalog", catalogPath("house", "house") + "/status"},
	} {
		t.Run(test.name, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				cluster := newFakeCluster()
				boundHouse(cluster)
				if _, failures := passesForAnHour(t, cluster, http.StatusInternalServerError, test.path); len(failures) != 1 {
					t.Errorf("logged %d lines, want one: %q", len(failures), failures[:min(len(failures), 3)])
				}
			})
		})
	}
}

// An API server can answer 404 for a kind that it has, while it starts. The
// objects that the operator knows still count then.
func TestABriefAbsenceOfAKindChangesNothing(t *testing.T) {
	for _, path := range []string{playsAllPath, peoplePath, mediaPreferencesPath, playersPath, databasesAllPath} {
		t.Run(path, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				cluster := newFakeCluster()
				boundHouse(cluster)
				seedPlayer(cluster, "den", "house", screenController)
				cluster.preferences = &MediaPreferences{Metadata: ObjectMeta{Name: mediaPreferencesName}, Spec: MediaPreferencesSpec{TimeZone: "America/New_York"}}
				cluster.people["person-a"] = &Person{Metadata: ObjectMeta{Name: "person-a"}, Spec: PersonSpec{DisplayName: "Person A"}}
				play := testPlay("den-some-film")
				play.Metadata.Namespace = "house"
				cluster.plays = append(cluster.plays, play)
				operator := testOperator(t, cluster)
				server := cluster.start(t)
				client, err := dynamic.NewForConfig(server.Config())
				if err != nil {
					t.Fatalf("creating the dynamic client: %v", err)
				}
				ctx, _ := apiservertest.CaptureLog(t)
				watched := startWatches(ctx, client, operator.wake, nil, apiclient.New(apiservertest.Host, server.Client(), ""), operator.versions)
				t.Cleanup(watched.wait)
				if err := watched.settle(ctx); err != nil {
					t.Fatalf("reading the kinds that the operator needs: %v", err)
				}
				operator.watched = watched
				operator.marks.markRecorded("house", "den-some-film", &playRecorded{Item: 1})
				passes := func(times int) {
					for range times {
						operator.pass()
						time.Sleep(backstopInterval)
						synctest.Wait()
					}
				}
				passes(6)
				cluster.mutex.Lock()
				before := len(cluster.requests)
				cluster.broken[path] = http.StatusNotFound
				cluster.mutex.Unlock()
				server.SetDown(true)
				server.SetDown(false)
				passes(3)
				cluster.mutex.Lock()
				delete(cluster.broken, path)
				cluster.mutex.Unlock()
				passes(18)

				cluster.mutex.Lock()
				defer cluster.mutex.Unlock()
				for _, request := range cluster.requests[before:] {
					if !strings.HasPrefix(request, http.MethodGet) {
						t.Errorf("the operator sent %s, want no write", request)
					}
				}
				if _, held := operator.marks.recordedFor("house", "den-some-film"); !held {
					t.Error("the pass dropped the mark of a Play that still exists")
				}
			})
		})
	}
}

// The operator can start while the API server still starts.
func TestAKindThatIsBrieflyAbsentAtTheStartIsReadSoon(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		cluster := newFakeCluster()
		seedPlayer(cluster, "den", "house", screenController)
		cluster.broken[playersPath] = http.StatusNotFound
		server := cluster.start(t)
		client, err := dynamic.NewForConfig(server.Config())
		if err != nil {
			t.Fatalf("creating the dynamic client: %v", err)
		}
		ctx, _ := apiservertest.CaptureLog(t)
		watched := startWatches(ctx, client, make(chan struct{}, 1), nil, apiclient.New(apiservertest.Host, server.Client(), ""), testOperator(t, cluster).versions)
		t.Cleanup(watched.wait)
		time.Sleep(2 * time.Second)
		cluster.mutex.Lock()
		delete(cluster.broken, playersPath)
		cluster.mutex.Unlock()
		time.Sleep(2 * missingRecheckAtFirst)
		synctest.Wait()
		if players, err := watched.players.items(); err != nil || len(players) != 1 {
			t.Errorf("the operator has %d Players and the error %v, want 1 and none", len(players), err)
		}
	})
}
