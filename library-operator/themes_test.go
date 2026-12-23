package main

// What these tests read: the theme rows a walk writes from a volume, and when
// they leave the catalog.

import (
	"context"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"
)

// A movies volume of one Christmas film that only its tags name, one horror
// film, and one film of no theme.
func themeVolume(t *testing.T) string {
	t.Helper()
	root := t.TempDir()
	writeFile(t, filepath.Join(root, "Tower Nine (1988)", "Tower Nine (1988).mkv"), "video")
	writeFile(t, filepath.Join(root, "Tower Nine (1988)", "movie.nfo"),
		`<movie><title>Tower Nine</title><premiered>1988-07-15</premiered><plot>A detective is trapped.</plot>`+
			`<uniqueid type="tmdb">1001</uniqueid><tag>christmas film</tag><tag>elevator</tag></movie>`)
	writeFile(t, filepath.Join(root, "Tower Nine (1988)", likenDirectory, "keywords.yaml"),
		"keywords:\n    - name: christmas film\n      provider: wikidata\n    - name: elevator\n      provider: tmdb\n")
	writeFile(t, filepath.Join(root, "The Cellar (1979)", "The Cellar (1979).mkv"), "video")
	writeFile(t, filepath.Join(root, "The Cellar (1979)", "movie.nfo"),
		`<movie><title>The Cellar</title><uniqueid type="tmdb">1002</uniqueid><genre>Horror</genre></movie>`)
	writeFile(t, filepath.Join(root, "Dry Creek (1992)", "Dry Creek (1992).mkv"), "video")
	writeFile(t, filepath.Join(root, "Dry Creek (1992)", "movie.nfo"),
		`<movie><title>Dry Creek</title><uniqueid type="tmdb">1003</uniqueid><genre>Western</genre></movie>`)
	return root
}

// The theme rows of one library, as one line per row.
func themeLines(t *testing.T, catalog *Catalog, library string) string {
	t.Helper()
	lines, err := catalog.queryStrings(t.Context(),
		`SELECT item || '|' || theme || '|' || kind || '|' || score || '|' || evidence FROM themes `+
			`WHERE library = ? ORDER BY item, theme`, []any{library})
	if err != nil {
		t.Fatal(err)
	}
	return strings.Join(lines, "\n")
}

// One full walk of a volume into the catalog, with its prune.
func walkInto(t *testing.T, catalog *Catalog, root, library string, at time.Time) *walkResult {
	t.Helper()
	walk := walkMovies(root, library, nil)
	if err := flushWalk(t.Context(), catalog, walk, at.UnixNano()); err != nil {
		t.Fatal(err)
	}
	if _, err := pruneLibrary(t.Context(), catalog, library, at.UnixNano()); err != nil {
		t.Fatal(err)
	}
	return walk
}

const (
	towerNineThemes = `movie:tmdb:1001|christmas|movies|4|[["class",4,"christmas film"]]`
	theCellarThemes = `movie:tmdb:1002|halloween|movies|4|[["genre",4,"Horror"]]`
)

func newThemeCatalog(t *testing.T) *Catalog {
	t.Helper()
	catalog, _ := newSQLiteCatalog(t)
	if err := catalog.ensureSeen(t.Context()); err != nil {
		t.Fatal(err)
	}
	return catalog
}

// A catalog from before the table holds every title of the volume and no
// theme. Nothing on the volume changes, and the first walk writes the rows.
func TestTheFirstWalkAfterAnUpgradeWritesTheThemesOfUnchangedTitles(t *testing.T) {
	catalog := newThemeCatalog(t)
	root := themeVolume(t)
	now := time.Now()
	walkInto(t, catalog, root, "house/movies", now.Add(-time.Hour))
	if _, err := catalog.apply(t.Context(), []statement{{sql: `DELETE FROM themes WHERE library = ?`,
		params: []any{"house/movies"}}}); err != nil {
		t.Fatal(err)
	}

	walkInto(t, catalog, root, "house/movies", now)

	want := towerNineThemes + "\n" + theCellarThemes
	if got := themeLines(t, catalog, "house/movies"); got != want {
		t.Errorf("themes =\n%s\nwant\n%s", got, want)
	}
}

