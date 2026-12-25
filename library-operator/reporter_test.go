package main

// What these tests prove: the reports the namespace's one reporter
// builds from a catalog loaded with the shipped schema, and the messages
// it leaves on a broker, with no pod and no agent.

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"strings"
	"sync"
	"testing"
	"testing/synctest"
	"time"

	"github.com/liken-sh/liken/kubernetes/apiservertest"
)

// The reporter reads the namespace it serves, the bus, and the
// agent's address out of the environment, and falls back to the loopback
// agent and the default topic base.
func TestNewReporterReadsItsEnvironment(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		t.Setenv(libraryNamespaceVariable, "house")
		t.Setenv(topicBaseVariable, "")
		t.Setenv(catalogAPIVariable, "")
		t.Setenv(busAddressVariable, "")
		var logged strings.Builder

		report, err := newReporter(&logged)
		if err != nil {
			t.Fatal(err)
		}

		if report.namespace != "house" {
			t.Errorf("namespace = %q, want house", report.namespace)
		}
		if agentOf(t, report.catalog.copy).base != defaultCatalogAPI {
			t.Errorf("catalog = %q, want the loopback agent %s", agentOf(t, report.catalog.copy).base, defaultCatalogAPI)
		}
		if want := catalogAvailabilityTopic(defaultTopicBase, "house"); report.availabilityTopic != want {
			t.Errorf("availability topic = %q, want %q", report.availabilityTopic, want)
		}
		if !strings.Contains(logged.String(), "house") {
			t.Errorf("log = %q, want the namespace it reports on", logged.String())
		}
	})
}

// A catalog with two libraries, one walked and one still walking,
// which is the state a reporter reads on a running cluster.
func seededReporter(t *testing.T) (*reporter, *Catalog) {
	t.Helper()
	catalog, _ := newSQLiteCatalog(t)
	seedTwoLibrariesInEveryTable(t, catalog)
	report := &reporter{
		namespace:         "house",
		topicBase:         defaultTopicBase,
		availabilityTopic: catalogAvailabilityTopic(defaultTopicBase, "house"),
		catalog:           catalog,
		log:               io.Discard,
		published:         map[string]libraryReport{},
		retained:          noRetainedReport,
	}
	return report, catalog
}

// The report carries the catalog's own counts and the runs of
// every worker, and the scan run is what says when the volume was last
// walked and what that walk left.
func TestTheReportCarriesTheCountsAndTheRuns(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		report, catalog := seededReporter(t)
		walked := time.Unix(1_700_000_000, 0).UTC()
		if _, _, err := catalog.UpsertRun(t.Context(), "house/movies", libraryRun{
			Worker: workerScan, Job: "scan-1", Started: walked.Add(-time.Minute), Finished: walked,
			Unidentified: 4, Removed: 9,
		}); err != nil {
			t.Fatal(err)
		}

		built, err := report.buildReport(t.Context(), "house/movies")
		if err != nil {
			t.Fatal(err)
		}

		if built.Titles != 2 || built.Items != 3 || built.Files != 2 {
			t.Errorf("report = %+v, want the catalog's own counts", built)
		}
		wantByKind := map[string]int{libraryKindMovies: 1, libraryKindSeries: 1, "episodes": 1, libraryKindFranchises: 0}
		for kind, want := range wantByKind {
			if got := built.ItemsByKind[kind]; got != want {
				t.Errorf("itemsByKind[%s] = %d, want %d", kind, got, want)
			}
		}
		if len(built.Runs) != 1 || built.Runs[0].Job != "scan-1" {
			t.Errorf("runs = %+v, want the scan run", built.Runs)
		}
		if !built.LastWalk.Equal(walked) {
			t.Errorf("lastWalk = %v, want the finish of the scan run %v", built.LastWalk, walked)
		}
		if built.Unidentified != 4 || built.RemovedLastSweep != 9 {
			t.Errorf("report = %+v, want the counts the scan run carries", built)
		}
		if built.Walking {
			t.Error("the report says a walk is running after the run finished")
		}
	})
}

