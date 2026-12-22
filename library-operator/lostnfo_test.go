package main

// What the walk does with the attempts of a title whose .nfo file lost what
// the facts wrote in it. Radarr deletes movie.nfo when it upgrades a movie's
// video, and the probe then writes a file that holds the title and the
// streams alone.

import (
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"
)

const (
	lostLibrary = "house/movies"
	lostFolder  = "Winter Harbour (2011)"
	lostPathID  = "movie:path:winter-harbour-2011"
	lostTMDbID  = "movie:tmdb:4242"
	wholeNFO    = `<movie><title>Winter Harbour</title><year>2011</year>` +
		`<uniqueid type="tmdb" default="true">4242</uniqueid><uniqueid type="imdb">tt0004242</uniqueid>` +
		`<plot>A ferry pilot winters over.</plot><mpaa>PG</mpaa>` +
		`<ratings><rating name="imdb" max="10"><value>7.1</value></rating></ratings></movie>`
	strippedNFO = `<movie><title>Winter Harbour</title><fileinfo><streamdetails>` +
		`<video><codec>h264</codec></video></streamdetails></fileinfo></movie>`
)

// seedAnsweredTitle writes a movie whose identity, overview, certification,
// and IMDb rating each hold an answer in wholeNFO, and whose Rotten Tomatoes
// rating no provider held. The overview attempt is a fight: another writer
// changed the plot after the fact wrote it.
func seedAnsweredTitle(t *testing.T, nfo string) folderScan {
	t.Helper()
	root := t.TempDir()
	folder := filepath.Join(root, lostFolder)
	at := time.Now().Add(-time.Hour).UTC()
	writeFile(t, filepath.Join(folder, "Winter Harbour (2011).mkv"), "a film")
	writeFile(t, filepath.Join(folder, movieNFOName), nfo)
	writeFactLedger(t, folder, factIdentity, likenLedger{
		Items:    []likenItem{{Path: likenSelfPath, ID: providerIDs{"tmdb": "4242", "imdb": "tt0004242"}, Written: at}},
		Attempts: []likenAttempt{{Path: likenSelfPath, At: at, Result: attemptFound}},
	})
	for fact, result := range map[string]string{
		factOverview: attemptFight, factCertification: attemptFound, factRatingIMDb: attemptFound,
	} {
		entry := likenItem{Path: likenSelfPath, Wrote: "the hash of an earlier group", Written: at}
		if _, rates := ratingSites[fact]; rates {
			entry.Rating = &titleRating{Value: 7.1}
		}
		writeFactLedger(t, folder, fact, likenLedger{
			Items:    []likenItem{entry},
			Attempts: []likenAttempt{{Path: likenSelfPath, At: at, Result: result}},
		})
	}
	writeFactLedger(t, folder, factRatingRottenTomatoes, likenLedger{
		Attempts: []likenAttempt{{Path: likenSelfPath, At: at, Result: attemptNothing}},
	})
	return folderScan{root: root, library: lostLibrary, kind: libraryKindMovies}
}

func TestAnAttemptStopsCountingWhenTheNFOFileLostItsAnswer(t *testing.T) {
	all := []string{factCertification, factIdentity, factOverview, factRatingIMDb, factRatingRottenTomatoes}
	cases := []struct {
		name string
		nfo  string
		item string
		want []string
	}{
		{name: "a file that holds every answer", nfo: wholeNFO, item: lostTMDbID, want: all},
		{name: "a file that holds none", nfo: strippedNFO, item: lostPathID,
			want: []string{factRatingRottenTomatoes}},
		{name: "a file that holds the ids alone", item: lostTMDbID,
			nfo:  `<movie><title>Winter Harbour</title><uniqueid type="tmdb">4242</uniqueid></movie>`,
			want: []string{factIdentity, factRatingRottenTomatoes}},
		// A program that rewrites the file on a schedule drops the same rating
		// every time. The ledger keeps the score, so the fact stays closed.
		{name: "a file that lost one rating", item: lostTMDbID,
			nfo:  strings.Replace(wholeNFO, `<rating name="imdb" max="10"><value>7.1</value></rating>`, "", 1),
			want: all},
		{name: "a file that lost its ids alone", item: lostPathID,
			nfo: strings.NewReplacer(`<uniqueid type="tmdb" default="true">4242</uniqueid>`, "",
				`<uniqueid type="imdb">tt0004242</uniqueid>`, "").Replace(wholeNFO), want: all},
		{name: "a file that holds a tagline and no other fact", item: lostTMDbID,
			nfo: `<movie><title>Winter Harbour</title><uniqueid type="tmdb">4242</uniqueid>` +
				`<tagline>The ice decides.</tagline></movie>`, want: all},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			scan := seedAnsweredTitle(t, c.nfo)

			result := readFolder(scan, filepath.Join(scan.root, lostFolder))

			if got := liftedFacts(result, c.item); !slices.Equal(got, c.want) {
				t.Errorf("the attempts that count = %v, want %v", got, c.want)
			}
			if got, want := result.reopened.missingTotal(), len(all)-len(c.want); got != want {
				t.Errorf("the walk counted %d missing outputs, want %d", got, want)
			}
		})
	}
}

// One Job repairs the title: the identity fact puts the ledger's ids back with
// no search, because the file it reads holds no year, and that opens the gap
// of each nfo fact.
func TestOneJobRepairsATitleThatLostItsNFOFile(t *testing.T) {
	scan := seedAnsweredTitle(t, strippedNFO)
	catalog, _ := newSQLiteCatalog(t)
	if _, _, _, err := rescanFolder(t.Context(), catalog, scan, filepath.Join(scan.root, lostFolder)); err != nil {
		t.Fatal(err)
	}
	work, _ := testEnricher(t, libraryKindMovies, scan.root, catalog)
	client, _ := newFakeTMDb(t, map[string]string{})
	if err := work.identityGap(t.Context(), client); err != nil {
		t.Fatal(err)
	}
	fake := &fakeAnswerer{name: "tmdb", facts: nfoFacts, answers: harbourAnswers()}
	for _, fact := range []string{factOverview, factCertification, factRatingIMDb} {
		if err := work.nfoGap(t.Context(), fact, lineOf(fake)); err != nil {
			t.Fatal(err)
		}
	}

	nfo := readFileString(t, filepath.Join(scan.root, lostFolder, movieNFOName))

	for _, want := range []string{`<uniqueid type="tmdb" default="true">4242</uniqueid>`,
		`<uniqueid type="imdb">tt0004242</uniqueid>`, "<premiered>2011-05-06</premiered>",
		"<mpaa>PG-13</mpaa>", `<rating name="imdb"`} {
		if !strings.Contains(nfo, want) {
			t.Errorf("the .nfo file lacks %s after the Job:\n%s", want, nfo)
		}
	}
}

// A person rejects a wrong match by deleting its ids, and the ledger must not
// put them back.
func TestIDsAPersonDeletedStayDeleted(t *testing.T) {
	scan := seedAnsweredTitle(t, `<movie><title>Winter Harbour</title><plot>A ferry pilot winters over.</plot></movie>`)
	catalog, _ := newSQLiteCatalog(t)
	work, _ := testEnricher(t, libraryKindMovies, scan.root, catalog)

	if work.restoreLostIDs(identityItem{id: lostPathID, path: lostFolder, title: "Winter Harbour"}) {
		t.Errorf("the ledger put the ids back:\n%s", readFileString(t, filepath.Join(scan.root, lostFolder, movieNFOName)))
	}
}
