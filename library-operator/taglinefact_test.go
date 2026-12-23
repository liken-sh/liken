package main

// What the tagline fact does with a file another program wrote: it fills an
// empty element, leaves every other byte, and asks no more often than its
// attempt allows.

import (
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"testing/synctest"
	"time"
)

// radarrNFO is a file Radarr wrote: it has a plot and a genre, and its tagline
// is always empty.
const radarrNFO = "<movie>\n  <title>Winter Harbour</title>\n  <plot>A ferry pilot winters over.</plot>\n" +
	"  <tagline />\n  <uniqueid type=\"tmdb\" default=\"true\">4242</uniqueid>\n  <genre>Western</genre>\n" +
	"  <year>2011</year>\n</movie>\n"

// withTagline is radarrNFO with another element where the empty one is.
func withTagline(element string) string {
	return strings.Replace(radarrNFO, "<tagline />", element, 1)
}

const (
	filledTagline = "<tagline>The ice remembers.</tagline>"
	theirTagline  = "<tagline>A line a person wrote.</tagline>"
)

// taglineRig is one film on a volume, its catalog, and TMDb behind the client
// the container uses.
type taglineRig struct {
	catalog *Catalog
	work    *enricher
	line    *answerLine
	tmdb    *fakeTMDb
	folder  string
}

var tmdbHarbour = tmdbKey("/3/movie/4242", "", "")

func newTaglineRig(t *testing.T, nfo string) taglineRig {
	t.Helper()
	root := t.TempDir()
	rig := taglineRig{folder: filepath.Join(root, lostFolder)}
	rig.catalog, _ = newSQLiteCatalog(t)
	rig.work, _ = testEnricher(t, libraryKindMovies, root, rig.catalog)
	client, tmdb := newFakeTMDb(t, map[string]string{tmdbHarbour: tmdbMovieDetails})
	rig.line, rig.tmdb = lineOf(tmdbAnswerer{client: client}), tmdb
	writeFile(t, filepath.Join(rig.folder, "Winter Harbour (2011).mkv"), "a film")
	rig.write(t, nfo)
	rig.walk(t)
	return rig
}

func (r taglineRig) nfoPath() string { return filepath.Join(r.folder, movieNFOName) }

// write is another program's write, a minute later, so that the walk after it
// is later than the fact.
func (r taglineRig) write(t *testing.T, nfo string) {
	t.Helper()
	time.Sleep(time.Minute)
	writeFile(t, r.nfoPath(), nfo)
}

func (r taglineRig) walk(t *testing.T) {
	t.Helper()
	if _, _, _, err := rescanFolder(t.Context(), r.catalog, r.work.folderScan(), r.folder); err != nil {
		t.Fatal(err)
	}
}

// run is one run of a fact over its own gap.
func (r taglineRig) run(t *testing.T, fact string) {
	t.Helper()
	if err := r.work.nfoGap(t.Context(), fact, r.line); err != nil {
		t.Fatal(err)
	}
}

// refresh asks for a fact again, as spec.refresh does.
func (r taglineRig) refresh(t *testing.T, fact string) {
	t.Helper()
	time.Sleep(time.Minute)
	r.work.refresh.Refresh = map[string]time.Time{fact: time.Now()}
	r.run(t, fact)
}

func (r taglineRig) asked() int { return r.tmdb.served[tmdbHarbour] }

// shown is the tagline the screens read.
func (r taglineRig) shown(t *testing.T) string {
	t.Helper()
	return strings.Join(catalogLines(t, r.catalog, `SELECT tagline FROM movies WHERE library = ?`), "\n")
}

func (r taglineRig) fights(t *testing.T) int {
	t.Helper()
	fights, err := r.catalog.fightCount(t.Context(), r.work.library)
	if err != nil {
		t.Fatal(err)
	}
	return fights
}

func (r taglineRig) result(t *testing.T) string {
	t.Helper()
	ledger, err := readLikenLedger(r.folder, factTagline)
	if err != nil {
		t.Fatal(err)
	}
	return ledger.attemptAt(likenSelfPath).Result
}

func TestAnEmptyTaglineIsFilledAndEveryOtherByteStays(t *testing.T) {
	cases := []struct {
		name string
		nfo  string
		want string
	}{
		{name: "the element Radarr writes", nfo: radarrNFO, want: withTagline(filledTagline)},
		{name: "an element with an end tag", nfo: withTagline("<tagline></tagline>"), want: withTagline(filledTagline)},
		{name: "an element of spaces", nfo: withTagline("<tagline>\n  </tagline>"), want: withTagline(filledTagline)},
		{name: "no element", nfo: strings.Replace(radarrNFO, "  <tagline />\n", "", 1),
			want: strings.NewReplacer("  <tagline />\n", "", "</movie>", "  "+filledTagline+"\n</movie>").Replace(radarrNFO)},
	}
	for _, test := range cases {
		t.Run(test.name, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				rig := newTaglineRig(t, test.nfo)

				rig.run(t, factOverview)
				rig.run(t, factTagline)

				if got := readFileString(t, rig.nfoPath()); got != test.want {
					t.Errorf("the .nfo file =\n%s\nwant\n%s", got, test.want)
				}
				if rig.asked() != 1 || rig.shown(t) != "The ice remembers." || rig.fights(t) != 0 {
					t.Errorf("TMDb was asked %d times, the catalog has %q, and there are %d fights, want one ask, the tagline, and none",
						rig.asked(), rig.shown(t), rig.fights(t))
				}
			})
		})
	}
}