// A scan run that started after it last finished is a walk in
// flight, which is how the operator's phase follows a Job.
func TestAScanRunThatHasNotFinishedIsAWalkInFlight(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		report, catalog := seededReporter(t)
		if _, _, err := catalog.UpsertRun(t.Context(), "house/movies",
			libraryRun{Worker: workerScan, Job: "scan-2", Started: time.Unix(1_700_000_000, 0)}); err != nil {
			t.Fatal(err)
		}

		built, err := report.buildReport(t.Context(), "house/movies")
		if err != nil {
			t.Fatal(err)
		}

		if !built.Walking {
			t.Error("the report of a running scan does not say a walk is in flight")
		}
		if !built.LastWalk.IsZero() {
			t.Errorf("lastWalk = %v, want no walk time from a run that has not finished", built.LastWalk)
		}
	})
}

// A rescan run stands beside the scan run and leaves the walk's own
// numbers alone, so a folder scan never flips the phase to Scanning
// and never overwrites what the last full walk read.
func TestARescanRunLeavesTheWalksNumbersAlone(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		report, catalog := seededReporter(t)
		walked := time.Unix(1_700_000_000, 0).UTC()
		if _, _, err := catalog.UpsertRun(t.Context(), "house/movies", libraryRun{
			Worker: workerScan, Job: "scan-1", Started: walked.Add(-time.Minute), Finished: walked,
			Unidentified: 2, Removed: 9,
		}); err != nil {
			t.Fatal(err)
		}
		if _, _, err := catalog.UpsertRun(t.Context(), "house/movies", libraryRun{
			Worker: workerRescan, Job: "rescan-1", Started: walked.Add(time.Hour), Finished: walked.Add(time.Hour),
		}); err != nil {
			t.Fatal(err)
		}

		built, err := report.buildReport(t.Context(), "house/movies")
		if err != nil {
			t.Fatal(err)
		}

		if !built.LastWalk.Equal(walked) {
			t.Errorf("lastWalk = %v, want the finish of the scan run %v", built.LastWalk, walked)
		}
		if built.Unidentified != 2 || built.RemovedLastSweep != 9 {
			t.Errorf("report = %+v, want the numbers the scan run carries", built)
		}
		if built.Walking {
			t.Error("the report says a walk is running while only a rescan ran")
		}
		if len(built.Runs) != 2 {
			t.Fatalf("runs = %+v, want the scan run and the rescan run", built.Runs)
		}
		if run, held := runOf(built.Runs, workerRescan); !held || run.Job != "rescan-1" {
			t.Errorf("runs = %+v, want the rescan run beside the scan run", built.Runs)
		}
	})
}

// A rescan that is still running leaves the phase alone, because the
// reporter reads the walk in flight off the scan run alone.
func TestARunningRescanIsNotAWalkInFlight(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		report, catalog := seededReporter(t)
		if _, _, err := catalog.UpsertRun(t.Context(), "house/movies",
			libraryRun{Worker: workerRescan, Job: "rescan-2", Started: time.Unix(1_700_000_000, 0)}); err != nil {
			t.Fatal(err)
		}

		built, err := report.buildReport(t.Context(), "house/movies")
		if err != nil {
			t.Fatal(err)
		}

		if built.Walking {
			t.Error("the report of a running rescan says a walk is in flight")
		}
	})
}

// A library with no run reports its counts and no walk, which is
// the catalog a reporter reads before the first Job runs.
func TestALibraryWithNoRunStillReportsItsCounts(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		report, _ := seededReporter(t)

		built, err := report.buildReport(t.Context(), "house/series")
		if err != nil {
			t.Fatal(err)
		}

		if built.Items != 3 {
			t.Errorf("items = %d, want the catalog's own count", built.Items)
		}
		if len(built.Runs) != 0 || built.Walking {
			t.Errorf("report = %+v, want no run and no walk", built)
		}
	})
}

