package main

import (
	"io"
	"testing"
	"testing/synctest"
	"time"
)

// The rows of a Job can arrive after its finished run.
func TestAReporterOfADatabaseWaitsForTheRowsOfAFinishedRun(t *testing.T) {
	dir := databaseVolume(t, catalogSchemaPath)
	synctest.Test(t, func(t *testing.T) {
		catalog, agent := databaseCatalog(t, dir)
		report, accepted, _ := servingReporterWith(t, catalog, noRetainedReport, io.Discard,
			func(r *reporter) { r.inDatabase = true })
		broker := waitForBroker(t, accepted)
		topic := libraryStatusTopic(defaultTopicBase, "house", "movies")
		report.handleBusMessage(libraryRefreshTopic(defaultTopicBase, "house", "movies"), []byte("{}"))
		waitForTopic(t, broker, topic)
		time.Sleep(time.Minute)
		publishedTopics(broker)
		agent.Hold()
		if _, err := catalog.writeRun(t.Context(), "house/movies", closedRun); err != nil {
			t.Fatal(err)
		}
		agent.Changed()
		time.Sleep(time.Minute)
		if publishedTopics(broker)[topic] {
			t.Error("the reporter named a finished run before it had the rows of its Job")
		}

		if _, err := catalog.UpsertMovies(t.Context(), []movieRow{{Library: "house/movies", Id: "movie:tmdb:1", Kind: "movie"}}); err != nil {
			t.Fatal(err)
		}
		agent.Release()

		waitForReport(t, broker, topic, func(report libraryReport) bool {
			if len(report.Runs) != 0 && report.Titles != 1 {
				t.Errorf("the report has the run and %d titles, want the run with its title", report.Titles)
			}
			return len(report.Runs) == 1
		})
	})
}
