package main

// What these tests read: which films are short enough for a subgenre with
// maxMinutes, from the lengths that the volume holds, and the rows that the
// walk and each fact write of them.

import (
	"path/filepath"
	"strings"
	"testing"
	"time"
)

var shortFilms = CatalogSubgenre{Theme: "short-films", Name: "Short films", MaxMinutes: 40}

func TestASubgenreWithALengthTakesTheFilmsThatFit(t *testing.T) {
	either := shortFilms
	either.Keywords = []string{"short film"}
	short := []themeTag{{"short film", false}}
	cases := []struct {
		name     string
		subgenre CatalogSubgenre
		subject  themeSubject
		want     themePoint
	}{
		{"short by both lengths", shortFilms, themeSubject{kind: "movies", stated: 13 * 60, measured: 12*60 + 40},
			themePoint{"length", 4, "13 min"}},
		{"a file that is cut short", shortFilms, themeSubject{kind: "movies", stated: 95 * 60, measured: 9 * 60}, themePoint{}},
		{"a stated time that is too short", shortFilms, themeSubject{kind: "movies", stated: 9 * 60, measured: 95 * 60}, themePoint{}},
		{"no stated time", shortFilms, themeSubject{kind: "movies", measured: 22 * 60}, themePoint{"length", 4, "22 min"}},
		{"no stated time, and a long file", shortFilms, themeSubject{kind: "movies", measured: 95 * 60}, themePoint{}},
		{"no measured file", shortFilms, themeSubject{kind: "movies", stated: 22 * 60}, themePoint{"length", 4, "22 min"}},
		{"no known length", shortFilms, themeSubject{kind: "movies"}, themePoint{}},
		{"the last minute that fits", shortFilms, themeSubject{kind: "movies", stated: 40 * 60, measured: 40*60 + 59},
			themePoint{"length", 4, "40 min"}},
		{"the first minute that doesn't", shortFilms, themeSubject{kind: "movies", stated: 40 * 60, measured: 41 * 60}, themePoint{}},
		{"a series", shortFilms, themeSubject{kind: "series", stated: 22 * 60, measured: 22 * 60}, themePoint{}},
		{"an episode", shortFilms, themeSubject{kind: "episodes", stated: 22 * 60, measured: 22 * 60}, themePoint{}},
		{"keywords as well, and the length fits", either, themeSubject{kind: "movies", stated: 22 * 60},
			themePoint{"length", 4, "22 min"}},
		{"keywords as well, and a tag fits", either, themeSubject{kind: "movies", stated: 95 * 60, tags: short},
			themePoint{"keyword", 4, "short film"}},
		{"keywords as well, and neither fits", either, themeSubject{kind: "movies", stated: 95 * 60}, themePoint{}},
		{"keywords alone, and a short film", CatalogSubgenre{Theme: "heists", Keywords: []string{"heist"}},
			themeSubject{kind: "movies", stated: 22 * 60}, themePoint{}},
	}
	for _, test := range cases {
		t.Run(test.name, func(t *testing.T) {
			point, member := test.subgenre.point(test.subject)
			if point != test.want || member != (test.want != themePoint{}) {
				t.Errorf("point = %+v, %v, want %+v", point, member, test.want)
			}
		})
	}
}

const shortFilm = "The Lamplighter (1923)"

// A movies library of one film, whose folder holds a movie.nfo with the given
// elements and one video of each given name and length in seconds, as the probe
// recorded them.
func filmOfLengths(t *testing.T, elements string, seconds map[string]float64) string {
	t.Helper()
	root := t.TempDir()
	folder := filepath.Join(root, shortFilm)
	var records []probedFile
	for name, length := range seconds {
		writeFile(t, filepath.Join(folder, name), "video")
		records = append(records, probedFile{Path: name, Modified: modifiedOf(t, filepath.Join(folder, name)),
			Size: int64(len("video")), Duration: length})
	}
	writeFile(t, filepath.Join(folder, movieNFOName),
		`<movie><title>The Lamplighter</title><uniqueid type="tmdb">1923</uniqueid>`+elements+`</movie>`)
	writeProbeLedger(t, folder, records...)
	return root
}

const (
	statedLong    = `<runtime>95</runtime>`
	streamOfAFile = `<fileinfo><streamdetails><video><durationinseconds>540</durationinseconds></video></streamdetails></fileinfo>`
	shortFilmRow  = `movie:tmdb:1923|short-films|movies|4|[["length",4,"22 min"]]`
)

// The walk and the facts read one folder in one way, so a fact that writes the
// rows of a title again gives the answer of the walk.
func TestTheLengthOfAFilmOnTheVolume(t *testing.T) {
	const video = shortFilm + ".mkv"
	cases := []struct {
		name     string
		elements string
		seconds  map[string]float64
		want     string
	}{
		{"a short film", `<runtime>22</runtime>`, map[string]float64{video: 1300}, shortFilmRow},
		{"no stated time", "", map[string]float64{video: 1330}, shortFilmRow},
		{"a file that is cut short, and its length in the .nfo file", statedLong + streamOfAFile,
			map[string]float64{video: 540}, ""},
		{"a whole version beside one that is cut short", "",
			map[string]float64{video: 540, shortFilm + " - restored.mkv": 5700}, ""},
		{"a long extra beside a short film", "",
			map[string]float64{video: 1330, shortFilm + "-featurette.mkv": 5700}, shortFilmRow},
		{"no length", "", nil, ""},
	}
	for _, test := range cases {
		t.Run(test.name, func(t *testing.T) {
			catalog := newThemeCatalog(t)
			root := filmOfLengths(t, test.elements, test.seconds)
			subgenres := []CatalogSubgenre{shortFilms}
			subgenreRowsAfterWalk(t, catalog, root, subgenres, time.Now().Add(-time.Hour))
			walked := themeLines(t, catalog, "house/movies")

			work, _ := testEnricher(t, libraryKindMovies, root, catalog)
			work.subgenres.list = subgenres
			for _, fact := range []string{factProbe, factOverview, factKeywords, factColor, factDialogue} {
				work.writeRows(fact, filepath.Join(root, shortFilm), true)
				if got := themeLines(t, catalog, "house/movies"); got != walked {
					t.Errorf("the themes after %s = %q, want the walk's %q", fact, got, walked)
				}
			}

			if walked != test.want {
				t.Errorf("themes = %q, want %q", walked, test.want)
			}
		})
	}
}

// The probe is the first to know the length of a new film, so it writes the
// row, and the strip doesn't wait for the next walk.
func TestTheProbePutsANewShortFilmInItsSubgenre(t *testing.T) {
	catalog := newThemeCatalog(t)
	root := t.TempDir()
	writeFile(t, filepath.Join(root, shortFilm, shortFilm+".mkv"), "video")
	subgenres := []CatalogSubgenre{shortFilms}
	if rows := subgenreRowsAfterWalk(t, catalog, root, subgenres, time.Now().Add(-time.Hour)); len(rows) != 0 {
		t.Fatalf("themes before the probe = %v, want none", rows)
	}
	work, _ := testEnricher(t, libraryKindMovies, root, catalog)
	work.subgenres.list = subgenres

	if err := work.probeGap(t.Context(), answeringProbe(`{"format":{"duration":"1330.5"}}`)); err != nil {
		t.Fatal(err)
	}

	if got := themeLines(t, catalog, "house/movies"); !strings.Contains(got, `[["length",4,"22 min"]]`) {
		t.Errorf("themes = %q, want the length that the probe measured", got)
	}
}