// The last-change time moves only when the counts move, so a
// rebuild that reads the same rows carries the time the change did.
func TestTheLastChangeTimeMovesOnlyWithTheCounts(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		report, catalog := seededReporter(t)
		ctx := t.Context()

		first, err := report.buildReport(ctx, "house/movies")
		if err != nil {
			t.Fatal(err)
		}
		report.published["house/movies"] = first

		again, err := report.buildReport(ctx, "house/movies")
		if err != nil {
			t.Fatal(err)
		}
		if !again.LastChange.Equal(first.LastChange) {
			t.Errorf("lastChange = %v, want the unchanged %v", again.LastChange, first.LastChange)
		}

		if _, err := catalog.DeleteMovies(ctx, "house/movies", []string{"movie:tmdb:1"}); err != nil {
			t.Fatal(err)
		}
		moved, err := report.buildReport(ctx, "house/movies")
		if err != nil {
			t.Fatal(err)
		}
		if !moved.LastChange.After(first.LastChange) {
			t.Errorf("lastChange = %v, want a time past %v", moved.LastChange, first.LastChange)
		}
	})
}

// A read that fails leaves the retained report where it is, so an
// agent that stops answering never reads as an empty library.
func TestAFailedReadPublishesNothing(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		unwell := apiservertest.Start(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			w.WriteHeader(http.StatusInternalServerError)
		}))
		report, _ := seededReporter(t)
		report.catalog = NewCatalog(apiservertest.Host, unwell.Client())
		var logged strings.Builder
		report.log = &logged

		if _, err := report.buildReport(t.Context(), "house/movies"); err == nil {
			t.Fatal("the build returned no error, want the failed read")
		}

		report.publishEveryLibrary(t.Context())
		if !strings.Contains(logged.String(), "could not read the libraries") {
			t.Errorf("log = %q, want the failed read named", logged.String())
		}
	})
}

// A library key that is not a namespace and a name names no topic,
// so the reporter publishes nothing for it.
func TestSplitLibraryKey(t *testing.T) {
	cases := []struct {
		name      string
		key       string
		namespace string
		want      bool
	}{
		{name: "a namespace and a name", key: "house/movies", namespace: "house", want: true},
		{name: "no separator", key: "movies"},
		{name: "no namespace", key: "/movies"},
		{name: "no name", key: "house/"},
	}
	for _, testCase := range cases {
		t.Run(testCase.name, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				namespace, _, ok := splitLibraryKey(testCase.key)
				if ok != testCase.want || namespace != testCase.namespace {
					t.Errorf("splitLibraryKey(%q) = %q, %v, want %q, %v",
						testCase.key, namespace, ok, testCase.namespace, testCase.want)
				}
			})
		})
	}
}

// One reporter over a seeded catalog and the test broker, so the
// retained reports and the availability travel a real MQTT session over a
// pipe.
func servingReporter(t *testing.T, catalog *Catalog) (*reporter, <-chan *fakeBroker, context.CancelFunc) {
	t.Helper()
	return servingReporterAfter(t, catalog, noRetainedReport, io.Discard)
}

// A broker that retains no report, which is a reporter's first start.
func noRetainedReport(context.Context, string) ([]byte, bool, error) { return nil, false, nil }

// The same reporter where the broker already retains reports, which is a
// reporter that starts again, with the log the test reads.
func servingReporterAfter(t *testing.T, catalog *Catalog,
	retained func(context.Context, string) ([]byte, bool, error), log io.Writer) (*reporter, <-chan *fakeBroker, context.CancelFunc) {
	t.Helper()
	return servingReporterWith(t, catalog, retained, log, func(*reporter) {})
}

// servingReporterWith is servingReporterAfter with a change to the reporter
// before it serves.
func servingReporterWith(t *testing.T, catalog *Catalog, retained func(context.Context, string) ([]byte, bool, error),
	log io.Writer, change func(*reporter)) (*reporter, <-chan *fakeBroker, context.CancelFunc) {
	t.Helper()
	dial, accepted := testBroker(t)

	report := &reporter{
		namespace:         "house",
		topicBase:         defaultTopicBase,
		availabilityTopic: catalogAvailabilityTopic(defaultTopicBase, "house"),
		catalog:           catalog,
		log:               log,
		published:         map[string]libraryReport{},
		retained:          retained,
	}
	report.bus = newBus(testBusAddress, "catalog-house",
		&busWill{Topic: report.availabilityTopic, Payload: []byte(availabilityOffline), Retained: true},
		report.onConnect, report.handleBusMessage)
	report.bus.dial = dial
	change(report)

	stopped, stop := context.WithCancel(context.Background())
	done := make(chan struct{})
	go func() {
		defer close(done)
		report.serve(stopped)
	}()
	t.Cleanup(func() {
		stop()
		<-done
	})
	return report, accepted, stop
}

