package main

import (
	"context"
	"errors"
	"io"
	"net/http"
	"path/filepath"
	"strings"
	"testing"
	"testing/synctest"
	"time"

	"github.com/liken-sh/liken/sqlite-operator/notify"
	"github.com/liken-sh/liken/sqlite-operator/notify/notifytest"
)

func TestAContainerOpensTheCatalogOfItsEnvironment(t *testing.T) {
	dir := databaseVolume(t, catalogSchemaPath)
	t.Setenv(catalogDatabaseVariable, dir)
	t.Setenv(walkMarksVariable, filepath.Join(t.TempDir(), "marks.sqlite"))

	catalog, place, err := openContainerCatalog(&http.Client{})

	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(catalog.copy.(*storeFile).close)
	t.Cleanup(catalog.marks.(*walkMarks).writer.close)
	wrote(t, catalog.copy, writeGenre("movie:tmdb:1", "Drama"))
	if held := answered(t, catalog.copy, statement{sql: `SELECT genre FROM genres`}); place != dir || len(held) != 1 {
		t.Errorf("the catalog is at %q with the genres %q, want the Database at %q with one", place, held, dir)
	}
}

// Each role that opens the catalog ends when the volume has no Database.
func TestARoleNeedsItsDatabase(t *testing.T) {
	t.Setenv(catalogDatabaseVariable, t.TempDir())
	t.Setenv(libraryWorkerVariable, workerEnrich)
	roles := map[string]func() error{
		"scan":   func() error { _, err := newScanner(time.Now(), io.Discard); return err },
		"facts":  func() error { _, err := newEnricher(io.Discard); return err },
		"report": func() error { _, err := newReporter(io.Discard); return err },
	}
	for name, start := range roles {
		t.Run(name, func(t *testing.T) {
			if err := start(); err == nil {
				t.Error("the role started without its Database")
			}
		})
	}
}

func TestAWalkOfADatabaseIsPaced(t *testing.T) {
	t.Setenv(catalogDatabaseVariable, databaseVolume(t, catalogSchemaPath))

	walk, err := newScanner(time.Now(), io.Discard)

	if err != nil {
		t.Fatal(err)
	}
	paced, ok := walk.catalog.copy.(*pacedCopy)
	if !ok {
		t.Fatalf("the walk writes with a %T, want the one that pauses", walk.catalog.copy)
	}
	t.Cleanup(paced.storeCopy.(*storeFile).close)
}

// databaseCatalog is the catalog of a container alone in its Job, in a
// Database, with the agent of its volume.
func databaseCatalog(t *testing.T, dir string) (*Catalog, *notifytest.Server) {
	t.Helper()
	return databaseCatalogWith(t, dir, filepath.Join(t.TempDir(), "marks.sqlite"))
}

// databaseCatalogWith takes the file for the marks of a walk, which the
// containers of one Job share.
func databaseCatalogWith(t *testing.T, dir, marks string) (*Catalog, *notifytest.Server) {
	t.Helper()
	catalog, end, err := openCatalogFile(t.Context(), dir, marks)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(end)
	file, agent := openTestStore(t, dir)
	catalog.copy.(*storeFile).agent = file.agent
	return catalog, agent
}

func TestAContainerWaitsForTheEditsOfTheOtherMachines(t *testing.T) {
	dir := databaseVolume(t, catalogSchemaPath)
	cases := []struct {
		name string
		does func(agent *notifytest.Server)
		want string
	}{
		{"they arrive", (*notifytest.Server).Release, ""},
		{"they never arrive", func(*notifytest.Server) {}, "did not get the edits of the others within 1m0s"},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				catalog, agent := databaseCatalog(t, dir)
				agent.Hold()
				answer := make(chan error, 1)
				go func() { answer <- awaitSyncedCopy(t.Context(), catalog, syncTarget{}, agentReader{}, time.Minute) }()
				synctest.Wait()
				if len(answer) != 0 {
					t.Fatal("the wait ended before the edits arrived")
				}

				c.does(agent)

				if err := <-answer; (err == nil) != (c.want == "") || err != nil && !strings.Contains(err.Error(), c.want) {
					t.Errorf("the wait answered %v, want %q", err, c.want)
				}
			})
		})
	}
}

var closedRun = libraryRun{Worker: workerEnrich, Job: "movies-walk-1",
	Started: time.Unix(10, 0).UTC(), Finished: time.Unix(20, 0).UTC()}

