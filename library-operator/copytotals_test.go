package main

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"maps"
	"net/http"
	"sync/atomic"
	"testing"
	"testing/synctest"
	"time"

	"github.com/liken-sh/liken/kubernetes/apiservertest"
)

// totalsOver is every message on one totals topic that the broker receives
// in this much time. It keeps reading, because the broker stops at a full
// channel.
func totalsOver(t *testing.T, broker *fakeBroker, topic string, over time.Duration) []storeTotals {
	t.Helper()
	var held []storeTotals
	end := time.After(over)
	for {
		select {
		case <-end:
			return held
		case published := <-broker.pubs:
			if published.topic != topic {
				continue
			}
			if !published.retained {
				t.Error("the totals are not retained")
			}
			var totals storeTotals
			if err := json.Unmarshal(published.payload, &totals); err != nil {
				t.Fatal(err)
			}
			held = append(held, totals)
		}
	}
}

func settledTotals(t *testing.T, broker *fakeBroker, over time.Duration) []storeTotals {
	t.Helper()
	return totalsOver(t, broker, catalogTotalsTopic(defaultTopicBase, "house"), over)
}

// A screen compares its own copy table by table, so the totals name every
// replicated table, the empty ones too, and count the rows of every library.
func TestTheTotalsCountEveryReplicatedTable(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		catalog, _ := newSQLiteCatalog(t)
		seedTwoLibrariesInEveryTable(t, catalog)

		tables, err := catalog.countTables(t.Context(), catalogTables)
		if err != nil {
			t.Fatal(err)
		}

		if len(tables) != len(catalogTables) {
			t.Errorf("the totals name %d tables, want the %d of the schema", len(tables), len(catalogTables))
		}
		for _, table := range catalogTables {
			want, err := catalog.queryInt(t.Context(), "SELECT count(*) FROM "+table, nil)
			if err != nil {
				t.Fatal(err)
			}
			if got, named := tables[table]; !named || got != want {
				t.Errorf("tables[%s] = %d (named %t), want %d", table, got, named, want)
			}
		}
	})
}

// Rows that land move the totals once, and a catalog at rest publishes
// nothing more.
func TestTheReporterPublishesTotalsOnlyWhenTheyChange(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		catalog, _ := newSQLiteCatalog(t)
		seedTwoLibrariesInEveryTable(t, catalog)
		_, accepted, _ := servingReporter(t, catalog)
		broker := waitForBroker(t, accepted)
		first := settledTotals(t, broker, time.Minute)
		if len(first) == 0 {
			t.Fatal("the reporter published no totals")
		}
		before := first[len(first)-1].Tables

		if err := upsertWalk(t.Context(), catalog,
			walkOfOneTitle("house/movies", "movie:tmdb:9", "Ninefold (2009)", "movie:path:ninefold-2009")); err != nil {
			t.Fatal(err)
		}
		after := settledTotals(t, broker, time.Minute)

		if len(after) != 1 || after[0].Tables["movies"] != before["movies"]+1 {
			t.Errorf("totals = %+v, want one message with one more movie than %d", after, before["movies"])
		}
		if quiet := settledTotals(t, broker, time.Hour); len(quiet) != 0 {
			t.Errorf("a catalog at rest published %+v, want nothing", quiet)
		}
	})
}

// A copy that is still filling holds too few rows, and its totals would
// make every screen look complete. A copy that is ready only because its
// wait ended is no better.
func TestACopyThatHasNotCaughtUpPublishesNoTotals(t *testing.T) {
	cases := []struct {
		name      string
		status    int
		state     copyState
		publishes bool
	}{
		{"receiving", http.StatusServiceUnavailable, stateReceiving, false},
		{"behind", http.StatusServiceUnavailable, stateBehind, false},
		{"not quiet", http.StatusOK, stateNotQuiet, false},
		{"caught up", http.StatusOK, stateCaughtUp, true},
		{"gaps no peer holds", http.StatusOK, stateGapsNoPeerHolds, true},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				catalog, _ := newSQLiteCatalog(t)
				seedTwoLibrariesInEveryTable(t, catalog)
				verdict := &fakeVerdict{status: c.status, state: c.state}
				server := apiservertest.Start(t, verdict)
				_, accepted, _ := servingReporterWith(t, catalog, noRetainedReport, io.Discard, func(r *reporter) {
					r.verdict, r.verdictClient = apiservertest.Host+catchupReadyPath, server.Client()
				})
				broker := waitForBroker(t, accepted)

				// Past the bound after which the reports go out anyway.
				held := settledTotals(t, broker, 2*reportSyncBound)

				if published := len(held) > 0; published != c.publishes {
					t.Errorf("published totals = %t, want %t", published, c.publishes)
				}
			})
		})
	}
}