// An upgrade reads the gap before the walk writes the rows again, so a title
// whose file has a tagline is in it. The title costs no ask and gets no record.
func TestATaglineThatIsThereIsLeft(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		nfo := withTagline(theirTagline)
		rig := newTaglineRig(t, nfo)
		if _, err := rig.catalog.apply(t.Context(), []statement{{sql: `UPDATE movies SET nfo_facts = ',overview,'`}}); err != nil {
			t.Fatal(err)
		}

		rig.run(t, factTagline)

		if got := readFileString(t, rig.nfoPath()); got != nfo || rig.asked() != 0 {
			t.Errorf("TMDb was asked %d times and the .nfo file =\n%s\nwant no ask and the file as it was", rig.asked(), got)
		}
		if _, err := os.Stat(filepath.Join(rig.folder, likenDirectory)); !os.IsNotExist(err) {
			t.Errorf("the folder has a %s directory, want none: %v", likenDirectory, err)
		}
		gap, err := rig.work.gaps(t.Context(), factTagline, time.Now())
		if err != nil || len(gap) != 0 {
			t.Errorf("gap = %v with %v, want it closed", gap, err)
		}
	})
}

// A film with no tagline at TMDb is asked about once in 30 days, and one that
// TMDb deleted is too. A failure is asked about again the next day.
func TestHowOftenAFilmWithNoTaglineIsAskedAbout(t *testing.T) {
	cases := []struct {
		name   string
		answer string
		status int
		result string
		asked  int
	}{
		{name: "no tagline", answer: `{"tagline":""}`, result: attemptNothing, asked: 2},
		{name: "a deleted film", status: http.StatusNotFound, result: attemptNothing, asked: 2},
		{name: "a failure", status: http.StatusBadGateway, result: attemptError, asked: 31},
	}
	for _, test := range cases {
		t.Run(test.name, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				rig := newTaglineRig(t, radarrNFO)
				rig.tmdb.answers[tmdbHarbour] = test.answer
				if test.status != 0 {
					rig.tmdb.statuses[tmdbHarbour] = test.status
				}

				for range 31 {
					rig.walk(t)
					rig.run(t, factTagline)
					time.Sleep(24*time.Hour + time.Minute)
				}

				if rig.asked() != test.asked || rig.result(t) != test.result {
					t.Errorf("asked %d times in 31 days with the result %q, want %d and %q",
						rig.asked(), rig.result(t), test.asked, test.result)
				}
				if got := readFileString(t, rig.nfoPath()); got != radarrNFO {
					t.Errorf("the .nfo file changed:\n%s", got)
				}
			})
		})
	}
}

func TestAFilmWithNoTMDbIDCostsNoRequest(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		rig := newTaglineRig(t, strings.Replace(radarrNFO, `type="tmdb" default="true">4242`, `type="imdb">tt0004242`, 1))

		rig.run(t, factTagline)

		if len(rig.tmdb.served) != 0 || rig.result(t) != attemptNothing {
			t.Errorf("requests = %v with the result %q, want none and a miss", rig.tmdb.served, rig.result(t))
		}
	})
}

// A file that is empty, or that can't be edited, is asked about when it can
// take a tagline.
func TestAFileThatTakesNoTaglineCostsNoRequest(t *testing.T) {
	for name, nfo := range map[string]string{
		"an empty file":           "",
		"a file cut short":        "<movie><title>Winter Harbour</title><plot>A fer",
		"an element with no end":  "<movie><title>Winter Harbour</title><tagline>One",
		"a root with no end tag":  "<movie><title>Winter Harbour</title>",
		"an element left open in": "<movie><title>Winter Harbour</title><tagline>One<plot>Two</plot></movie>",
	} {
		t.Run(name, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				rig := newTaglineRig(t, radarrNFO)
				rig.write(t, nfo)

				rig.run(t, factTagline)

				if got := readFileString(t, rig.nfoPath()); got != nfo || rig.asked() != 0 || rig.result(t) != attemptError {
					t.Errorf("asked %d times with the result %q and the file %q, want no ask, an error, and the file as it was",
						rig.asked(), rig.result(t), got)
				}
			})
		})
	}
}

// A volume that takes no write would cost a request for each film on every
// walk, because no attempt stays on it.
func TestAFolderThatRefusesTheLedgerCostsNoRequest(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		rig := newTaglineRig(t, radarrNFO)
		seal(t, rig.folder)

		rig.run(t, factTagline)

		gap, err := rig.work.gaps(t.Context(), factTagline, time.Now())
		if err != nil || len(gap) != 0 || rig.asked() != 0 {
			t.Errorf("asked %d times and the gap = %v with %v, want no ask and no gap until the next walk", rig.asked(), gap, err)
		}
	})
}

func TestOnlyASourceWithTaglinesRunsTheFact(t *testing.T) {
	cases := []struct {
		name     string
		provider *MetadataProvider
		want     bool
	}{
		{name: "TMDb", provider: readyProvider("tmdb", "house"), want: true},
		{name: "TMDb narrowed to the overview", provider: readyProvider("tmdb", "house", factOverview)},
		{name: "OMDb", provider: providerOfBlock("omdb", providerBlockOMDb)},
	}
	for _, test := range cases {
		t.Run(test.name, func(t *testing.T) {
			job := testEnrichJob(studioMovies(), "", test.provider)

			facts := commaNames(containerEnvironment(*jobContainer(job, nfoContainerName))[libraryFactsVariable])

			if got := strings.Contains(strings.Join(facts, " ")+" ", factTagline+" "); got != test.want {
				t.Errorf("facts = %v, want the tagline %v", facts, test.want)
			}
		})
	}
}
