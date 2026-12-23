package main

// What these tests read: the keywords fact asks each source, writes the union
// as tags beside the tags of other writers, and says in its ledger where each
// one came from.

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"os"
	"path/filepath"
	"reflect"
	"slices"
	"strings"
	"testing"
	"testing/synctest"
	"time"

	"github.com/liken-sh/liken/kubernetes/apiservertest"
)

// A source that answers what a test states.
type scriptedKeywords struct {
	block string
	names []string
	err   error
}

func (s scriptedKeywords) providerBlock() string { return s.block }

func (s scriptedKeywords) keywords(context.Context, titleRef) ([]string, error) {
	return s.names, s.err
}

var errSourceDown = errors.New("the source is down")

func tmdbGives(names ...string) scriptedKeywords {
	return scriptedKeywords{block: providerBlockTMDb, names: names}
}

func wikidataGives(names ...string) scriptedKeywords {
	return scriptedKeywords{block: providerBlockWikidata, names: names}
}

// An enricher over one film whose .nfo file a person has tagged, and the path
// of that file.
func keywordEnricher(t *testing.T, sources ...keywordAnswerer) (*enricher, *Catalog, string) {
	t.Helper()
	catalog, _ := newSQLiteCatalog(t)
	root := t.TempDir()
	nfoPath := seedIMDbMovie(t, catalog, root, "tt9000001", "  <tag>Favorite</tag>\n", "")
	work, _ := testEnricher(t, libraryKindMovies, root, catalog)
	work.keywordSources = sources
	return work, catalog, nfoPath
}

func runKeywords(t *testing.T, work *enricher) {
	t.Helper()
	if err := work.keywordsFact(t.Context()); err != nil {
		t.Fatal(err)
	}
}

func tagsIn(t *testing.T, nfoPath string) []string {
	t.Helper()
	tags, err := nfoTags([]byte(readFileString(t, nfoPath)))
	if err != nil {
		t.Fatal(err)
	}
	return tags
}

func TestTheKeywordsAreTheUnionOfTheSources(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		work, catalog, nfoPath := keywordEnricher(t,
			tmdbGives("Neo-Noir", "favorite", "harbor"), wikidataGives("christmas film", "neo-noir"))
		work.subgenres.list = []CatalogSubgenre{{Theme: "neo-noir", Name: "Neo-noir", Keywords: []string{"neo-noir"}}}

		runKeywords(t, work)

		if got, want := tagsIn(t, nfoPath), []string{"Favorite", "Neo-Noir", "harbor", "christmas film"}; !slices.Equal(got, want) {
			t.Errorf("tags = %v, want %v", got, want)
		}
		ledger, err := readLikenLedger(filepath.Dir(nfoPath), factKeywords)
		if err != nil {
			t.Fatal(err)
		}
		want := []keywordEntry{
			{Name: "Neo-Noir", Provider: providerNames{providerBlockTMDb, providerBlockWikidata}},
			{Name: "favorite", Provider: providerNames{providerBlockTMDb}, Existing: true},
			{Name: "harbor", Provider: providerNames{providerBlockTMDb}},
			{Name: "christmas film", Provider: providerNames{providerBlockWikidata}},
		}
		if !reflect.DeepEqual(ledger.Keywords, want) {
			t.Errorf("ledger = %+v, want %+v", ledger.Keywords, want)
		}
		if len(ledger.Attempts) != 1 || ledger.Attempts[0].Result != attemptFound {
			t.Errorf("attempts = %+v, want one found", ledger.Attempts)
		}
		wantRows := `movie:imdb:tt9000001|christmas|movies|4|[["class",4,"christmas film"]]` + "\n" +
			`movie:imdb:tt9000001|neo-noir|movies|4|[["class",4,"Neo-Noir"]]`
		if got := themeLines(t, catalog, "house/movies"); got != wantRows {
			t.Errorf("themes =\n%s\nwant\n%s", got, wantRows)
		}
	})
}