// A verdict that turns ready changes no table, so the reporter looks again
// by itself while it holds the totals back.
func TestTheTotalsFollowTheVerdictWithNoChangeOfATable(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		catalog, _ := newSQLiteCatalog(t)
		seedTwoLibrariesInEveryTable(t, catalog)
		verdict := &fakeVerdict{status: http.StatusServiceUnavailable, state: stateReceiving}
		server := apiservertest.Start(t, verdict)
		_, accepted, _ := servingReporterWith(t, catalog, noRetainedReport, io.Discard, func(r *reporter) {
			r.verdict, r.verdictClient = apiservertest.Host+catchupReadyPath, server.Client()
		})
		broker := waitForBroker(t, accepted)
		if held := settledTotals(t, broker, 2*reportSyncBound); len(held) != 0 {
			t.Fatalf("a filling copy published %+v", held)
		}

		verdict.become(http.StatusOK, stateCaughtUp)

		if held := settledTotals(t, broker, 2*totalsDebounce); len(held) == 0 {
			t.Error("the copy caught up and published no totals")
		}
	})
}

// A copy that is behind the newest confirmed run on the broker waits, and so
// do its totals, which is the guard of a catalog of one copy.
func TestTheTotalsWaitForTheReportOfEveryLibrary(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		catalog, agent := newSQLiteCatalog(t)
		seedTwoLibrariesInEveryTable(t, catalog)
		_, accepted, _ := servingReporterAfter(t, catalog, retainedMoviesReport, io.Discard)
		broker := waitForBroker(t, accepted)
		if held := settledTotals(t, broker, time.Minute); len(held) != 0 {
			t.Fatalf("a copy behind the broker's report published %+v", held)
		}

		agent.holdVersion(t, laterActor, laterVersion)

		if held := settledTotals(t, broker, time.Minute); len(held) == 0 {
			t.Error("the copy reached the broker's report and published no totals")
		}
	})
}

// An empty copy names no library. It may be the copy of a volume that was
// lost, so it says nothing about how many rows there are.
func TestAnEmptyCopyPublishesNoTotals(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		catalog, _ := newSQLiteCatalog(t)
		_, accepted, _ := servingReporter(t, catalog)
		broker := waitForBroker(t, accepted)

		if held := settledTotals(t, broker, time.Hour); len(held) != 0 {
			t.Errorf("an empty copy published %+v", held)
		}
	})
}

// A broker that restarts drops its retained messages, so each connect
// publishes the totals again.
func TestEachConnectPublishesTheTotalsAgain(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		catalog, _ := newSQLiteCatalog(t)
		seedTwoLibrariesInEveryTable(t, catalog)
		report, accepted, _ := servingReporter(t, catalog)
		broker := waitForBroker(t, accepted)
		first := settledTotals(t, broker, time.Minute)

		report.onConnect(report.bus)
		again := settledTotals(t, broker, time.Second)

		if len(first) == 0 || len(again) != 1 || !maps.Equal(again[0].Tables, first[len(first)-1].Tables) {
			t.Errorf("a connect published %+v, want the totals of before, %+v", again, first)
		}
	})
}

// A count the agent refuses leaves the retained totals where they are.
func TestAFailedCountPublishesNoTotals(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		server := apiservertest.Start(t, http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
			http.Error(w, "no", http.StatusInternalServerError)
		}))
		var logged syncLog
		totals := &copyTotals{
			tables: catalogTables,
			agent:  NewCatalog(apiservertest.Host, server.Client()),
			logf:   (&reporter{log: &logged}).logf,
			publish: func(_ context.Context, topic string, payload []byte, _ bool) error {
				t.Errorf("published %s on %q from a failed count", payload, topic)
				return nil
			},
		}

		if totals.count(t.Context()) {
			t.Error("a failed count reads as done")
		}
		if logged.String() == "" {
			t.Error("the failed count wrote no line")
		}
	})
}

// countedTotals runs the totals of a seeded catalog against a bus that
// answers each publish this way. It hands back how many times the tables
// were counted and how many times a message was offered.
func countedTotals(t *testing.T, answer func(ctx context.Context) error) (totals *copyTotals, counts, offers *atomic.Int64) {
	t.Helper()
	catalog, agent := newSQLiteCatalog(t)
	seedTwoLibrariesInEveryTable(t, catalog)
	counts, offers = new(atomic.Int64), new(atomic.Int64)
	server := apiservertest.Start(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		counts.Add(1)
		agent.ServeHTTP(w, r)
	}))
	totals = &copyTotals{
		topic:  catalogTotalsTopic(defaultTopicBase, "house"),
		tables: catalogTables,
		agent:  NewCatalog(apiservertest.Host, server.Client()),
		logf:   (&reporter{log: io.Discard}).logf,
		publish: func(ctx context.Context, _ string, _ []byte, _ bool) error {
			offers.Add(1)
			return answer(ctx)
		},
		changed: make(chan struct{}, 1),
	}
	ctx, stop := context.WithCancel(t.Context())
	done := make(chan struct{})
	go func() {
		defer close(done)
		totals.run(ctx)
	}()
	t.Cleanup(func() {
		stop()
		<-done
	})
	return totals, counts, offers
}

