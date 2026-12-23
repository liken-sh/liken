package main

// What these tests read: the marks that decide what a sweep keeps, where the
// clock was wrong, where a rescan ran beside the walk, and where a fact failed.

import (
	"io"
	"os"
	"path/filepath"
	"slices"
	"testing"
	"testing/synctest"
	"time"
)

const (
	keptFilm    = "The Cellar (1979)"
	removedFilm = "Dry Creek (1992)"
	markLibrary = "house/movies"
)

// A volume of two films, one of which a test removes or changes.
func twoFilmVolume(t *testing.T) string {
	t.Helper()
	root := t.TempDir()
	for folder, id := range map[string]string{keptFilm: "2", removedFilm: "1"} {
		writeFile(t, filepath.Join(root, folder, folder+".mkv"), "video")
		writeFile(t, filepath.Join(root, folder, movieNFOName),
			`<movie><title>`+folder+`</title><genre>Horror</genre><genre>Drama</genre><uniqueid type="tmdb">`+id+`</uniqueid></movie>`)
	}
	return root
}

// A full walk as the scan container runs one, with its sweep.
func scanVolume(t *testing.T, catalog *Catalog, root string) {
	t.Helper()
	scan := &scanner{root: root, library: markLibrary, kind: libraryKindMovies, catalog: catalog, log: io.Discard}
	if err := scan.fullWalk(t.Context()); err != nil {
		t.Fatal(err)
	}
}

// Every row of the tables that hold a title, as one list.
func rowsUnder(t *testing.T, catalog *Catalog, folder, id string) []string {
	t.Helper()
	lines, err := catalog.queryStrings(t.Context(), `SELECT 'movie ' || id FROM movies WHERE id = ?2 `+
		`UNION ALL SELECT 'file ' || path FROM files WHERE path LIKE ?1 `+
		`UNION ALL SELECT 'link ' || path || ' ' || item FROM file_items WHERE path LIKE ?1 `+
		`UNION ALL SELECT 'genre ' || genre FROM genres WHERE item = ?2 `+
		`UNION ALL SELECT 'attempt ' || item FROM attempts WHERE item = ?2`, []any{folder + "%", id})
	if err != nil {
		t.Fatal(err)
	}
	return lines
}

// The clock was a year ahead for one walk and one attempt, and the film's file
// is dated ahead too. The film leaves with the next walk after the clock is
// right.
func TestAFilmFromAWrongClockLeavesTheCatalog(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		catalog, root := newThemeCatalog(t), twoFilmVolume(t)
		ahead := time.Now().AddDate(1, 0, 0)
		video := filepath.Join(root, removedFilm, removedFilm+".mkv")
		if err := os.Chtimes(video, ahead, ahead); err != nil {
			t.Fatal(err)
		}
		if err := flushWalk(t.Context(), catalog, walkMovies(root, markLibrary, nil), ahead.UnixNano()); err != nil {
			t.Fatal(err)
		}
		if _, err := catalog.UpsertAttempts(t.Context(), []attemptRow{{Library: markLibrary, Item: "movie:tmdb:1",
			Fact: factOverview, At: ahead.Unix(), Result: attemptFound}}); err != nil {
			t.Fatal(err)
		}
		if err := os.RemoveAll(filepath.Join(root, removedFilm)); err != nil {
			t.Fatal(err)
		}
		time.Sleep(24 * time.Hour)

		scanVolume(t, catalog, root)

		if rows := rowsUnder(t, catalog, removedFilm, "movie:tmdb:1"); len(rows) != 0 {
			t.Errorf("rows = %q, want none", rows)
		}
	})
}