// Each case is one title's ledger and tags before an ask, the answers, and
// what the merge does.
func TestTheMergeOfAnAnswerWithWhatTheFileHolds(t *testing.T) {
	tmdb, wikidata := providerNames{providerBlockTMDb}, providerNames{providerBlockWikidata}
	cases := []struct {
		name    string
		held    []keywordEntry
		tags    []string
		answers []keywordAnswer
		want    keywordMerge
	}{
		{
			name: "a tag of ours that no source gives any more goes",
			held: []keywordEntry{{Name: "heist", Provider: tmdb}, {Name: "harbor", Provider: tmdb}},
			tags: []string{"heist", "harbor"}, answers: []keywordAnswer{{block: providerBlockTMDb, names: []string{"harbor"}}},
			want: keywordMerge{entries: []keywordEntry{{Name: "harbor", Provider: tmdb}}, drop: []string{"heist"}},
		},
		{
			name: "a tag another writer put there stays",
			held: []keywordEntry{{Name: "heist", Provider: tmdb, Existing: true}},
			tags: []string{"heist"}, answers: []keywordAnswer{{block: providerBlockTMDb}},
			want: keywordMerge{},
		},
		{
			name: "a source that did not answer keeps its own",
			held: []keywordEntry{{Name: "heist film", Provider: wikidata}, {Name: "harbor", Provider: tmdb}},
			tags: []string{"heist film", "harbor"},
			answers: []keywordAnswer{{block: providerBlockTMDb, names: []string{"harbor"}},
				{block: providerBlockWikidata, err: errSourceDown}},
			want: keywordMerge{entries: []keywordEntry{{Name: "harbor", Provider: tmdb}, {Name: "heist film", Provider: wikidata}}},
		},
		{
			name: "a tag a person took out stays out",
			held: []keywordEntry{{Name: "heist", Provider: tmdb}, {Name: "harbor", Provider: tmdb}},
			tags: []string{"harbor"}, answers: []keywordAnswer{{block: providerBlockTMDb, names: []string{"heist", "harbor"}}},
			want: keywordMerge{entries: []keywordEntry{{Name: "heist", Provider: tmdb, Removed: true}, {Name: "harbor", Provider: tmdb}}},
		},
		{
			name: "a file another program wrote again gets its tags back",
			held: []keywordEntry{{Name: "heist", Provider: tmdb}, {Name: "harbor", Provider: tmdb}},
			tags: []string{"Favorite"}, answers: []keywordAnswer{{block: providerBlockTMDb, names: []string{"heist", "harbor"}}},
			want: keywordMerge{entries: []keywordEntry{{Name: "heist", Provider: tmdb}, {Name: "harbor", Provider: tmdb}},
				add: []string{"heist", "harbor"}},
		},
		{
			name: "a media server that writes TMDb's keywords itself drops the class, and it comes back",
			held: []keywordEntry{{Name: "christmas", Provider: tmdb}, {Name: "christmas film", Provider: wikidata}},
			tags: []string{"christmas"}, answers: []keywordAnswer{{block: providerBlockTMDb, names: []string{"christmas"}},
				{block: providerBlockWikidata, names: []string{"christmas film"}}},
			want: keywordMerge{entries: []keywordEntry{{Name: "christmas", Provider: tmdb}, {Name: "christmas film", Provider: wikidata}},
				add: []string{"christmas film"}},
		},
		{
			name: "a tag from before the fact ran does not show that a person edited the file",
			held: []keywordEntry{{Name: "christmas", Provider: tmdb, Existing: true}, {Name: "heist", Provider: tmdb}},
			tags: []string{"christmas"}, answers: []keywordAnswer{{block: providerBlockTMDb, names: []string{"christmas", "heist"}}},
			want: keywordMerge{entries: []keywordEntry{{Name: "christmas", Provider: tmdb, Existing: true}, {Name: "heist", Provider: tmdb}},
				add: []string{"heist"}},
		},
		{
			name: "a tag a person put back is theirs",
			held: []keywordEntry{{Name: "heist", Provider: tmdb, Removed: true}, {Name: "harbor", Provider: tmdb}},
			tags: []string{"harbor", "heist"}, answers: []keywordAnswer{{block: providerBlockTMDb, names: []string{"heist", "harbor"}}},
			want: keywordMerge{entries: []keywordEntry{{Name: "heist", Provider: tmdb, Existing: true}, {Name: "harbor", Provider: tmdb}}},
		},
	}
	for _, test := range cases {
		t.Run(test.name, func(t *testing.T) {
			if got := mergeKeywords(test.held, test.tags, test.answers); !reflect.DeepEqual(got, test.want) {
				t.Errorf("merge = %+v, want %+v", got, test.want)
			}
		})
	}
}

