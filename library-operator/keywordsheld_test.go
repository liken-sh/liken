package main

// What these tests read: the tags and the ledger entries that the keywords
// fact keeps when a source was not asked, when another program edits the .nfo
// file at the same time, and when one of its own writes is lost.

import (
	"context"
	"os"
	"path/filepath"
	"reflect"
	"slices"
	"strings"
	"testing"
	"testing/synctest"
	"time"
)

const keywordWindow = 31 * 24 * time.Hour

// A film's .nfo file with the ids both providers ask by.
const twoIDMovie = "<movie>\n  <title>Winter Harbour</title>\n  <uniqueid type=\"imdb\">tt9000001</uniqueid>\n" +
	"  <uniqueid type=\"tmdb\">4242</uniqueid>\n</movie>\n"

func tmdbKeywords(t *testing.T) keywordAnswerer {
	t.Helper()
	client, _ := newFakeTMDb(t, map[string]string{
		tmdbKey("/3/movie/4242/keywords", "", ""): `{"keywords":[{"name":"harbor"},{"name":"heist"}]}`})
	return tmdbKeywordAnswerer{client}
}

func keywordsOf(t *testing.T, nfoPath string) []keywordEntry {
	t.Helper()
	ledger, err := readLikenLedger(filepath.Dir(nfoPath), factKeywords)
	if err != nil {
		t.Fatal(err)
	}
	return ledger.Keywords
}

// A source is not asked where its provider is not Ready, and where the title
// has no id for it. Neither says that the title has no keywords.
func TestASourceThatWasNotAskedKeepsItsTags(t *testing.T) {
	cases := []struct {
		name   string
		change func(t *testing.T, work *enricher, nfoPath string)
	}{
		{"its provider is not Ready", func(_ *testing.T, work *enricher, _ string) {
			work.keywordSources = []keywordAnswerer{wikidataGives("heist film")}
		}},
		{"the .nfo file lost the id", func(t *testing.T, _ *enricher, nfoPath string) {
			writeFile(t, nfoPath, strings.Replace(readFileString(t, nfoPath), "  <uniqueid type=\"tmdb\">4242</uniqueid>\n", "", 1))
		}},
	}
	for _, test := range cases {
		t.Run(test.name, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				work, _, nfoPath := keywordEnricher(t, tmdbKeywords(t), wikidataGives("heist film"))
				writeFile(t, nfoPath, twoIDMovie)
				runKeywords(t, work)
				held := keywordsOf(t, nfoPath)
				test.change(t, work, nfoPath)
				time.Sleep(keywordWindow)

				runKeywords(t, work)

				if got, want := tagsIn(t, nfoPath), []string{"harbor", "heist", "heist film"}; !slices.Equal(got, want) {
					t.Errorf("tags = %v, want %v", got, want)
				}
				if got := keywordsOf(t, nfoPath); len(got) != len(held) {
					t.Errorf("ledger = %+v, want the entries of %+v", got, held)
				}
			})
		})
	}
}

func TestATitleWithNoIDForAnySourceIsAMiss(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		lists := newWikidataRig(t, "").lists()
		work, _, nfoPath := keywordEnricher(t, tmdbKeywords(t), wikidataKeywordAnswerer{lists})
		writeFile(t, nfoPath, `<movie><title>Winter Harbour</title><uniqueid type="tvdb">7</uniqueid></movie>`)

		runKeywords(t, work)

		attempts := attemptsBeside(t, nfoPath, factKeywords)
		if len(attempts) != 1 || attempts[0].Result != attemptNothing {
			t.Errorf("attempts = %+v, want one that found nothing", attempts)
		}
	})
}

// A source that runs a step of the test while it is asked, the way another
// program edits the .nfo file while the fact waits for a provider.
type editingKeywords struct {
	keywordAnswerer
	edit func()
}

func (s editingKeywords) keywords(ctx context.Context, title titleRef) ([]string, error) {
	names, err := s.keywordAnswerer.keywords(ctx, title)
	s.edit()
	return names, err
}

// Another program that rewrites the .nfo file in place leaves it empty for a
// moment. The fact can read it then, before it asks or before it writes. The
// title is asked about again after the error window.
func TestAnNFOFileThatIsEmptyForAMomentKeepsItsTags(t *testing.T) {
	for _, moment := range []string{"before the ask", "before the write"} {
		t.Run(moment, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				work, _, nfoPath := keywordEnricher(t, tmdbKeywords(t))
				writeFile(t, nfoPath, twoIDMovie)
				runKeywords(t, work)
				full := readFileString(t, nfoPath)
				time.Sleep(keywordWindow)
				during := ""
				if moment == "before the ask" {
					writeFile(t, nfoPath, "")
					during = full
				}
				work.keywordSources = []keywordAnswerer{editingKeywords{tmdbGives("harbor", "heist", "elevator"),
					func() { writeFile(t, nfoPath, during) }}}
				runKeywords(t, work)
				if got := readFileString(t, nfoPath); got != "" {
					t.Errorf(".nfo file = %q, want the empty file left to the program that is writing it", got)
				}
				writeFile(t, nfoPath, full)
				time.Sleep(25 * time.Hour)
				work.keywordSources = []keywordAnswerer{tmdbKeywords(t)}

				runKeywords(t, work)

				if got, want := tagsIn(t, nfoPath), []string{"harbor", "heist"}; !slices.Equal(got, want) {
					t.Errorf("tags = %v, want %v", got, want)
				}
				if got := keywordsOf(t, nfoPath); len(got) != 2 || got[0].Existing || got[1].Existing {
					t.Errorf("ledger = %+v, want both tags as the fact's own", got)
				}
			})
		})
	}
}