func TestAThemeLeavesWithTheEvidenceOrTheTitle(t *testing.T) {
	catalog := newThemeCatalog(t)
	root := themeVolume(t)
	now := time.Now()
	walkInto(t, catalog, root, "house/movies", now.Add(-time.Hour))
	if err := os.RemoveAll(filepath.Join(root, "Tower Nine (1988)")); err != nil {
		t.Fatal(err)
	}
	writeFile(t, filepath.Join(root, "The Cellar (1979)", "movie.nfo"),
		`<movie><title>The Cellar</title><uniqueid type="tmdb">1002</uniqueid><genre>Comedy</genre></movie>`)

	walkInto(t, catalog, root, "house/movies", now)

	if got := themeLines(t, catalog, "house/movies"); got != "" {
		t.Errorf("themes =\n%s\nwant none", got)
	}
}

func TestARescanOfOneFolderReplacesItsThemes(t *testing.T) {
	catalog := newThemeCatalog(t)
	root := themeVolume(t)
	walkInto(t, catalog, root, "house/movies", time.Now().Add(-time.Hour))
	folder := filepath.Join(root, "The Cellar (1979)")
	writeFile(t, filepath.Join(folder, "movie.nfo"),
		`<movie><title>A Cellar at Christmas</title><uniqueid type="tmdb">1002</uniqueid><genre>Comedy</genre></movie>`)

	scan := folderScan{root: root, library: "house/movies", kind: libraryKindMovies}
	if _, _, _, err := rescanFolder(t.Context(), catalog, scan, folder); err != nil {
		t.Fatal(err)
	}

	want := towerNineThemes + "\n" + `movie:tmdb:1002|christmas|movies|4|[["title",4,"Christmas"]]`
	if got := themeLines(t, catalog, "house/movies"); got != want {
		t.Errorf("themes =\n%s\nwant\n%s", got, want)
	}
}

func TestTheWalkScoresASeriesAndItsEpisodes(t *testing.T) {
	root := t.TempDir()
	writeFile(t, filepath.Join(root, "Gold Camp (1994)", "tvshow.nfo"),
		`<tvshow><title>Gold Camp</title><uniqueid type="tvdb">5</uniqueid><genre>Horror</genre></tvshow>`)
	writeFile(t, filepath.Join(root, "Gold Camp (1994)", "Season 1", "Gold Camp S01E10.mkv"), "video")
	writeFile(t, filepath.Join(root, "Gold Camp (1994)", "Season 1", "Gold Camp S01E10.nfo"),
		`<episodedetails><title>Snowed In</title><season>1</season><episode>10</episode>`+
			`<aired>1994-12-12</aired><plot>The camp misses Christmas.</plot></episodedetails>`)

	scan := folderScan{root: root, library: "house/series", kind: libraryKindSeries}
	result := readFolder(scan, filepath.Join(root, "Gold Camp (1994)"))

	got := map[string]string{}
	for _, row := range result.themes {
		got[row.Kind] = row.Theme
	}
	if len(result.themes) != 2 || got["series"] != themeHalloween || got["episodes"] != themeChristmas {
		t.Errorf("themes = %+v, want the series for Halloween and the episode for Christmas", result.themes)
	}
}

// The class comes from the ledger, whatever the tags of the .nfo file say,
// and no tag of the file stands for a class.
func TestTheClassComesFromTheLedgerAlone(t *testing.T) {
	entries := []keywordEntry{
		{Name: "christmas film", Provider: providerNames{providerBlockWikidata}},
		{Name: "christmas", Provider: providerNames{providerBlockTMDb}},
	}
	removed := []keywordEntry{{Name: "christmas film", Provider: providerNames{providerBlockWikidata}, Removed: true}}
	cases := []struct {
		name    string
		tags    []string
		entries []keywordEntry
		want    int
	}{
		{"the file holds both", []string{"christmas film", "christmas"}, entries, 7},
		{"a media server kept the keyword of TMDb alone", []string{"christmas"}, entries, 7},
		{"a media server dropped both", []string{"favorite"}, entries, 7},
		{"the ledger says the tag was taken out", nil, removed, 4},
		{"a person wrote the tag and no source gave it", []string{"christmas film"}, nil, 0},
	}
	for _, test := range cases {
		t.Run(test.name, func(t *testing.T) {
			subject := themeSubject{kind: "movies", title: "Tower Nine", tags: withLedgerTags(plainTags(test.tags), test.entries)}
			if got := scoresOf(subject)[themeChristmas]; got != test.want {
				t.Errorf("score = %d, want %d", got, test.want)
			}
		})
	}
}