// The reporter publishes online retained and one retained report
// per library the catalog holds, so a broker that restarts is refilled
// and a subscriber that arrives later reads the current counts.
func TestTheReporterPublishesOnlineAndEveryLibrary(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		catalog, _ := newSQLiteCatalog(t)
		seedTwoLibrariesInEveryTable(t, catalog)
		report, accepted, _ := servingReporter(t, catalog)
		broker := waitForBroker(t, accepted)

		online := waitForTopic(t, broker, report.availabilityTopic)
		if string(online.payload) != availabilityOnline || !online.retained {
			t.Errorf("availability = %q retained %v, want a retained online", online.payload, online.retained)
		}

		movies := waitForTopic(t, broker, libraryStatusTopic(defaultTopicBase, "house", "movies"))
		if !movies.retained {
			t.Error("the report was not retained")
		}
		var held libraryReport
		if err := json.Unmarshal(movies.payload, &held); err != nil {
			t.Fatal(err)
		}
		if held.Items != 3 {
			t.Errorf("items = %d, want the catalog's own count", held.Items)
		}
		waitForTopic(t, broker, libraryStatusTopic(defaultTopicBase, "house", "series"))
	})
}

// A run that lands republishes that library's report, so a
// Library's status follows a walk within the stream's latency and nothing
// polls.
func TestTheReporterRepublishesOnARun(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		catalog, _ := newSQLiteCatalog(t)
		seedTwoLibrariesInEveryTable(t, catalog)
		_, accepted, _ := servingReporter(t, catalog)
		broker := waitForBroker(t, accepted)
		topic := libraryStatusTopic(defaultTopicBase, "house", "movies")
		waitForTopic(t, broker, topic)

		if _, _, err := catalog.UpsertRun(t.Context(), "house/movies", libraryRun{
			Worker: workerScan, Job: "scan-7",
			Started: time.Unix(10, 0), Finished: time.Unix(20, 0),
		}); err != nil {
			t.Fatal(err)
		}

		deadline := time.After(scanTestTimeout)
		for {
			select {
			case <-deadline:
				t.Fatal("no report named the run that landed")
			case published := <-broker.pubs:
				if published.topic != topic {
					continue
				}
				var held libraryReport
				if err := json.Unmarshal(published.payload, &held); err != nil {
					t.Fatal(err)
				}
				if run, has := runOf(held.Runs, workerScan); has && run.Job == "scan-7" {
					return
				}
			}
		}
	})
}

// The agent whose write the broker's report of house/movies names in these
// tests, and the db version of that write.
const (
	laterActor   = "8b3c659e-2f89-472e-a977-5bbdd5c0dc49"
	laterVersion = 9
)

// A broker that retains a report of house/movies whose newest confirmed run
// is a write this catalog pod's copy may not hold yet, and no report of any
// other library.
func retainedMoviesReport(_ context.Context, topic string) ([]byte, bool, error) {
	if topic != libraryStatusTopic(defaultTopicBase, "house", "movies") {
		return nil, false, nil
	}
	payload, err := json.Marshal(libraryReport{Runs: []libraryRun{{Worker: workerEnrich, Job: "movies-walk-9",
		Started: time.Unix(10, 0), Finished: time.Unix(20, 0), Actor: laterActor, Version: laterVersion}}})
	return payload, true, err
}

// The topics of the publishes the broker holds now, without a wait.
func publishedTopics(broker *fakeBroker) map[string]bool {
	topics := map[string]bool{}
	for {
		select {
		case published := <-broker.pubs:
			topics[published.topic] = true
		default:
			return topics
		}
	}
}

