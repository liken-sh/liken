package main

// The tagline fact beside the other writers of the .nfo file: Radarr, which
// empties the element, a person, who writes one, and the overview fact, which
// owned the element before.

import (
	"context"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"testing/synctest"
	"time"
)

// Radarr writes the file again every day here, which is more often than it
// does. The screens keep the tagline all year, and the two programs change
// the file for each other once in 30 days.
func TestRadarrAndTheFactChangeTheFileOnceAMonth(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		rig := newTaglineRig(t, radarrNFO)
		filled := 0
		for range 365 {
			rig.walk(t)
			rig.run(t, factTagline)
			if strings.Contains(readFileString(t, rig.nfoPath()), filledTagline) {
				filled++
			}
			rig.write(t, radarrNFO)
			rig.walk(t)
			if shown := rig.shown(t); shown != "The ice remembers." {
				t.Fatalf("the catalog has the tagline %q after Radarr wrote, want the one the ledger keeps", shown)
			}
			time.Sleep(24*time.Hour + time.Minute)
		}
		if rig.asked() != 13 || filled != 13 || rig.fights(t) != 0 {
			t.Errorf("TMDb was asked %d times, the file was filled %d times, and there are %d fights, want 13, 13, and none",
				rig.asked(), filled, rig.fights(t))
		}
	})
}

// Radarr deletes the file when it upgrades the video, and then nothing holds
// back the ask.
func TestAFileThatLostEverythingGetsItsTaglineAtOnce(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		rig := newTaglineRig(t, radarrNFO)
		rig.run(t, factTagline)
		rig.write(t, `<movie><title>Winter Harbour</title><uniqueid type="tmdb">4242</uniqueid></movie>`)
		rig.walk(t)

		rig.run(t, factTagline)

		if got := readFileString(t, rig.nfoPath()); !strings.Contains(got, filledTagline) || rig.asked() != 2 {
			t.Errorf("asked %d times and the .nfo file = %s, want a second ask and the tagline", rig.asked(), got)
		}
	})
}

// A person corrects a wrong match. The tagline in the ledger is of the other
// film, so no screen shows it and the fact asks about the right one.
func TestAKeptTaglineOfAnotherFilmIsNotUsed(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		rig := newTaglineRig(t, radarrNFO)
		rig.run(t, factTagline)
		rig.tmdb.answers[tmdbKey("/3/movie/5353", "", "")] = `{"tagline":"The other one."}`
		rig.write(t, strings.Replace(radarrNFO, "4242", "5353", 1))
		rig.walk(t)
		before := rig.shown(t)

		rig.run(t, factTagline)

		if after := rig.shown(t); strings.Contains(before, "remembers") || after != "The other one." {
			t.Errorf("the catalog had %q and then %q, want no tagline of the wrong film and then the right one", before, after)
		}
	})
}

// What a refresh does with the tagline that is in the file.
func TestARefreshWritesOverNoOtherWritersTagline(t *testing.T) {
	cases := []struct {
		name   string
		first  string
		after  string
		want   string
		result string
		asked  int
	}{
		{name: "the fact's own, which TMDb changed", first: tmdbMovieDetails,
			after: withTagline(filledTagline), want: withTagline("<tagline>The ice &amp; the sea.</tagline>"),
			result: attemptFound, asked: 2},
		{name: "the fact's own, which TMDb still has", first: `{"tagline":"The ice &\n the sea."}`,
			after: withTagline("<tagline>The ice &amp; the sea.</tagline>"), want: withTagline("<tagline>The ice &amp; the sea.</tagline>"),
			result: attemptFound, asked: 2},
		{name: "one written over the fact's own", first: tmdbMovieDetails,
			after: withTagline(theirTagline), want: withTagline(theirTagline), result: attemptFight, asked: 1},
		{name: "one written after a miss", first: `{"tagline":""}`,
			after: withTagline(theirTagline), want: withTagline(theirTagline), result: attemptFound, asked: 1},
	}
	for _, test := range cases {
		t.Run(test.name, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				rig := newTaglineRig(t, radarrNFO)
				rig.tmdb.answers[tmdbHarbour] = test.first
				rig.run(t, factTagline)
				rig.write(t, test.after)
				rig.walk(t)
				rig.tmdb.answers[tmdbHarbour] = `{"tagline":" The ice &\n the sea. "}`

				rig.refresh(t, factTagline)

				if got := readFileString(t, rig.nfoPath()); got != test.want {
					t.Errorf("the .nfo file =\n%s\nwant\n%s", got, test.want)
				}
				if rig.result(t) != test.result || rig.asked() != test.asked {
					t.Errorf("asked %d times with the result %q, want %d and %q", rig.asked(), rig.result(t), test.asked, test.result)
				}
			})
		})
	}
}

// slowAnswerer writes the .nfo file while the fact waits for the answer.
type slowAnswerer struct {
	fakeAnswerer
	meanwhile func()
}

func (s *slowAnswerer) answer(ctx context.Context, fact string, title titleRef) (factAnswer, bool, error) {
	s.meanwhile()
	return s.fakeAnswerer.answer(ctx, fact, title)
}

func TestATaglineWrittenDuringTheAskStays(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		rig := newTaglineRig(t, radarrNFO)
		rig.line = lineOf(&slowAnswerer{
			fakeAnswerer: fakeAnswerer{name: "tmdb", facts: nfoFacts, answers: harbourAnswers()},
			meanwhile:    func() { rig.write(t, withTagline(theirTagline)) },
		})

		rig.run(t, factTagline)

		if got := readFileString(t, rig.nfoPath()); got != withTagline(theirTagline) {
			t.Errorf("the .nfo file =\n%s\nwant the tagline the person wrote", got)
		}
		if got := rig.shown(t); got != "A line a person wrote." || rig.fights(t) != 0 {
			t.Errorf("the catalog has %q and %d fights, want the person's tagline and none", got, rig.fights(t))
		}
	})
}