// A walk reads a title, a fact writes the title's keywords, and then the walk
// prunes. The walk marked no theme of the title, and the row must stand.
func TestAThemeThatAFactWroteDuringTheWalkStands(t *testing.T) {
	prunes := map[string]func(ctx context.Context, catalog *Catalog, epoch int64) (int, error){
		"a full walk": func(ctx context.Context, catalog *Catalog, epoch int64) (int, error) {
			return pruneLibrary(ctx, catalog, "house/movies", epoch)
		},
		"a rescan of the folder": func(ctx context.Context, catalog *Catalog, epoch int64) (int, error) {
			return pruneScope(ctx, catalog, "house/movies", "Dry Creek (1992)", epoch)
		},
	}
	for name, prune := range prunes {
		t.Run(name, func(t *testing.T) {
			catalog := newThemeCatalog(t)
			start := time.Now()
			walk := walkMovies(themeVolume(t), "house/movies", nil)
			if err := flushWalk(t.Context(), catalog, walk, start.UnixNano()); err != nil {
				t.Fatal(err)
			}
			written := []themeRow{{Library: "house/movies", Item: "movie:tmdb:1003", Theme: "heists", Kind: "movies", Score: 4}}
			if _, err := catalog.ReplaceThemes(t.Context(), "house/movies", "movie:tmdb:1003", written); err != nil {
				t.Fatal(err)
			}
			if _, err := catalog.UpsertAttempts(t.Context(), []attemptRow{{Library: "house/movies", Item: "movie:tmdb:1003",
				Fact: factKeywords, At: start.Unix() + 1, Result: attemptFound}}); err != nil {
				t.Fatal(err)
			}

			if _, err := prune(t.Context(), catalog, start.UnixNano()); err != nil {
				t.Fatal(err)
			}

			if got := themeLines(t, catalog, "house/movies"); !strings.Contains(got, "movie:tmdb:1003|heists") {
				t.Errorf("themes =\n%s\nwant the row the fact wrote among them", got)
			}
		})
	}
}

// Every row that is deleted and written again is a new version that each
// screen receives, so a title whose themes did not change deletes nothing.
func TestTheThemesOfATitleAreReplacedInPlace(t *testing.T) {
	catalog, agent := newSQLiteCatalog(t)
	if _, err := agent.db.Exec(`CREATE TABLE gone (theme TEXT);
		CREATE TRIGGER themes_gone AFTER DELETE ON themes BEGIN INSERT INTO gone VALUES (OLD.theme); END`); err != nil {
		t.Fatal(err)
	}
	row := func(theme string) themeRow {
		return themeRow{Library: "house/movies", Item: "movie:tmdb:1", Theme: theme, Kind: "movies", Score: 4}
	}
	for _, rows := range [][]themeRow{{row("christmas"), row("heists")}, {row("christmas")}, {row("christmas")}} {
		if _, err := catalog.ReplaceThemes(t.Context(), "house/movies", "movie:tmdb:1", rows); err != nil {
			t.Fatal(err)
		}
	}
	deleted, err := catalog.queryStrings(t.Context(), `SELECT theme FROM gone`, nil)
	if err != nil {
		t.Fatal(err)
	}
	if !slices.Equal(deleted, []string{"heists"}) {
		t.Errorf("deleted = %v, want heists alone", deleted)
	}
	if got := themeLines(t, catalog, "house/movies"); got != "movie:tmdb:1|christmas|movies|4|null" {
		t.Errorf("themes = %s, want christmas alone", got)
	}
}