// The document is read again under the lock, so the tags go into what another
// container wrote while the sources were asked.
func TestTheKeywordsKeepAnElementWrittenWhileTheyWereAsked(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		work, _, nfoPath := keywordEnricher(t)
		work.writer.locks = t.TempDir()
		probe := newVolumeWriter("movies-probe")
		probe.locks = work.writer.locks
		work.keywordSources = []keywordAnswerer{editingKeywords{tmdbGives("harbor"), func() {
			if err := probe.editNFO(nfoPath, nfoRootMovie, "Winter Harbour", xmlElement{name: "fileinfo"},
				[]byte("<fileinfo><streamdetails></streamdetails></fileinfo>")); err != nil {
				t.Fatal(err)
			}
		}}}

		runKeywords(t, work)

		written := readFileString(t, nfoPath)
		if !strings.Contains(written, "<fileinfo>") || !strings.Contains(written, "<tag>harbor</tag>") {
			t.Errorf(".nfo file = %s, want the probe's element and the tag", written)
		}
	})
}

// Each write that the volume refuses leaves the .nfo file as it was. Without
// the lock, the write could lose another container's edit. Without the
// ledger, the fact's own tags would look like another program's.
func TestAWriteTheVolumeRefusesLeavesTheTags(t *testing.T) {
	cases := []struct {
		name   string
		refuse func(t *testing.T, work *enricher, nfoPath string)
	}{
		{"the lock", func(t *testing.T, work *enricher, _ string) {
			work.writer.locks = filepath.Join(t.TempDir(), "a-file")
			writeFile(t, work.writer.locks, "not a directory")
		}},
		{"the ledger", func(t *testing.T, _ *enricher, nfoPath string) {
			writeFile(t, filepath.Join(filepath.Dir(nfoPath), likenDirectory), "not a directory")
		}},
	}
	for _, test := range cases {
		t.Run(test.name, func(t *testing.T) {
			work, _, nfoPath := keywordEnricher(t, tmdbGives("harbor"))
			before := readFileString(t, nfoPath)
			test.refuse(t, work, nfoPath)

			runKeywords(t, work)

			if got := readFileString(t, nfoPath); got != before {
				t.Errorf(".nfo file =\n%s\nwant it as it was", got)
			}
		})
	}
}

// The ledger says what the fact is about to write before it writes the .nfo
// file. So a run that ends after either write leaves tags that the next run
// knows as its own.
func TestARunThatEndedBetweenItsWritesIsFinishedByTheNext(t *testing.T) {
	cases := []struct {
		name string
		tags string
	}{
		{"before the .nfo file", "  <tag>harbor</tag>\n"},
		{"after the .nfo file", "  <tag>harbor</tag>\n  <tag>heist</tag>\n"},
	}
	for _, test := range cases {
		t.Run(test.name, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				work, _, nfoPath := keywordEnricher(t, tmdbGives("harbor", "heist"))
				tmdb := providerNames{providerBlockTMDb}
				writeFile(t, nfoPath, strings.Replace(twoIDMovie, "</movie>", test.tags+"</movie>", 1))
				writeFactLedger(t, filepath.Dir(nfoPath), factKeywords, likenLedger{Keywords: []keywordEntry{
					{Name: "harbor", Provider: tmdb}, {Name: "heist", Provider: tmdb, Pending: true}}})

				runKeywords(t, work)

				if got, want := tagsIn(t, nfoPath), []string{"harbor", "heist"}; !slices.Equal(got, want) {
					t.Errorf("tags = %v, want %v", got, want)
				}
				want := []keywordEntry{{Name: "harbor", Provider: tmdb}, {Name: "heist", Provider: tmdb}}
				if got := keywordsOf(t, nfoPath); !reflect.DeepEqual(got, want) {
					t.Errorf("ledger = %+v, want %+v", got, want)
				}
			})
		})
	}
}

// The same holds for a tag that the fact takes out. The run ended after the
// .nfo file lost the tag, and later the source gives the keyword again.
func TestATagWhoseRemovalWasCutShortComesBackWithItsSource(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		work, _, nfoPath := keywordEnricher(t, tmdbGives("heist", "harbor"))
		runKeywords(t, work)
		gone := []keywordAnswer{{block: providerBlockTMDb, names: []string{"harbor"}}}
		if _, err := work.writeTags(filepath.Dir(nfoPath), nfoPath, gone); err != nil {
			t.Fatal(err)
		}
		if got := tagsIn(t, nfoPath); slices.Contains(got, "heist") {
			t.Fatalf("tags = %v, want no heist", got)
		}
		time.Sleep(keywordWindow)

		runKeywords(t, work)

		if got, want := tagsIn(t, nfoPath), []string{"Favorite", "harbor", "heist"}; !slices.Equal(got, want) {
			t.Errorf("tags = %v, want %v", got, want)
		}
	})
}