// A file dated ahead keeps no link to the id its title had before.
func TestAFileFromTheFutureLosesItsOldLink(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		catalog, root := newThemeCatalog(t), twoFilmVolume(t)
		video := filepath.Join(root, removedFilm, removedFilm+".mkv")
		ahead := time.Now().AddDate(5, 0, 0)
		if err := os.Chtimes(video, ahead, ahead); err != nil {
			t.Fatal(err)
		}
		scanVolume(t, catalog, root)
		writeFile(t, filepath.Join(root, removedFilm, movieNFOName),
			`<movie><title>Dry Creek</title><uniqueid type="tmdb">77</uniqueid></movie>`)
		time.Sleep(24 * time.Hour)

		scanVolume(t, catalog, root)

		links, err := catalog.queryStrings(t.Context(), `SELECT item FROM file_items WHERE path LIKE ?`, []any{removedFilm + "%.mkv"})
		if err != nil || !slices.Equal(links, []string{"movie:tmdb:77"}) {
			t.Errorf("links = %q, %v, want the new id alone", links, err)
		}
	})
}

// The walk began, a rescan of one folder began after it, and their writes and
// sweeps cross in each order. The film is on the volume all along.
func TestAWalkAndARescanKeepEachOthersRows(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		catalog, root := newThemeCatalog(t), twoFilmVolume(t)
		walk := walkMovies(root, markLibrary, nil)
		epoch := time.Now().UnixNano()
		time.Sleep(time.Second)
		later := time.Now().UnixNano()
		rescan := readFolder(folderScan{root: root, library: markLibrary, kind: libraryKindMovies}, filepath.Join(root, removedFilm))
		if err := flushWalk(t.Context(), catalog, rescan, later); err != nil {
			t.Fatal(err)
		}
		written := rowsUnder(t, catalog, removedFilm, "movie:tmdb:1")
		if err := flushWalk(t.Context(), catalog, walk, epoch); err != nil {
			t.Fatal(err)
		}

		if _, err := pruneScope(t.Context(), catalog, markLibrary, removedFilm, later); err != nil {
			t.Fatal(err)
		}
		if _, err := pruneLibrary(t.Context(), catalog, markLibrary, epoch); err != nil {
			t.Fatal(err)
		}

		if rows := rowsUnder(t, catalog, removedFilm, "movie:tmdb:1"); !slices.Equal(rows, written) {
			t.Errorf("rows = %q, want %q", rows, written)
		}
	})
}

// A rescan marks again the one film the walk marked, so no mark has the walk's
// own epoch. The walk still sweeps the film that left.
func TestAWalkWhoseEveryMarkARescanMadeAgainStillSweeps(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		catalog, root := newThemeCatalog(t), twoFilmVolume(t)
		scanVolume(t, catalog, root)
		time.Sleep(24 * time.Hour)
		if err := os.RemoveAll(filepath.Join(root, removedFilm)); err != nil {
			t.Fatal(err)
		}
		epoch := time.Now().UnixNano()
		if err := flushWalk(t.Context(), catalog, walkMovies(root, markLibrary, nil), epoch); err != nil {
			t.Fatal(err)
		}
		time.Sleep(time.Second)
		scan := folderScan{root: root, library: markLibrary, kind: libraryKindMovies}
		if _, _, _, err := rescanFolder(t.Context(), catalog, scan, filepath.Join(root, keptFilm)); err != nil {
			t.Fatal(err)
		}

		if _, err := pruneLibrary(t.Context(), catalog, markLibrary, epoch); err != nil {
			t.Fatal(err)
		}

		if rows := rowsUnder(t, catalog, removedFilm, "movie:tmdb:1"); len(rows) != 0 {
			t.Errorf("rows = %q, want none for the film that left", rows)
		}
		if rows := rowsUnder(t, catalog, keptFilm, "movie:tmdb:2"); len(rows) == 0 {
			t.Error("the film on the volume has no row")
		}
	})
}

// A rescan can mark while a walk begins, so a mark a moment ahead stays.
func TestTheFirstActOfAWalkDropsOnlyTheMarksFarAhead(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		catalog, _ := newSQLiteCatalog(t)
		if err := catalog.ensureSeen(t.Context()); err != nil {
			t.Fatal(err)
		}
		for id, ahead := range map[string]time.Duration{"a moment": time.Second, "a day": 24 * time.Hour} {
			if _, err := catalog.markSeen(t.Context(), []string{id}, time.Now().Add(ahead).UnixNano()); err != nil {
				t.Fatal(err)
			}
		}

		if _, err := catalog.beginMarks(t.Context()); err != nil {
			t.Fatal(err)
		}

		marks, err := catalog.queryStrings(t.Context(), `SELECT id FROM seen`, nil)
		if err != nil || !slices.Equal(marks, []string{"a moment"}) {
			t.Errorf("marks = %q, %v, want the near one", marks, err)
		}
	})
}