// A file that another program emptied during the ask gets no tagline, and the
// fact says so.
func TestAFileThatWentBlankDuringTheAskStaysAsItIs(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		rig := newTaglineRig(t, radarrNFO)
		rig.line = lineOf(&slowAnswerer{
			fakeAnswerer: fakeAnswerer{name: "tmdb", facts: nfoFacts, answers: harbourAnswers()},
			meanwhile:    func() { rig.write(t, "") },
		})

		rig.run(t, factTagline)

		if got := readFileString(t, rig.nfoPath()); got != "" || rig.result(t) != attemptError {
			t.Errorf("the .nfo file = %q with the result %q, want it empty and an error", got, rig.result(t))
		}
	})
}

// overviewLedgerFrom writes the overview ledger of an earlier version, whose
// group had the tagline in it.
func (r taglineRig) overviewLedgerFrom(t *testing.T, nfo string) {
	t.Helper()
	hash, err := groupHash([]byte(nfo), overviewGroupWithTagline())
	if err != nil {
		t.Fatal(err)
	}
	at := time.Now().UTC()
	writeFactLedger(t, r.folder, factOverview, likenLedger{
		Items:    []likenItem{{Path: likenSelfPath, Provider: providerNames{"tmdb"}, Wrote: hash, Written: at}},
		Attempts: []likenAttempt{{Path: likenSelfPath, At: at, Result: attemptFound}},
	})
}

// The overview of a file that an earlier version wrote is still the fact's own
// after the upgrade, whether it had a tagline then or gets one now.
func TestAnUpgradeMakesNoFightOfTheOverview(t *testing.T) {
	cases := []struct {
		name   string
		nfo    string
		edit   func(string) string
		want   string
		fights int
	}{
		{name: "a file with a tagline", nfo: withTagline(filledTagline), want: filledTagline},
		{name: "a file with none", nfo: strings.Replace(radarrNFO, "  <tagline />\n", "", 1), want: filledTagline},
		{name: "a file whose plot a person changed", nfo: withTagline(filledTagline), want: "A plot by hand.", fights: 1,
			edit: func(nfo string) string {
				return strings.Replace(nfo, "A ferry pilot winters over.", "A plot by hand.", 1)
			}},
	}
	for _, test := range cases {
		t.Run(test.name, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				rig := newTaglineRig(t, test.nfo)
				rig.overviewLedgerFrom(t, test.nfo)
				if test.edit != nil {
					rig.write(t, test.edit(test.nfo))
				}
				rig.walk(t)
				rig.run(t, factTagline)

				rig.refresh(t, factOverview)

				got := readFileString(t, rig.nfoPath())
				if rig.fights(t) != test.fights || strings.Count(got, test.want) != 1 {
					t.Errorf("%d fights and the .nfo file =\n%s\nwant %d and one %q", rig.fights(t), got, test.fights, test.want)
				}
			})
		})
	}
}

// The plot and the tagline that name Christmas give 2 points each, and a title
// needs 4. The score is made when the fact writes, and again by each walk, also
// after Radarr emptied the element.
func TestATaglineCountsTowardASeason(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		rig := newTaglineRig(t, strings.Replace(radarrNFO, "winters over", "is alone at Christmas", 1))
		rig.tmdb.answers[tmdbHarbour] = `{"tagline":"This Christmas, the ice remembers."}`
		themes := func() []string {
			return catalogLines(t, rig.catalog, `SELECT theme FROM themes WHERE library = ?`)
		}
		before := themes()

		rig.run(t, factTagline)
		filled := themes()
		rig.write(t, strings.Replace(radarrNFO, "winters over", "is alone at Christmas", 1))
		rig.walk(t)

		if len(before) != 0 || !slices.Equal(filled, []string{themeChristmas}) || !slices.Equal(themes(), filled) {
			t.Errorf("themes = %v, then %v, then %v, want none, then Christmas twice", before, filled, themes())
		}
	})
}

// A series has the same fact: its page shows the tagline in place of the plot.
func TestASeriesGetsItsTagline(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		root := t.TempDir()
		folder := filepath.Join(root, "Harbour Watch (2019)")
		writeFile(t, filepath.Join(folder, seriesNFOName), `<tvshow><title>Harbour Watch</title><year>2019</year>`+
			`<plot>A town of nine.</plot><uniqueid type="tmdb" default="true">99</uniqueid></tvshow>`)
		catalog, _ := newSQLiteCatalog(t)
		work, _ := testEnricher(t, libraryKindSeries, root, catalog)
		client, _ := newFakeTMDb(t, map[string]string{tmdbKey("/3/tv/99", "", ""): tmdbSeriesDetails})
		walk := func() {
			if _, _, _, err := rescanFolder(t.Context(), catalog, work.folderScan(), folder); err != nil {
				t.Fatal(err)
			}
		}
		walk()
		written := readFileString(t, filepath.Join(folder, seriesNFOName))

		if err := work.nfoGap(t.Context(), factTagline, lineOf(tmdbAnswerer{client: client})); err != nil {
			t.Fatal(err)
		}
		writeFile(t, filepath.Join(folder, seriesNFOName), written)
		walk()

		if got := catalogLines(t, catalog, `SELECT tagline FROM series WHERE library = ?`); !slices.Equal(got, []string{"Nine ways home."}) {
			t.Errorf("the series' tagline = %v, want the one the ledger keeps", got)
		}
	})
}