// The strip reads one theme of one library, best first, and the index holds
// that order.
func TestTheStripReadsTheThemesByTheirIndex(t *testing.T) {
	_, agent := newSQLiteCatalog(t)
	rows, err := agent.db.Query(`EXPLAIN QUERY PLAN SELECT item FROM themes ` +
		`WHERE library = 'house/movies' AND theme = 'christmas' AND kind = 'movies' ORDER BY score DESC`)
	if err != nil {
		t.Fatal(err)
	}
	defer rows.Close()
	var plan strings.Builder
	for rows.Next() {
		var id, parent, unused int
		var detail string
		if err := rows.Scan(&id, &parent, &unused, &detail); err != nil {
			t.Fatal(err)
		}
		plan.WriteString(detail + "\n")
	}
	if !strings.Contains(plan.String(), "themes_library_theme_score") || strings.Contains(plan.String(), "TEMP B-TREE") {
		t.Errorf("the read is\n%s\nwant one range of the index and no sort", plan.String())
	}
}

// The facts that write the plot, the genres, and the rating each change what
// the score reads, so each writes the title's themes with no walk.
func TestAnNFOFactWritesTheThemesOfItsTitle(t *testing.T) {
	cases := []struct {
		fact   string
		answer factAnswer
		want   string
	}{
		{factOverview, factAnswer{Plot: "A keeper watches the ice.", Genres: []string{"Horror"}},
			`movie:tmdb:4242|halloween|movies|4|[["genre",4,"Horror"]]`},
		{factRatingIMDb, factAnswer{Rating: &titleRating{Value: 7.9, Votes: 300000}},
			`movie:tmdb:4242|summer|movies|4|`},
	}
	for _, test := range cases {
		t.Run(test.fact, func(t *testing.T) {
			catalog, _ := newSQLiteCatalog(t)
			root := t.TempDir()
			nfoPath := seedNFOGap(t, catalog, root, "Winter Harbour (2011)", "movie:tmdb:4242")
			if test.fact == factRatingIMDb {
				writeFile(t, nfoPath, strings.Replace(readFileString(t, nfoPath), "</movie>",
					"  <premiered>2011-07-01</premiered>\n  <genre>Action</genre>\n</movie>", 1))
			}
			work, _ := testEnricher(t, libraryKindMovies, root, catalog)
			fake := &fakeAnswerer{name: "tmdb", facts: nfoFacts, answers: map[string]factAnswer{test.fact: test.answer}}

			if err := work.nfoGap(t.Context(), test.fact, lineOf(fake)); err != nil {
				t.Fatal(err)
			}

			if got := themeLines(t, catalog, "house/movies"); !strings.HasPrefix(got, test.want) {
				t.Errorf("themes = %q, want %q", got, test.want)
			}
		})
	}
}

// Another program can take the IMDb rating out of the .nfo file, and its
// votes count from the ledger of the rating fact.
func TestTheVotesCountFromTheLedgerOfTheRating(t *testing.T) {
	folder := filepath.Join(t.TempDir(), "Tower Nine (1988)")
	writeFile(t, filepath.Join(folder, "Tower Nine (1988).mkv"), "video")
	writeFile(t, filepath.Join(folder, movieNFOName), `<movie><title>Tower Nine</title><premiered>1988-07-15</premiered>`+
		`<uniqueid type="tmdb">1001</uniqueid><genre>Action</genre></movie>`)
	writeFactLedger(t, folder, factRatingIMDb, likenLedger{Items: []likenItem{{Path: likenSelfPath,
		Wrote: "a hash", ID: providerIDs{"tmdb": "1001"}, Rating: &titleRating{Value: 8.2, Votes: 300000}}}})

	result := readFolder(folderScan{root: filepath.Dir(folder), library: "house/movies", kind: libraryKindMovies}, folder)

	if len(result.themes) != 1 || result.themes[0].Theme != themeSummer {
		t.Errorf("themes = %+v, want summer", result.themes)
	}
}