// A catalog pod can start on a copy that is behind its peers, and it holds
// the catalog's last writes only after it has synced with them. A report
// from the copy before then would replace a true report on the broker with
// an older one, and the operator would start Jobs on counts that are too
// low. So the reporter publishes a library's report only once its copy
// holds the newest confirmed run that the broker's report names. A library
// with no report on the broker is published at once.
func TestAReporterWhoseCopyIsBehindWaitsToReport(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		catalog, agent := newSQLiteCatalog(t)
		seedTwoLibrariesInEveryTable(t, catalog)
		_, accepted, _ := servingReporterAfter(t, catalog, retainedMoviesReport, io.Discard)
		broker := waitForBroker(t, accepted)
		movies := libraryStatusTopic(defaultTopicBase, "house", "movies")

		waitForTopic(t, broker, libraryStatusTopic(defaultTopicBase, "house", "series"))
		time.Sleep(time.Minute)
		synctest.Wait()
		if publishedTopics(broker)[movies] {
			t.Fatal("the reporter published house/movies from a copy that is behind the broker's report")
		}

		agent.holdVersion(t, laterActor, laterVersion)

		waitForTopic(t, broker, movies)
	})
}

// A catalog that was built again never holds the write that the broker's
// old report names. The wait is bounded, so that such a catalog reports
// what it holds after the bound, and says so in its log.
func TestAReporterReportsAfterTheBoundOfTheWait(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		catalog, _ := newSQLiteCatalog(t)
		seedTwoLibrariesInEveryTable(t, catalog)
		var logged syncLog
		_, accepted, _ := servingReporterAfter(t, catalog, retainedMoviesReport, &logged)
		broker := waitForBroker(t, accepted)
		movies := libraryStatusTopic(defaultTopicBase, "house", "movies")

		time.Sleep(reportSyncBound - time.Second)
		synctest.Wait()
		if publishedTopics(broker)[movies] {
			t.Fatal("the reporter published house/movies before the bound of the wait")
		}

		waitForTopic(t, broker, movies)
		if !strings.Contains(logged.String(), "house/movies") || !strings.Contains(logged.String(), "did not reach") {
			t.Errorf("log = %q, want the library and the write its copy did not reach", logged.String())
		}
	})
}

// Reads the broker's publishes until one on this topic carries a
// report the test accepts, and fails when none does.
func waitForReport(t *testing.T, broker *fakeBroker, topic string, accept func(libraryReport) bool) {
	t.Helper()
	deadline := time.After(scanTestTimeout)
	for {
		select {
		case <-deadline:
			t.Fatalf("no report on %q carried what the test waited for", topic)
			return
		case published := <-broker.pubs:
			if published.topic != topic {
				continue
			}
			var held libraryReport
			if err := json.Unmarshal(published.payload, &held); err != nil {
				t.Fatal(err)
			}
			if accept(held) {
				return
			}
		}
	}
}

// Rows that land with no run behind them still republish the
// library, because a Job's rows reach the catalog pod after the run row
// it wrote last, and a report that counted the old rows would hold the
// Library's status at a stale count.
func TestTheReporterRepublishesWhileTheCountsMove(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		catalog, _ := newSQLiteCatalog(t)
		seedTwoLibrariesInEveryTable(t, catalog)
		_, accepted, _ := servingReporter(t, catalog)
		broker := waitForBroker(t, accepted)
		topic := libraryStatusTopic(defaultTopicBase, "house", "movies")
		waitForReport(t, broker, topic, func(held libraryReport) bool { return held.Items == 3 })

		if err := upsertWalk(t.Context(), catalog,
			walkOfOneTitle("house/movies", "movie:tmdb:9", "Ninefold (2009)", "movie:path:ninefold-2009")); err != nil {
			t.Fatal(err)
		}

		waitForReport(t, broker, topic, func(held libraryReport) bool {
			return held.Items == 4 && held.Files == 3 && len(held.Runs) == 0
		})
	})
}

// The kubelet stops the pod with SIGTERM, and the reporter marks
// itself offline before it returns, so a catalog pod that leaves is not
// read as one that is still reporting.
func TestTheReporterPublishesOfflineOnItsWayOut(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		catalog, _ := newSQLiteCatalog(t)
		report, accepted, stop := servingReporter(t, catalog)
		broker := waitForBroker(t, accepted)
		waitForTopic(t, broker, report.availabilityTopic)

		stop()

		got := waitForTopic(t, broker, report.availabilityTopic)
		if string(got.payload) != availabilityOffline || !got.retained {
			t.Errorf("availability = %q retained %v, want a retained offline", got.payload, got.retained)
		}
	})
}