// What one run leaves when a source fails: the attempt, the tags it could
// write, and whether the title is asked about again two days later.
func TestASourceThatFailsLeavesTheTitleToAskAgain(t *testing.T) {
	down := func(block string) scriptedKeywords { return scriptedKeywords{block: block, err: errSourceDown} }
	cases := []struct {
		name    string
		sources []keywordAnswerer
		result  string
		tags    []string
	}{
		{"one of two", []keywordAnswerer{tmdbGives("harbor"), down(providerBlockWikidata)},
			attemptPartial, []string{"Favorite", "harbor"}},
		{"the keyed one alone", []keywordAnswerer{down(providerBlockTMDb)}, attemptError, []string{"Favorite"}},
		{"Wikidata alone, which writes no attempt", []keywordAnswerer{down(providerBlockWikidata)}, "", []string{"Favorite"}},
	}
	for _, test := range cases {
		t.Run(test.name, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				work, _, nfoPath := keywordEnricher(t, test.sources...)

				runKeywords(t, work)

				result := ""
				for _, attempt := range attemptsBeside(t, nfoPath, factKeywords) {
					result = attempt.Result
				}
				if result != test.result {
					t.Errorf("result = %q, want %q", result, test.result)
				}
				if got := tagsIn(t, nfoPath); !slices.Equal(got, test.tags) {
					t.Errorf("tags = %v, want %v", got, test.tags)
				}
				time.Sleep(48 * time.Hour)
				ids, err := work.gaps(t.Context(), factKeywords, time.Now().UTC())
				if err != nil || len(ids) != 1 {
					t.Errorf("gap = %v, %v, want the title", ids, err)
				}
			})
		})
	}
}

// A found title is asked about again after thirty days, because people keep
// adding keywords, and an answer that did not change writes nothing.
func TestAFoundTitleIsAskedAboutAgainAfterItsWindow(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		work, _, nfoPath := keywordEnricher(t, tmdbGives("harbor"))
		runKeywords(t, work)
		written := readFileString(t, nfoPath)

		time.Sleep(29 * 24 * time.Hour)
		early, err := work.gaps(t.Context(), factKeywords, time.Now().UTC())
		if err != nil || len(early) != 0 {
			t.Errorf("gap on day 29 = %v, %v, want none", early, err)
		}
		time.Sleep(2 * 24 * time.Hour)
		late, err := work.gaps(t.Context(), factKeywords, time.Now().UTC())
		if err != nil || len(late) != 1 {
			t.Errorf("gap on day 31 = %v, %v, want the title", late, err)
		}

		runKeywords(t, work)
		if got := readFileString(t, nfoPath); got != written {
			t.Errorf("the second ask wrote\n%s\nwant\n%s", got, written)
		}
	})
}

func TestAKeywordsContainerWithNoSourceFails(t *testing.T) {
	work, _, _ := keywordEnricher(t)
	t.Setenv(keywordSourcesVariable, "")
	if err := work.keywordsFact(t.Context()); err == nil || !strings.Contains(err.Error(), "spec.sources") {
		t.Errorf("error = %v, want one that points to spec.sources", err)
	}
}

func TestANoFileKeywordsLedgerIsLogged(t *testing.T) {
	work, _, nfoPath := keywordEnricher(t, tmdbGives("harbor"))
	writeFile(t, filepath.Join(filepath.Dir(nfoPath), likenDirectory, "keywords.yaml"), "keywords: [oh: {: no\n")

	runKeywords(t, work)

	log := work.log.(interface{ String() string }).String()
	if !strings.Contains(log, "could not write the keywords of") {
		t.Errorf("log = %q, want the ledger it could not read", log)
	}
	if got := tagsIn(t, nfoPath); !slices.Equal(got, []string{"Favorite"}) {
		t.Errorf("tags = %v, want the file as it was", got)
	}
}

