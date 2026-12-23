package main

// What these tests read: the phases of a Job write rows while the walk of the
// same Job runs, and the sweep at the end of that walk leaves them alone.

import (
	"path/filepath"
	"slices"
	"testing"
	"testing/synctest"
	"time"
)

const besideFolder = "Winter Harbour (2011)"

// A library of one film and one person, as a walk read it and marked it, and
// the enricher that works beside that walk.
func walkedLibrary(t *testing.T, nfo string) (*enricher, *Catalog, int64) {
	t.Helper()
	catalog, _ := newSQLiteCatalog(t)
	if err := catalog.ensureSeen(t.Context()); err != nil {
		t.Fatal(err)
	}
	root := t.TempDir()
	writeFile(t, filepath.Join(root, besideFolder, "Winter Harbour (2011).mkv"), "video")
	if nfo != "" {
		writeFile(t, filepath.Join(root, besideFolder, movieNFOName), nfo)
	}
	writeContributorEntry(t, root, "iris-kell", "name: Iris Kell\n")
	epoch := time.Now().UnixNano()
	walk := walkMovies(root, contributorLibrary, nil)
	for person := range walkContributors(root, contributorLibrary) {
		appendFolder(walk, person)
	}
	if err := flushWalk(t.Context(), catalog, walk, epoch); err != nil {
		t.Fatal(err)
	}
	time.Sleep(time.Minute)
	work, _ := testEnricher(t, libraryKindMovies, root, catalog)
	return work, catalog, epoch
}

const besideNFO = `<movie><title>Winter Harbour</title><uniqueid type="tmdb" default="true">4242</uniqueid></movie>`

func nfoFactBeside(fact string) func(*testing.T, *enricher) {
	return func(t *testing.T, work *enricher) {
		fake := &fakeAnswerer{name: "tmdb", facts: nfoFacts, answers: harbourAnswers()}
		if err := work.nfoGap(t.Context(), fact, lineOf(fake)); err != nil {
			t.Fatal(err)
		}
	}
}

func identityBeside(t *testing.T, work *enricher) {
	client, _ := newFakeTMDb(t, map[string]string{
		tmdbKey("/3/search/movie", "Winter Harbour", "2011"): `{"results":[` +
			tmdbResultJSON(4242, "Winter Harbour", "2011-05-06") + `]}`,
	})
	if err := work.identityGap(t.Context(), client); err != nil {
		t.Fatal(err)
	}
}

func posterBeside(t *testing.T, work *enricher) {
	client, _ := newArtTMDb(t, map[string]string{
		tmdbKey("/3/movie/4242/images", "", ""): imagesAnswer(tmdbPosters, "/quiet.jpg", artLanguage),
		tmdbKey("/t/p/w780/quiet.jpg", "", ""):  testImage,
	})
	if err := work.artGap(t.Context(), factPoster, tmdbArtLine(client)); err != nil {
		t.Fatal(err)
	}
}

func trailerBeside(t *testing.T, work *enricher) {
	work.recordTrailers(filepath.Join(work.root, besideFolder), []trailerEntry{{Provider: providerBlockTMDb, Key: "abc",
		Site: "YouTube", Name: "Trailer", Kind: "Trailer"}},
		[]string{providerBlockTMDb}, attemptFound)
}

func personIDsBeside(t *testing.T, work *enricher) {
	writeContributorEntry(t, work.root, "iris-kell", "name: Iris Kell\nids: {tmdb: 9031}\n")
	work.recordContributor(filepath.Join(work.root, ".contributors/ir/iris-kell"), factContributorIDs,
		providerBlockTMDb, attemptFound, "")
}

// A person edits the .nfo file after the walk read it, and the identity fact's
// rescan is the first to read the new set.
func setBeside(t *testing.T, work *enricher) {
	writeFile(t, filepath.Join(work.root, besideFolder, movieNFOName),
		`<movie><title>Winter Harbour</title><set tmdbcolid="77"><name>The Harbour Films</name></set></movie>`)
	identityBeside(t, work)
}

// Two entries of one person merge, and a credit still names the one that goes.
func mergeBeside(t *testing.T, work *enricher) {
	for slug, ids := range map[string]string{"oren-tally": "{tmdb: 9031}", otherSlug: "{imdb: nm9000031, tmdb: 9031}"} {
		seedWalkedEntry(t, work.catalog, work.root, slug, "name: Oren Tally\nids: "+ids+"\n")
	}
	if _, err := work.catalog.UpsertCredits(t.Context(), []creditRow{{Library: contributorLibrary, Item: "movie:tmdb:4242",
		Contributor: contributorDirectory(otherSlug), Name: "Oren Tally"}}); err != nil {
		t.Fatal(err)
	}
	if err := work.mergeContributors(t.Context()); err != nil {
		t.Fatal(err)
	}
}