// An agent that refuses the stream is retried, so a reporter that
// comes up before its agent does still reports.
func TestTheReporterOpensTheStreamAgain(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		catalog, _ := newSQLiteCatalog(t)
		agent := agentOf(t, catalog.copy)
		attempts := make(chan struct{}, 8)
		refusing := apiservertest.Start(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			if strings.HasSuffix(r.URL.Path, subscriptionsPath) {
				select {
				case attempts <- struct{}{}:
				default:
				}
				w.WriteHeader(http.StatusInternalServerError)
				return
			}
			http.Redirect(w, r, agent.base+r.URL.Path, http.StatusTemporaryRedirect)
		}))

		servingReporter(t, NewCatalog(apiservertest.Host, refusing.Client()))

		for range 2 {
			select {
			case <-attempts:
			case <-time.After(scanTestTimeout):
				t.Fatal("the reporter did not open the stream again")
			}
		}
	})
}

// An update stream the agent refuses is opened again after the
// backoff, so a reporter whose agent is down still follows every table
// once it answers.
func TestTheReporterOpensAnUpdateStreamAgain(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		attempts := make(chan struct{}, 8)
		refusing := apiservertest.Start(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			select {
			case attempts <- struct{}{}:
			default:
			}
			w.WriteHeader(http.StatusInternalServerError)
			_, _ = w.Write([]byte("the agent is unwell"))
		}))
		logged := &syncLog{}
		report := &reporter{catalog: NewCatalog(apiservertest.Host, refusing.Client()), log: logged}

		ctx, cancel := context.WithCancel(context.Background())
		changed := make(chan struct{}, 1)
		done := make(chan struct{})
		go func() {
			defer close(done)
			report.followTable(ctx, "movies", changed)
		}()
		for range 2 {
			select {
			case <-attempts:
			case <-time.After(scanTestTimeout):
				cancel()
				t.Fatal("the reporter did not open the update stream again")
			}
		}
		cancel()
		<-done

		if !strings.Contains(logged.String(), "the update stream of movies ended") {
			t.Errorf("log = %q, want the stream that ended named", logged.String())
		}
		select {
		case <-changed:
		default:
			t.Error("a stream that ended marked no change, so the events it missed are never read")
		}
	})
}

// A read of the catalog that fails leaves the report unbuilt,
// whichever of the four reads it is, so a half-read library is never
// published as a whole one.
func TestAReportIsNotBuiltFromAFailedRead(t *testing.T) {
	cases := []struct {
		name string
		read int
	}{
		{name: "the runs", read: 1},
		{name: "the titles", read: 2},
		{name: "the items", read: 3},
		{name: "the files", read: 4},
	}
	for _, testCase := range cases {
		t.Run(testCase.name, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				report, catalog := seededReporter(t)
				served := 0
				report.catalog = proxyCatalog(t, catalog, func(path string, body []byte) bool {
					if !strings.HasSuffix(path, queriesPath) {
						return false
					}
					served++
					return served == testCase.read
				})

				if _, err := report.buildReport(t.Context(), "house/movies"); err == nil {
					t.Error("the build returned no error, want the failed read")
				}
			})
		})
	}
}

// A broker that restarts drops its retained set, so a reconnect
// publishes online and every report the reporter holds again.
func TestTheReporterRefillsTheBrokerOnEveryConnect(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		catalog, _ := newSQLiteCatalog(t)
		seedTwoLibrariesInEveryTable(t, catalog)
		report, accepted, _ := servingReporter(t, catalog)
		broker := waitForBroker(t, accepted)
		waitForTopic(t, broker, libraryStatusTopic(defaultTopicBase, "house", "series"))
		report.mutex.Lock()
		report.published["a key that names no library"] = libraryReport{}
		report.mutex.Unlock()

		report.onConnect(report.bus)

		got := waitForTopic(t, broker, report.availabilityTopic)
		if string(got.payload) != availabilityOnline {
			t.Errorf("availability = %q, want %q", got.payload, availabilityOnline)
		}
		waitForTopic(t, broker, libraryStatusTopic(defaultTopicBase, "house", "movies"))
	})
}

// A reporter built with no log writes nowhere, which is what a
// test that wants no output builds.
func TestAReporterWithNoLogWritesNowhere(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		report := &reporter{}

		report.logf("nothing reads this")
	})
}