// The shapes are those of TMDb's reference for movie/{id}/keywords and
// tv/{id}/keywords, which name the list differently.
func TestTMDbGivesTheKeywordsOfAMovieAndASeries(t *testing.T) {
	cases := []struct {
		name string
		ref  titleRef
		want []string
	}{
		{"a movie", titleRef{kind: libraryKindMovies, ids: map[string]string{"tmdb": "4242"}}, []string{"heist", "elevator"}},
		{"a series", titleRef{kind: libraryKindSeries, ids: map[string]string{"tmdb": "99"}}, []string{"small town"}},
	}
	for _, test := range cases {
		t.Run(test.name, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				client, _ := newFakeTMDb(t, map[string]string{
					tmdbKey("/3/movie/4242/keywords", "", ""): `{"id":4242,"keywords":[{"id":10051,"name":"heist"},{"id":6241,"name":"elevator"}]}`,
					tmdbKey("/3/tv/99/keywords", "", ""):      `{"id":99,"results":[{"name":"small town","id":2618}]}`,
				})
				got, err := tmdbKeywordAnswerer{client}.keywords(t.Context(), test.ref)
				if err != nil || !slices.Equal(got, test.want) {
					t.Errorf("keywords = %v, %v, want %v", got, err, test.want)
				}
			})
		})
	}
}

func TestATitleWithNoTMDbIDIsNotAsked(t *testing.T) {
	if _, err := (tmdbKeywordAnswerer{}).keywords(t.Context(), titleRef{kind: libraryKindMovies}); !errors.Is(err, errNoKeywordID) {
		t.Errorf("error = %v, want %v", err, errNoKeywordID)
	}
}

// The hosts of both providers over in-memory pipes, by the request's path.
type providersTogether struct {
	tmdb     *fakeTMDb
	wikidata *fakeWikidata
}

func (p providersTogether) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	if r.URL.Path == wikidataPath {
		p.wikidata.ServeHTTP(w, r)
		return
	}
	p.tmdb.ServeHTTP(w, r)
}

// The whole fact as a container runs it: the sources come from the
// environment, and the title has the ids both providers ask by.
func TestTheContainerAsksTheSourcesOfItsEnvironment(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		work, catalog, nfoPath := keywordEnricher(t)
		writeFile(t, nfoPath, `<movie><title>Winter Harbour</title><uniqueid type="imdb">tt9000001</uniqueid>`+
			`<uniqueid type="tmdb">4242</uniqueid></movie>`)
		_, tmdb := newFakeTMDb(t, map[string]string{
			tmdbKey("/3/movie/4242/keywords", "", ""): `{"id":4242,"keywords":[{"id":1,"name":"harbor"}]}`,
		})
		work.providerTransport = apiservertest.Start(t, providersTogether{tmdb: tmdb,
			wikidata: &fakeWikidata{classes: len(wikidataClasses)}})
		t.Setenv(keywordSourcesVariable, "tmdb,wikidata")
		t.Setenv(providerTokenVariable(providerBlockTMDb), "a-key")

		runKeywords(t, work)

		if got, want := tagsIn(t, nfoPath), []string{"harbor", "christmas film"}; !slices.Equal(got, want) {
			t.Errorf("tags = %v, want %v", got, want)
		}
		if got := themeLines(t, catalog, "house/movies"); !strings.Contains(got, "|christmas|") {
			t.Errorf("themes = %s, want christmas", got)
		}
	})
}

func TestAnNFOFileThatCannotBeReadIsAnError(t *testing.T) {
	work, _, nfoPath := keywordEnricher(t, tmdbGives("harbor"))
	if err := os.Remove(nfoPath); err != nil {
		t.Fatal(err)
	}
	if err := os.Mkdir(nfoPath, 0o755); err != nil {
		t.Fatal(err)
	}

	runKeywords(t, work)

	attempts := attemptsBeside(t, nfoPath, factKeywords)
	if len(attempts) != 1 || attempts[0].Result != attemptError {
		t.Errorf("attempts = %+v, want one error", attempts)
	}
}

func TestACatalogThatRefusesAReadEndsTheKeywords(t *testing.T) {
	for reads := 1; reads <= 2; reads++ {
		t.Run(fmt.Sprintf("read %d", reads), func(t *testing.T) {
			catalog, agent := newSQLiteCatalog(t)
			root := t.TempDir()
			seedIMDbMovie(t, catalog, root, "tt9000001", "", "")
			work, _ := testEnricher(t, libraryKindMovies, root, catalog)
			work.keywordSources = []keywordAnswerer{tmdbGives("harbor")}
			agent.queriesLeft = reads

			if err := work.keywordsFact(t.Context()); err == nil {
				t.Error("the fact reported no error, want the refused read")
			}
		})
	}
}