// While the broker is away the tables are counted once, and again only when
// one changes. The connect then sends the last count.
func TestABrokerThatIsAwayCostsOneCount(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		totals, counts, _ := countedTotals(t, func(context.Context) error { return errBusDisconnected })

		time.Sleep(time.Hour)
		if got := counts.Load(); got != 1 {
			t.Errorf("an outage of an hour cost %d counts, want 1", got)
		}
		markChanged(totals.changed)
		time.Sleep(time.Hour)
		if got := counts.Load(); got != 2 {
			t.Errorf("one change in the outage made %d counts, want 2", got)
		}

		dial, accepted := testBroker(t)
		bus := newBus(testBusAddress, "report-house", nil, totals.republish, nil)
		bus.dial = dial
		ctx, stop := context.WithCancel(t.Context())
		defer stop()
		go bus.Run(ctx)
		if held := settledTotals(t, waitForBroker(t, accepted), time.Minute); len(held) != 1 {
			t.Errorf("the connect published %+v, want the count of the outage", held)
		}
		stop()
		synctest.Wait()
	})
}

// A queue that stays full takes the same count later, with no new count.
func TestAFullQueueTakesTheSameCountLater(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		var full atomic.Bool
		full.Store(true)
		_, counts, offers := countedTotals(t, func(ctx context.Context) error {
			if !full.Load() {
				return nil
			}
			<-ctx.Done()
			return fmt.Errorf("the queue stayed full: %w", ctx.Err())
		})
		time.Sleep(5 * time.Minute)
		if offers.Load() < 2 {
			t.Error("a message the queue refused was not offered again")
		}

		full.Store(false)
		time.Sleep(time.Minute)
		taken := offers.Load()
		time.Sleep(time.Hour)

		if got := counts.Load(); got != 1 {
			t.Errorf("a full queue cost %d counts, want 1", got)
		}
		if got := offers.Load(); got != taken {
			t.Errorf("a message the queue took was offered %d times more", got-taken)
		}
	})
}

// Rows can go down too, to none at all. The process saw the rows, so the
// screens must hear that they are gone.
func TestTheTotalsFollowRowsThatAreDeleted(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		catalog, agent := newSQLiteCatalog(t)
		seedTwoLibrariesInEveryTable(t, catalog)
		report, accepted, _ := servingReporter(t, catalog)
		broker := waitForBroker(t, accepted)
		if len(settledTotals(t, broker, time.Minute)) == 0 {
			t.Fatal("the reporter published no totals")
		}

		for _, table := range catalogTables {
			if _, err := agent.db.Exec("DELETE FROM " + table); err != nil {
				t.Fatal(err)
			}
		}
		markChanged(report.totals.changed)
		after := settledTotals(t, broker, time.Minute)

		if len(after) != 1 || !noRows(after[0].Tables) {
			t.Errorf("totals = %+v, want one message of empty tables", after)
		}
	})
}

// The progress role publishes the rows of its own store by the same rules.
func TestTheProgressRolePublishesTheTotalsOfItsStore(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		role, broker, _ := servingProgress(t)
		topic := progressTotalsTopic(defaultTopicBase, "house")
		if empty := totalsOver(t, broker, topic, time.Minute); len(empty) != 0 {
			t.Fatalf("the only copy of an empty store published %+v", empty)
		}

		role.onMessage(playAudienceTopic(defaultTopicBase, "house", "play-1"),
			[]byte(`{"player":"den","people":["person-a","person-b"],"started":"2026-08-29T21:04:11Z"}`))
		held := totalsOver(t, broker, topic, time.Minute)

		if len(held) != 1 || held[0].Tables["plays"] != 1 || held[0].Tables["play_people"] != 2 ||
			len(held[0].Tables) != len(progressTables) {
			t.Errorf("totals = %+v, want one play of two people in %d tables", held, len(progressTables))
		}
	})
}

// A progress copy that has not caught up publishes no totals.
func TestAProgressCopyThatHasNotCaughtUpPublishesNoTotals(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		role, broker, _ := servingProgressWith(t, func(p *progress) {
			server := apiservertest.Start(t, &fakeVerdict{status: http.StatusServiceUnavailable, state: stateBehind})
			p.totals.verdict, p.totals.verdictClient = apiservertest.Host+catchupReadyPath, server.Client()
		})
		role.onMessage(playAudienceTopic(defaultTopicBase, "house", "play-1"),
			[]byte(`{"player":"den","people":["person-a"],"started":"2026-08-29T21:04:11Z"}`))

		if held := totalsOver(t, broker, progressTotalsTopic(defaultTopicBase, "house"), time.Hour); len(held) != 0 {
			t.Errorf("a copy that is behind published %+v", held)
		}
	})
}