// Every read a report makes, refused in its turn, fails the report, so a
// reporter never publishes a count it did not read. The reads are counted
// first, off a pass that refuses none.
func TestEachReadTheCatalogRefusesFailsTheReport(t *testing.T) {
	catalog, agent := newSQLiteCatalog(t)
	seedTwoLibrariesInEveryTable(t, catalog)
	report := &reporter{catalog: catalog, log: io.Discard}
	agent.queriesLeft = -1
	if _, err := report.buildReport(t.Context(), "house/movies"); err != nil {
		t.Fatal(err)
	}
	reads := -1 - agent.queriesLeft
	for refused := 1; refused <= reads; refused++ {
		t.Run(fmt.Sprintf("read %d", refused), func(t *testing.T) {
			agent.queriesLeft = refused

			if _, err := report.buildReport(t.Context(), "house/movies"); err == nil {
				t.Error("report = nil error, want the refused read's")
			}
		})
	}
}

// fakeVerdict answers GET /ready as a catchup container does, with the
// status a test sets.
type fakeVerdict struct {
	mu     sync.Mutex
	status int
	state  copyState
}

func (f *fakeVerdict) ServeHTTP(w http.ResponseWriter, _ *http.Request) {
	f.mu.Lock()
	defer f.mu.Unlock()
	w.WriteHeader(f.status)
	fmt.Fprintf(w, "%s: 0 versions missing\n", f.state)
}

func (f *fakeVerdict) set(status int) { f.become(status, "") }

func (f *fakeVerdict) become(status int, state copyState) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.status, f.state = status, state
}

// A copy can hold the write the broker's report names and lack the writes
// of every other agent, so the first report of a library also waits for
// the pod's catchup container to read the copy as caught up.
func TestAReporterWaitsForTheVerdictOfItsCopy(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		catalog, _ := newSQLiteCatalog(t)
		seedTwoLibrariesInEveryTable(t, catalog)
		verdict := &fakeVerdict{status: http.StatusServiceUnavailable}
		server := apiservertest.Start(t, verdict)
		_, accepted, _ := servingReporterWith(t, catalog, noRetainedReport, io.Discard, func(r *reporter) {
			r.verdict, r.verdictClient = apiservertest.Host+catchupReadyPath, server.Client()
		})
		broker := waitForBroker(t, accepted)
		movies := libraryStatusTopic(defaultTopicBase, "house", "movies")

		time.Sleep(time.Minute)
		synctest.Wait()
		if publishedTopics(broker)[movies] {
			t.Fatal("the reporter published house/movies from a copy its catchup container reads as behind")
		}

		verdict.set(http.StatusOK)

		waitForTopic(t, broker, movies)
	})
}

// The bound of the wait covers the verdict as well, and the log says
// which of the two the copy did not reach.
func TestAReporterReportsAfterTheBoundOfTheVerdict(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		catalog, _ := newSQLiteCatalog(t)
		seedTwoLibrariesInEveryTable(t, catalog)
		var logged syncLog
		_, accepted, _ := servingReporterWith(t, catalog, noRetainedReport, &logged, func(r *reporter) {
			r.verdict, r.verdictClient = unreachableAddress+catchupReadyPath, refusedClient()
		})
		broker := waitForBroker(t, accepted)

		time.Sleep(reportSyncBound)
		waitForTopic(t, broker, libraryStatusTopic(defaultTopicBase, "house", "movies"))

		if !strings.Contains(logged.String(), "did not catch up with its peers") {
			t.Errorf("log = %q, want the copy that did not catch up", logged.String())
		}
	})
}

// A catchup container that takes the request and never answers reads as
// not caught up within the verdict's read timeout, so one stuck read
// cannot hold the reporter's loop.
func TestAVerdictThatNeverAnswersReadsNotCaughtUp(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		server := apiservertest.Start(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			<-r.Context().Done()
		}))
		r := &reporter{verdict: apiservertest.Host + catchupReadyPath, verdictClient: server.Client()}
		started := time.Now()

		caughtUp := r.caughtUp(t.Context())

		if caughtUp {
			t.Error("a verdict that never answered reads caught up")
		}
		if waited := time.Since(started); waited != verdictReadTimeout {
			t.Errorf("the read took %s, want the timeout %s", waited, verdictReadTimeout)
		}
	})
}
