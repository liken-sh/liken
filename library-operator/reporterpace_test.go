package main

import (
	"encoding/json"
	"fmt"
	"io"
	"testing"
	"testing/synctest"
	"time"

	"github.com/liken-sh/liken/sqlite-operator/notify/notifytest"
)

// pacedReporter serves the reports of a Database with one library, and has
// published the first ones.
func pacedReporter(t *testing.T, dir string) (*Catalog, *notifytest.Server, *fakeBroker) {
	t.Helper()
	catalog, agent := databaseCatalog(t, dir)
	report, accepted, _ := servingReporterWith(t, catalog, noRetainedReport, io.Discard,
		func(r *reporter) { r.inDatabase = true })
	broker := waitForBroker(t, accepted)
	report.handleBusMessage(libraryRefreshTopic(defaultTopicBase, "house", "movies"), []byte("{}"))
	waitForTopic(t, broker, libraryStatusTopic(defaultTopicBase, "house", "movies"))
	time.Sleep(time.Minute)
	publishedTopics(broker)
	return catalog, agent, broker
}

// moviesReports takes the reports that the broker has of the library.
func moviesReports(t *testing.T, broker *fakeBroker) []libraryReport {
	t.Helper()
	var reports []libraryReport
	for {
		select {
		case published := <-broker.pubs:
			if published.topic != libraryStatusTopic(defaultTopicBase, "house", "movies") {
				continue
			}
			var report libraryReport
			if err := json.Unmarshal(published.payload, &report); err != nil {
				t.Fatal(err)
			}
			reports = append(reports, report)
		default:
			return reports
		}
	}
}

func writeMovie(t *testing.T, catalog *Catalog, agent *notifytest.Server, number int) {
	t.Helper()
	row := movieRow{Library: "house/movies", Id: fmt.Sprintf("movie:tmdb:%d", number), Kind: "movie"}
	if _, err := catalog.UpsertMovies(t.Context(), []movieRow{row}); err != nil {
		t.Fatal(err)
	}
	agent.Changed()
}

// A walk writes several times a second.
func TestAReporterOfADatabaseRestsWhileAWalkWrites(t *testing.T) {
	dir := databaseVolume(t, catalogSchemaPath)
	synctest.Test(t, func(t *testing.T) {
		catalog, agent, broker := pacedReporter(t, dir)
		const writes = 120
		var reports []libraryReport
		for number := range writes {
			writeMovie(t, catalog, agent, number)
			time.Sleep(time.Second / 2)
			reports = append(reports, moviesReports(t, broker)...)
		}
		time.Sleep(time.Minute)
		reports = append(reports, moviesReports(t, broker)...)

		if len(reports) < 10 || len(reports) > 14 {
			t.Errorf("the reporter published %d reports in a minute of changes, want one about every 5 s", len(reports))
		}
		if last := reports[len(reports)-1]; last.Titles != writes {
			t.Errorf("the last report has %d titles, want all %d", last.Titles, writes)
		}
	})
}

// The operator starts the next Job when it reads that a run finished.
func TestAReporterOfADatabaseReportsAFinishedRunWithoutARest(t *testing.T) {
	dir := databaseVolume(t, catalogSchemaPath)
	synctest.Test(t, func(t *testing.T) {
		catalog, agent, broker := pacedReporter(t, dir)
		writeMovie(t, catalog, agent, 1)
		time.Sleep(time.Second)
		if got := len(moviesReports(t, broker)); got != 1 {
			t.Fatalf("the reporter published %d reports of the first change, want 1", got)
		}

		if _, err := catalog.writeRun(t.Context(), "house/movies", closedRun); err != nil {
			t.Fatal(err)
		}
		agent.Changed()
		time.Sleep(time.Second)

		reports := moviesReports(t, broker)
		if len(reports) != 1 || len(reports[0].Runs) != 1 {
			t.Errorf("the reporter published %+v a second after the run finished, want one report with the run", reports)
		}
	})
}

func TestARestIsLongerAfterALongRound(t *testing.T) {
	cases := []struct{ round, want time.Duration }{
		{0, 5 * time.Second},
		{time.Second, 5 * time.Second},
		{3 * time.Second, 12 * time.Second},
	}
	for _, c := range cases {
		if got := restAfter(c.round); got != c.want {
			t.Errorf("the rest after a round of %s is %s, want %s", c.round, got, c.want)
		}
	}
}

// A reporter that opened a connection for each table was killed at 64Mi.
func TestAReporterOfADatabaseKeepsAFewConnections(t *testing.T) {
	dir := databaseVolume(t, catalogSchemaPath)
	synctest.Test(t, func(t *testing.T) {
		catalog, agent, broker := pacedReporter(t, dir)
		for number := range 10 {
			writeMovie(t, catalog, agent, number)
			time.Sleep(10 * time.Second)
			publishedTopics(broker)
		}

		stats := catalog.copy.(*storeFile).reader.Stats()
		if stats.OpenConnections > 4 {
			t.Errorf("the reporter has %d connections, want at most 4", stats.OpenConnections)
		}
		if stats.MaxIdleClosed != 0 {
			t.Errorf("the reporter closed %d connections and opened others for them, want none", stats.MaxIdleClosed)
		}
	})
}