// Marks a nanosecond apart are two marks, as they are in the real catalog.
func TestAMarkOneNanosecondBehindIsBehind(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		catalog, root := newThemeCatalog(t), twoFilmVolume(t)
		epoch := time.Now().UnixNano()
		if err := flushWalk(t.Context(), catalog, walkMovies(root, markLibrary, nil), epoch); err != nil {
			t.Fatal(err)
		}
		if _, err := catalog.markSeen(t.Context(), []string{seenItem + "movie:tmdb:2"}, epoch+1); err != nil {
			t.Fatal(err)
		}

		if _, err := pruneLibrary(t.Context(), catalog, markLibrary, epoch+1); err != nil {
			t.Fatal(err)
		}

		if rows := rowsUnder(t, catalog, removedFilm, "movie:tmdb:1"); len(rows) != 0 {
			t.Errorf("rows = %q, want none", rows)
		}
	})
}

// A fact that failed beside the walk wrote no row, and a fact that wrote one
// table wrote no other. Neither keeps a row that the volume no longer has.
func TestAnAttemptBesideTheWalkKeepsNoStaleRow(t *testing.T) {
	const film, person = "movie:tmdb:4242", ".contributors/ir/iris-kell"
	stale := map[string]*walkResult{
		"credits":  {credits: []creditRow{{Library: contributorLibrary, Item: film, Billing: 3, Name: "Tod Harker"}}},
		"genres":   {genres: []genreRow{{Library: contributorLibrary, Item: film, Rank: 3, Genre: "Horror"}}},
		"themes":   {themes: []themeRow{{Library: contributorLibrary, Item: film, Theme: "heists", Kind: "movies", Score: 4}}},
		"trailers": {trailers: []trailerRow{{Library: contributorLibrary, Item: film, Provider: providerBlockTMDb, Key: "old"}}},
		"contributor_ids": {contributorAliases: []contributorAliasRow{{Library: contributorLibrary, Path: person,
			Scheme: "imdb", ID: "nm9000031"}}},
	}
	for table, rows := range stale {
		t.Run(table, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				work, catalog, epoch := walkedLibrary(t, besideNFO)
				if err := upsertWalk(t.Context(), catalog, rows); err != nil {
					t.Fatal(err)
				}
				folder := filepath.Join(work.root, besideFolder)
				for _, fact := range []string{factOverview, factCredits, factKeywords, factTrailer, factPoster} {
					work.recordAttempt(folder, fact, likenSelfPath, attemptError, time.Now())
				}
				work.recordAttempt(filepath.Join(work.root, person), factContributorIDs, likenSelfPath, attemptError, time.Now())
				if table != "contributor_ids" {
					posterBeside(t, work)
				}

				if _, err := pruneLibrary(t.Context(), catalog, contributorLibrary, epoch); err != nil {
					t.Fatal(err)
				}

				if held := catalogLines(t, catalog, `SELECT count(*) || '' FROM `+table+` WHERE library = ?`); held[0] != "0" {
					t.Errorf("%s holds %s rows, want none", table, held[0])
				}
			})
		})
	}
}