// A finished run says that the rows of its Job are safe, so it is written after
// they are.
func TestAFinishedRunOfADatabaseFollowsItsRows(t *testing.T) {
	dir := databaseVolume(t, catalogSchemaPath)
	synctest.Test(t, func(t *testing.T) {
		catalog, agent := databaseCatalog(t, dir)
		wrote(t, catalog.copy, writeGenre("movie:tmdb:1", "Drama"))
		agent.Hold()
		agent.Changed()
		done := make(chan error, 1)
		go func() { done <- handOff(t.Context(), catalog, "media/films", closedRun, nil, time.Hour) }()
		synctest.Wait()
		early := answered(t, catalog.copy, statement{sql: `SELECT job FROM runs`})

		agent.Release()
		synctest.Wait()
		agent.Changed()

		if err := <-done; err != nil {
			t.Fatal(err)
		}
		late := answered(t, catalog.copy, statement{sql: `SELECT job, actor, version FROM runs`})
		if len(early) != 0 || len(late) != 1 {
			t.Errorf("the runs were %q before the rows were safe and %q after, want none and one", early, late)
		}
	})
}

func TestTheHandOffOfADatabase(t *testing.T) {
	own := notify.Row{Table: "genres", Key: []string{"media/films", "movie:tmdb:1", "0"}}
	other := notify.Row{Table: "genres", Key: []string{"media/shows", "series:tmdb:1", "0"}}
	cases := []struct {
		name   string
		does   func(agent *notifytest.Server)
		want   string
		logged bool
	}{
		{name: "every row is safe", does: func(agent *notifytest.Server) { agent.Release() }},
		{name: "a row of the library is damaged", logged: true,
			does: func(agent *notifytest.Server) { agent.Doubt(own); agent.Release() }},
		{name: "a row of another library is damaged",
			does: func(agent *notifytest.Server) { agent.Doubt(other); agent.Release() }},
		{name: "the rows are never safe", does: func(*notifytest.Server) {}, want: "not safe on other machines after 1h0m0s"},
	}
	for _, c := range cases {
		dir := databaseVolume(t, catalogSchemaPath)
		t.Run(c.name, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				catalog, agent := databaseCatalog(t, dir)
				wrote(t, catalog.copy, writeGenre("movie:tmdb:1", "Drama"))
				agent.Hold()
				agent.Changed()
				var log strings.Builder
				done := make(chan error, 1)
				go func() { done <- handOff(t.Context(), catalog, "media/films", closedRun, &log, time.Hour) }()
				synctest.Wait()

				c.does(agent)
				synctest.Wait()
				agent.Changed()

				err := <-done
				if (err == nil) != (c.want == "") || err != nil && !strings.Contains(err.Error(), c.want) {
					t.Errorf("the hand-off answered %v, want %q", err, c.want)
				}
				if logged := log.Len() > 0; logged != c.logged {
					t.Errorf("log = %q, want a line: %v", log.String(), c.logged)
				}
			})
		})
	}
}

func TestTheHandOffFailsInAnotherCopy(t *testing.T) {
	err := withoutDoubts(&writeAgainError{}, closedRun, io.Discard)

	if !errors.Is(err, errWriteAgain) {
		t.Errorf("err = %v, want a Job that runs again", err)
	}
}

// The walk writes the rows of a title before its attempts, and here a file
// before the record of its probe. A phase that reads its gap in between does
// again what the ledger says is done.
func TestAPhaseOnADatabaseStartsAfterTheWalk(t *testing.T) {
	dir := databaseVolume(t, catalogSchemaPath)
	synctest.Test(t, func(t *testing.T) {
		catalog, _ := databaseCatalog(t, dir)
		work := phaseOf(t, catalog, factProbe, scanPhase)
		work.afterWalk = true
		seedProbeGap(t, catalog, work.root, "The Long Survey (1982)", "The Long Survey (1982).mkv")
		walk := newPhaseBoard(work.board.dir)
		if err := walk.start(scanPhase); err != nil {
			t.Fatal(err)
		}
		asked := 0
		probe := answeringProbe(ffprobeOfOneFile)
		answering(t, func(ctx context.Context, path string) ([]byte, error) { asked++; return probe(ctx, path) })
		done := make(chan error, 1)
		go func() { done <- work.runFacts(t.Context(), []string{factProbe}) }()
		time.Sleep(time.Minute)
		during := asked

		wrote(t, catalog.copy, statement{sql: `UPDATE files SET probed = modified`})
		if err := walk.finish(scanPhase, nil); err != nil {
			t.Fatal(err)
		}

		if err := <-done; err != nil || during != 0 || asked != 0 {
			t.Errorf("err = %v with %d probes during the walk and %d in all, want none", err, during, asked)
		}
	})
}