// The sources are not asked about a title whose file can take no tag.
func TestAFileThatTakesNoEditAsksNoSource(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		asked := 0
		work, _, nfoPath := keywordEnricher(t, editingKeywords{tmdbGives("heist"), func() { asked++ }})
		writeFile(t, nfoPath, strings.Replace(twoIDMovie, "</title>", "", 1))

		runKeywords(t, work)

		if asked != 0 {
			t.Errorf("the source was asked %d times, want none", asked)
		}
		attempts := attemptsBeside(t, nfoPath, factKeywords)
		if len(attempts) != 1 || attempts[0].Result != attemptError {
			t.Errorf("attempts = %+v, want one error", attempts)
		}
	})
}

func TestTheLedgerNamesATagBeforeTheNFOFileHasIt(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		work, _, nfoPath := keywordEnricher(t, tmdbGives("harbor"))
		// A directory that takes no new file refuses the .nfo file's
		// temporary, and the ledger's own directory still takes its writes.
		folder := filepath.Dir(nfoPath)
		if err := os.MkdirAll(filepath.Join(folder, likenDirectory), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.Chmod(folder, 0o555); err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() { _ = os.Chmod(folder, 0o755) })

		runKeywords(t, work)

		want := []keywordEntry{{Name: "harbor", Provider: providerNames{providerBlockTMDb}, Pending: true}}
		if got := keywordsOf(t, nfoPath); !reflect.DeepEqual(got, want) {
			t.Errorf("ledger = %+v, want %+v", got, want)
		}
	})
}

// A person took a tag out, and the source stopped giving the keyword for a
// month before it gave it again.
func TestATagAPersonTookOutStaysOutWhenItsSourceGivesItAgain(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		work, _, nfoPath := keywordEnricher(t, tmdbGives("heist", "harbor"))
		runKeywords(t, work)
		writeFile(t, nfoPath, strings.Replace(readFileString(t, nfoPath), "  <tag>heist</tag>\n", "", 1))

		for _, names := range [][]string{{"heist", "harbor"}, {"harbor"}, {"heist", "harbor"}} {
			time.Sleep(keywordWindow)
			work.keywordSources = []keywordAnswerer{tmdbGives(names...)}
			runKeywords(t, work)
		}

		if got, want := tagsIn(t, nfoPath), []string{"Favorite", "harbor"}; !slices.Equal(got, want) {
			t.Errorf("tags = %v, want %v", got, want)
		}
	})
}

// A keyword is one line of text. A character that XML can't hold would come
// back as another one, and the fact would add the tag again on every ask.
func TestAKeywordWithACharacterXMLCannotHoldIsWrittenOnce(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		work, _, nfoPath := keywordEnricher(t, tmdbGives("small\u0001 \n town"))
		for range 3 {
			runKeywords(t, work)
			time.Sleep(keywordWindow)
		}
		if got, want := tagsIn(t, nfoPath), []string{"Favorite", "small town"}; !slices.Equal(got, want) {
			t.Errorf("tags = %q, want %q", got, want)
		}
	})
}

// The nfo container serves other facts too, so it learns apart which blocks
// may answer this one.
func TestTheKeywordsAskOnlyTheProvidersThatServeThem(t *testing.T) {
	tmdb := providerOfBlock("tmdb", providerBlockTMDb)
	narrowed := providerOfBlock("narrowed", providerBlockTMDb)
	narrowed.Spec.Facts = []string{factIdentity, factOverview}
	wikidata := providerOfBlock("wikidata", providerBlockWikidata)
	refused := providerOfBlock("refused", providerBlockWikidata)
	refused.Status.Conditions = []Condition{{Type: conditionReady, Status: ConditionFalse, Reason: reasonUnreachable}}
	omdb := providerOfBlock("omdb", providerBlockOMDb)
	cases := []struct {
		name    string
		sources []string
		want    string
	}{
		{"every one that serves it", []string{"wikidata", "omdb", "tmdb"}, "wikidata,tmdb"},
		{"spec.facts leaves it out", []string{"narrowed", "wikidata"}, "wikidata"},
		{"a second account of the block serves it", []string{"narrowed", "tmdb"}, "tmdb"},
		{"one that is not Ready", []string{"tmdb", "refused"}, "tmdb"},
	}
	for _, test := range cases {
		t.Run(test.name, func(t *testing.T) {
			env := providerEnv(libraryWithSources(test.sources...),
				providersOf(tmdb, narrowed, wikidata, refused, omdb), nil)
			at := slices.IndexFunc(env, func(variable EnvVar) bool { return variable.Name == keywordSourcesVariable })
			if at < 0 || env[at].Value != test.want {
				t.Errorf("env = %+v, want %s=%s", env, keywordSourcesVariable, test.want)
			}
		})
	}
}