// Each write of the fact is refused in turn, the marks among them. The sweep
// deletes no row that the fact did write, because a row whose mark was refused
// is not written.
func TestTheSweepDeletesNoRowOfAFactWhoseWriteFailed(t *testing.T) {
	const everyRow = `SELECT name FROM credits WHERE library = ?1 UNION ALL SELECT genre FROM genres WHERE library = ?1 ` +
		`UNION ALL SELECT path FROM contributors WHERE library = ?1 UNION ALL SELECT item || concern FROM attempts WHERE library = ?1`
	for writes := 1; writes <= 14; writes++ {
		synctest.Test(t, func(t *testing.T) {
			catalog, agent := newSQLiteCatalog(t)
			root := t.TempDir()
			writeFile(t, filepath.Join(root, besideFolder, movieNFOName), besideNFO)
			epoch, err := catalog.beginMarks(t.Context())
			if err != nil {
				t.Fatal(err)
			}
			if err := flushWalk(t.Context(), catalog, walkMovies(root, contributorLibrary, nil), epoch); err != nil {
				t.Fatal(err)
			}
			time.Sleep(time.Minute)
			work, _ := testEnricher(t, libraryKindMovies, root, catalog)
			agent.transactionsLeft = writes
			nfoFactBeside(factCredits)(t, work)
			agent.transactionsLeft = 0
			written := catalogLines(t, catalog, everyRow)

			if _, err := pruneLibrary(t.Context(), catalog, contributorLibrary, epoch); err != nil {
				t.Fatal(err)
			}

			if held := catalogLines(t, catalog, everyRow); !slices.Equal(held, written) {
				t.Errorf("with write %d refused, rows = %q, want %q", writes, held, written)
			}
		})
	}
}

// The same for a rescan that found a title after the walk had passed it.
func TestTheSweepDeletesNoRowOfARescanWhoseWriteFailed(t *testing.T) {
	const newFilm = "movie:tmdb:1"
	for writes := 1; writes <= 8; writes++ {
		synctest.Test(t, func(t *testing.T) {
			catalog, agent := newSQLiteCatalog(t)
			root := twoFilmVolume(t)
			scan := folderScan{root: root, library: markLibrary, kind: libraryKindMovies}
			epoch, err := catalog.beginMarks(t.Context())
			if err != nil {
				t.Fatal(err)
			}
			if err := flushWalk(t.Context(), catalog, readFolder(scan, filepath.Join(root, keptFilm)), epoch); err != nil {
				t.Fatal(err)
			}
			time.Sleep(time.Minute)
			agent.transactionsLeft = writes
			_ = flushWalk(t.Context(), catalog, readFolder(scan, filepath.Join(root, removedFilm)), time.Now().UnixNano())
			agent.transactionsLeft = 0
			written := rowsUnder(t, catalog, removedFilm, newFilm)

			if _, err := pruneLibrary(t.Context(), catalog, markLibrary, epoch); err != nil {
				t.Fatal(err)
			}

			if held := rowsUnder(t, catalog, removedFilm, newFilm); !slices.Equal(held, written) {
				t.Errorf("with write %d refused, rows = %q, want %q", writes, held, written)
			}
		})
	}
}

// The clock was an hour ahead when a walk began, and it is corrected before the
// walk ends. A rescan beside the walk then finds the walk's own marks in the
// future. It leaves them, because the walk's sweep reads them.
func TestARescanKeepsTheMarksOfAWalkFromAWrongClock(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		catalog, root := newThemeCatalog(t), twoFilmVolume(t)
		epoch := time.Now().Add(time.Hour).UnixNano()
		if err := flushWalk(t.Context(), catalog, walkMovies(root, markLibrary, nil), epoch); err != nil {
			t.Fatal(err)
		}
		scan := folderScan{root: root, library: markLibrary, kind: libraryKindMovies}
		if _, _, _, err := rescanFolder(t.Context(), catalog, scan, filepath.Join(root, keptFilm)); err != nil {
			t.Fatal(err)
		}
		before := rowsUnder(t, catalog, removedFilm, "movie:tmdb:1")
		if err := flushWalk(t.Context(), catalog, readFolder(scan, filepath.Join(root, keptFilm)), epoch); err != nil {
			t.Fatal(err)
		}

		if _, err := pruneLibrary(t.Context(), catalog, markLibrary, epoch); err != nil {
			t.Fatal(err)
		}

		if after := rowsUnder(t, catalog, removedFilm, "movie:tmdb:1"); !slices.Equal(after, before) {
			t.Errorf("rows = %q, want %q", after, before)
		}
	})
}