// A walk that failed can leave titles whose attempts are only in the ledgers.
func TestAPhaseOnADatabaseDoesNothingAfterAFailedWalk(t *testing.T) {
	dir := databaseVolume(t, catalogSchemaPath)
	synctest.Test(t, func(t *testing.T) {
		catalog, _ := databaseCatalog(t, dir)
		work := phaseOf(t, catalog, factProbe, scanPhase)
		work.afterWalk = true
		seedProbeGap(t, catalog, work.root, "The Long Survey (1982)", "The Long Survey (1982).mkv")
		asked := 0
		probe := answeringProbe(ffprobeOfOneFile)
		answering(t, func(ctx context.Context, path string) ([]byte, error) { asked++; return probe(ctx, path) })
		walk := newPhaseBoard(work.board.dir)
		if err := walk.start(scanPhase); err != nil {
			t.Fatal(err)
		}
		if err := walk.finish(scanPhase, errors.New("the volume does not answer")); err != nil {
			t.Fatal(err)
		}

		err := work.runFacts(t.Context(), []string{factProbe})

		if err != nil || asked != 0 {
			t.Errorf("err = %v with %d probes, want none after a walk that failed", err, asked)
		}
	})
}

func TestAPhaseThatIsStoppedDuringTheWalkEnds(t *testing.T) {
	dir := databaseVolume(t, catalogSchemaPath)
	synctest.Test(t, func(t *testing.T) {
		catalog, _ := databaseCatalog(t, dir)
		work := phaseOf(t, catalog, factProbe, scanPhase)
		work.afterWalk = true
		stopping, stop := context.WithCancel(t.Context())
		done := make(chan error, 1)
		go func() { done <- work.runFacts(stopping, []string{factProbe}) }()
		synctest.Wait()

		stop()

		if err := <-done; !errors.Is(err, context.Canceled) {
			t.Errorf("err = %v, want the end of the context", err)
		}
	})
}

// The operator starts a walk by the report of the Database. When the Database
// was made again since, the copy is empty, and the walk must not post each
// video of the library as added.
func TestAWalkNotesTheVideosOnlyInACopyThatWasWalked(t *testing.T) {
	walk := libraryRun{Worker: workerScan, Job: "movies-walk-1", Started: time.Unix(10, 0), Finished: time.Unix(20, 0)}
	failed := walk
	failed.Failure = "the volume does not answer"
	unfinished := walk
	unfinished.Finished = time.Time{}
	cases := []struct {
		name string
		runs []libraryRun
		want bool
	}{
		{"a copy that was walked", []libraryRun{walk}, true},
		{"a Database that was made again", nil, false},
		{"a copy whose last walk failed", []libraryRun{failed}, false},
		{"a copy whose last walk did not end", []libraryRun{unfinished}, false},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			catalog, _ := databaseCatalog(t, databaseVolume(t, catalogSchemaPath))
			for _, run := range c.runs {
				if _, _, err := catalog.UpsertRun(t.Context(), "house/movies", run); err != nil {
					t.Fatal(err)
				}
			}
			scan, log := notingScanner(t, catalog, syncTarget{actor: trialSyncActor})
			scan.inDatabase = true

			if err := scan.runPhase(t.Context()); err != nil {
				t.Fatal(err)
			}

			if _, err := scan.board.readNote(videosBeforeNote); (err == nil) != c.want {
				t.Errorf("the walk noted the videos: %v, want %v\n%s", err == nil, c.want, log)
			}
		})
	}
}

// The report of an empty Database is what starts the first walk.
func TestAReporterOfADatabaseReportsALibraryWithNoRow(t *testing.T) {
	dir := databaseVolume(t, catalogSchemaPath)
	synctest.Test(t, func(t *testing.T) {
		catalog, agent := databaseCatalog(t, dir)
		agent.Hold()
		report, accepted, _ := servingReporterWith(t, catalog, noRetainedReport, io.Discard,
			func(r *reporter) { r.inDatabase = true })
		broker := waitForBroker(t, accepted)
		report.handleBusMessage(libraryRefreshTopic(defaultTopicBase, "house", "movies"), []byte("{}"))
		time.Sleep(time.Minute)
		topic := libraryStatusTopic(defaultTopicBase, "house", "movies")
		if early := publishedTopics(broker); early[topic] {
			t.Error("the reporter reported a copy that had not caught up")
		}

		agent.Release()

		waitForTopic(t, broker, topic)
	})
}

// A copy that never catches up is reported after the bound, as with Corrosion.
func TestAReporterOfADatabaseReportsAfterTheBound(t *testing.T) {
	dir := databaseVolume(t, catalogSchemaPath)
	synctest.Test(t, func(t *testing.T) {
		catalog, agent := databaseCatalog(t, dir)
		agent.Hold()
		log := &syncLog{}
		report, accepted, _ := servingReporterWith(t, catalog, noRetainedReport, log, func(r *reporter) { r.inDatabase = true })
		broker := waitForBroker(t, accepted)
		report.handleBusMessage(libraryRefreshTopic(defaultTopicBase, "house", "movies"), []byte("{}"))

		time.Sleep(reportSyncBound + time.Second)

		if !publishedTopics(broker)[libraryStatusTopic(defaultTopicBase, "house", "movies")] {
			t.Error("the reporter published nothing after the bound")
		}
		waitForLog(t, log, "can lack rows")
	})
}