// The rows one fact leaves are the rows the catalog holds after the sweep.
func TestTheSweepLeavesWhatAFactWroteBesideTheWalk(t *testing.T) {
	cases := []struct {
		name string
		nfo  string
		act  func(*testing.T, *enricher)
		rows string
		// The people are in no title folder, so a rescan does not sweep them.
		people bool
	}{
		{name: "credits", nfo: besideNFO, act: nfoFactBeside(factCredits), rows: `SELECT item || name FROM credits WHERE library = ?`},
		{name: "people of the credits", nfo: besideNFO, act: nfoFactBeside(factCredits), people: true,
			rows: `SELECT path FROM contributors WHERE library = ? AND path != '.contributors/ir/iris-kell'`},
		{name: "genres", nfo: besideNFO, act: nfoFactBeside(factOverview), rows: `SELECT item || genre FROM genres WHERE library = ?`},
		{name: "trailers", nfo: besideNFO, act: trailerBeside, rows: `SELECT item || key FROM trailers WHERE library = ?`},
		{name: "link of a poster", nfo: besideNFO, act: posterBeside,
			rows: `SELECT path || item FROM file_items WHERE library = ? AND path LIKE '%poster.jpg'`},
		{name: "ids of a person", act: personIDsBeside, people: true, rows: `SELECT path || id FROM contributor_ids WHERE library = ?`},
		{name: "aliases of a person", act: personIDsBeside, people: true, rows: `SELECT path || id FROM contributor_aliases WHERE library = ?`},
		{name: "record of a merge", act: mergeBeside, people: true, rows: `SELECT path FROM contributor_merges WHERE library = ?`},
		{name: "set of a new id", act: setBeside, rows: `SELECT id FROM sets WHERE library = ?`},
		{name: "title of a new id", act: identityBeside, rows: `SELECT id FROM movies WHERE library = ?`},
		{name: "aliases of a new id", act: identityBeside, rows: `SELECT alias || item FROM aliases WHERE library = ?`},
		{name: "links of a new id", act: identityBeside, rows: `SELECT path || item FROM file_items WHERE library = ?`},
	}
	for _, test := range cases {
		for _, scoped := range []bool{false, true} {
			if scoped && test.people {
				continue
			}
			name := test.name + ", a walk"
			if scoped {
				name = test.name + ", a rescan"
			}
			t.Run(name, func(t *testing.T) {
				synctest.Test(t, func(t *testing.T) {
					work, catalog, epoch := walkedLibrary(t, test.nfo)
					test.act(t, work)
					written := catalogLines(t, catalog, test.rows)
					if len(written) == 0 {
						t.Fatal("the fact wrote no row")
					}

					var err error
					if scoped {
						_, err = pruneScope(t.Context(), catalog, contributorLibrary, besideFolder, epoch)
					} else {
						_, err = pruneLibrary(t.Context(), catalog, contributorLibrary, epoch)
					}
					if err != nil {
						t.Fatal(err)
					}

					if held := catalogLines(t, catalog, test.rows); !slices.Equal(held, written) {
						t.Errorf("rows = %v, want the %v the fact wrote", held, written)
					}
				})
			})
		}
	}
}

// A fact that writes the title's body writes its genres, with none left over
// from a longer list.
func TestAnNFOFactWritesTheGenresOfItsTitle(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		work, catalog, _ := walkedLibrary(t, `<movie><title>Winter Harbour</title><genre>Horror</genre><genre>Mystery</genre>`+
			`<uniqueid type="tmdb" default="true">4242</uniqueid></movie>`)
		folder := filepath.Join(work.root, besideFolder)
		writeFile(t, filepath.Join(folder, movieNFOName), `<movie><title>Winter Harbour</title><genre>Drama</genre>`+
			`<uniqueid type="tmdb" default="true">4242</uniqueid></movie>`)

		work.writeRows(factOverview, folder, true)

		genres := catalogLines(t, catalog, `SELECT rank || genre FROM genres WHERE library = ?`)
		if !slices.Equal(genres, []string{"0Drama"}) {
			t.Errorf("genres = %v, want the one of the .nfo file", genres)
		}
	})
}

// An attempt from before the walk protects nothing, so the credits that the
// title lost since then still leave.
func TestTheSweepTakesTheCreditsOfAnOlderAttempt(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		_, catalog, epoch := walkedLibrary(t, besideNFO)
		seed := &walkResult{
			credits: []creditRow{{Library: contributorLibrary, Item: "movie:tmdb:4242", Billing: 3, Name: "Tod Harker"}},
			attempts: []attemptRow{{Library: contributorLibrary, Item: "movie:tmdb:4242", Fact: factCredits,
				At: walkStart(epoch) - 1, Result: attemptFound}},
		}
		if err := upsertWalk(t.Context(), catalog, seed); err != nil {
			t.Fatal(err)
		}

		if _, err := pruneLibrary(t.Context(), catalog, contributorLibrary, epoch); err != nil {
			t.Fatal(err)
		}

		if credits := catalogLines(t, catalog, `SELECT name FROM credits WHERE library = ?`); len(credits) != 0 {
			t.Errorf("credits = %v, want none", credits)
		}
	})
}

// A rescan of one folder marks its themes with a later epoch than the walk
// that runs beside it, and the walk's sweep leaves them alone.
func TestTheSweepLeavesAThemeThatALaterRescanMarked(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		_, catalog, epoch := walkedLibrary(t, besideNFO)
		rescan := &walkResult{themes: []themeRow{{Library: contributorLibrary, Item: "movie:tmdb:4242",
			Theme: themeChristmas, Kind: "movie", Name: "Christmas", Season: true, Score: 4}}}
		if err := flushWalk(t.Context(), catalog, rescan, time.Now().UnixNano()); err != nil {
			t.Fatal(err)
		}

		if _, err := pruneLibrary(t.Context(), catalog, contributorLibrary, epoch); err != nil {
			t.Fatal(err)
		}

		if themes := catalogLines(t, catalog, `SELECT theme FROM themes WHERE library = ?`); len(themes) != 1 {
			t.Errorf("themes = %v, want the one the rescan marked", themes)
		}
	})
}
