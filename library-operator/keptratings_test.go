package main

// The score a rating fact keeps in its ledger, and what the walk does with it
// after another program writes the .nfo file without the rating.

import (
	"maps"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"testing/synctest"
	"time"
)

// ratedMovieNFO is a file another program wrote: it holds a plot and an IMDb
// rating, and it has no element for Metacritic.
const ratedMovieNFO = `<movie><title>Winter Harbour</title><year>2011</year>` +
	`<uniqueid type="tmdb" default="true">4242</uniqueid><plot>A ferry pilot winters over.</plot>` +
	`<ratings><rating name="imdb" max="10"><value>7.1</value></rating></ratings></movie>`

// readRatedMovie reads the movie's folder with one rating ledger in it.
func readRatedMovie(t *testing.T, fact, result string, entry likenItem) *walkResult {
	t.Helper()
	root := t.TempDir()
	folder := filepath.Join(root, lostFolder)
	at := time.Now().Add(-time.Hour).UTC()
	entry.Path, entry.Wrote, entry.Written = likenSelfPath, "the hash of an earlier group", at
	writeFile(t, filepath.Join(folder, "Winter Harbour (2011).mkv"), "a film")
	writeFile(t, filepath.Join(folder, movieNFOName), ratedMovieNFO)
	writeFactLedger(t, folder, fact, likenLedger{
		Items:    []likenItem{entry},
		Attempts: []likenAttempt{{Path: likenSelfPath, At: at, Result: result}},
	})
	return readFolder(folderScan{root: root, library: lostLibrary, kind: libraryKindMovies}, folder)
}

func TestTheWalkTakesARatingTheNFOFileLostFromTheLedger(t *testing.T) {
	cases := []struct {
		name     string
		fact     string
		result   string
		entry    likenItem
		ratings  map[string]float64
		attempts []string
	}{
		{name: "a score the file lost", fact: factRatingMetacritic, result: attemptFound,
			entry:    likenItem{Rating: &titleRating{Value: 74}, ID: providerIDs{"tmdb": "4242"}},
			ratings:  map[string]float64{"imdb": 7.1, "metacritic": 74},
			attempts: []string{factRatingMetacritic}},
		{name: "a score the file holds differently", fact: factRatingIMDb, result: attemptFight,
			entry:    likenItem{Rating: &titleRating{Value: 6.4}, ID: providerIDs{"tmdb": "4242"}},
			ratings:  map[string]float64{"imdb": 7.1},
			attempts: []string{factRatingIMDb}},
		{name: "a score of another title", fact: factRatingMetacritic, result: attemptFound,
			entry:   likenItem{Rating: &titleRating{Value: 74}, ID: providerIDs{"tmdb": "5353"}},
			ratings: map[string]float64{"imdb": 7.1}},
		// An entry from before the ledgers kept a score.
		{name: "a lost rating with no score", fact: factRatingMetacritic, result: attemptFound,
			ratings: map[string]float64{"imdb": 7.1}},
		{name: "a lost rating that reads as a fight", fact: factRatingMetacritic, result: attemptFight,
			ratings: map[string]float64{"imdb": 7.1}},
		{name: "a rating the file holds and the ledger has no score of", fact: factRatingIMDb, result: attemptFound,
			ratings: map[string]float64{"imdb": 7.1}, attempts: []string{factRatingIMDb}},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			result := readRatedMovie(t, c.fact, c.result, c.entry)

			if got := result.movies[0].Body.Ratings; !maps.Equal(got, c.ratings) {
				t.Errorf("ratings = %v, want %v", got, c.ratings)
			}
			if got := liftedFacts(result, lostTMDbID); !slices.Equal(got, c.attempts) {
				t.Errorf("the attempts that count = %v, want %v", got, c.attempts)
			}
		})
	}
}

// The whole round: the fact writes the rating, Radarr writes the file again
// without it, and the title still has it with nothing left to ask.
func TestARatingOutlivesARewriteOfTheNFOFile(t *testing.T) {
	catalog, _ := newSQLiteCatalog(t)
	root := t.TempDir()
	nfoPath := seedNFOGap(t, catalog, root, lostFolder, lostTMDbID)
	writeFile(t, filepath.Join(root, lostFolder, "Winter Harbour (2011).mkv"), "a film")
	work, _ := testEnricher(t, libraryKindMovies, root, catalog)
	answers := map[string]factAnswer{factRatingMetacritic: {Rating: &titleRating{Value: 74}}}
	line := lineOf(&fakeAnswerer{name: "omdb", facts: nfoFacts, answers: answers})
	if err := work.nfoGap(t.Context(), factRatingMetacritic, line); err != nil {
		t.Fatal(err)
	}
	writeFile(t, nfoPath, ratedMovieNFO)

	if _, _, _, err := rescanFolder(t.Context(), catalog, work.folderScan(), filepath.Join(root, lostFolder)); err != nil {
		t.Fatal(err)
	}

	got := catalogLines(t, catalog, `SELECT 'metacritic ' || json_extract(body, '$.ratings.metacritic') FROM movies WHERE library = ?`)
	if !slices.Equal(got, []string{"metacritic 74"}) {
		t.Errorf("the catalog's rating = %v, want metacritic 74", got)
	}
	gap, err := work.gaps(t.Context(), factRatingMetacritic, time.Now().UTC())
	if err != nil {
		t.Fatal(err)
	}
	if len(gap) != 0 {
		t.Errorf("the Metacritic gap = %v, want it closed", gap)
	}
}

// Sonarr writes an episode's file again without the IMDb rating. The score
// stays in the catalog, and the next answer goes back into the file.
func TestAnEpisodeRatingOutlivesARewriteOfItsNFOFile(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		work, catalog, _, root := imdbEnricher(t, libraryKindSeries)
		nfoPath, id := seedIMDbEpisode(t, catalog, root, "tt9000003")
		writeFile(t, filepath.Join(root, "Harbour Watch (2019)", seriesNFOName),
			`<tvshow><title>Harbour Watch</title><year>2019</year><uniqueid type="imdb">tt9000003</uniqueid></tvshow>`)
		unrated := readFileString(t, nfoPath)
		runIMDbRating(t, work)
		rated := readFileString(t, nfoPath)
		writeFile(t, nfoPath, unrated)

		result := readFolder(work.folderScan(), filepath.Join(root, "Harbour Watch (2019)"))
		again, written := work.fillEpisodeRating(t.Context(), id)

		if len(result.episodes) != 1 || result.episodes[0].Body.Ratings[imdbRatingName] == 0 {
			t.Errorf("episodes = %+v, want one with the rating the ledger keeps", result.episodes)
		}
		if again != attemptFound || !written {
			t.Errorf("the next fill = %q, written %v, want the rating written again", again, written)
		}
		if got := readFileString(t, nfoPath); got != rated || !strings.Contains(got, `name="imdb"`) {
			t.Errorf("the .nfo file =\n%s\nwant\n%s", got, rated)
		}
	})
}
