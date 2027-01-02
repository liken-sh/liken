package main

// The files and the titles that the tests of programs/ read, with what this
// program answers.

import (
	"encoding/json"
	"io"
	"os"
	"path/filepath"
	"reflect"
	"slices"
	"strings"
	"testing"
	"time"
)

func TestTheRecordedFilesAreCurrent(t *testing.T) {
	type answer struct {
		Name     string `json:"name"`
		Kind     string `json:"kind"`
		Season   bool   `json:"season"`
		Extras   string `json:"extras"`
		Type     string `json:"type"`
		Role     string `json:"role"`
		Language string `json:"language"`
	}
	answers := []answer{}
	for _, place := range []struct {
		kind   string
		season bool
		extras string
	}{{libraryKindMovies, false, ""}, {libraryKindSeries, false, ""}, {libraryKindSeries, true, ""},
		{libraryKindMovies, false, "Trailers"}, {libraryKindMovies, false, "Behind The Scenes"}} {
		for _, name := range recordedFileNames {
			class := classifyFile(name, filePlace{kind: place.kind, season: place.season, extras: extrasFolderName(place.extras)})
			answers = append(answers, answer{Name: name, Kind: place.kind, Season: place.season, Extras: place.extras,
				Type: class.Type, Role: class.Role, Language: class.Language})
		}
	}
	keepRecorded(t, "names/files.json", answers)
}

var recordedFileNames = []string{
	"The Long Survey (1982).mkv", "the long survey.MP4", "The Long Survey-trailer.mkv", "trailer.mp4", "The Long Survey-sample.mkv",
	"The Long Survey-theme.mp4", "theme.mp3", "The Long Survey-featurette.mkv", "The Long Survey.deleted.mkv", "Interview.mkv", "The Short.mkv",
	"short-film.mkv", "track 01.flac", "theme-song.ogg", "a.m4b",
	"The Long Survey.en.srt", "The Long Survey.eng.forced.srt", "The Long Survey.en.hi.srt", "The Long Survey.hi.srt", "Up.hi.srt", "Up.srt",
	"The Long Survey.en.sdh.ass", "The Long Survey.en.cc.vtt", "The Long Survey.en.default.srt", "The Long Survey.en.full.sup", "a.b.c.d.srt",
	"The Long Survey.EN.srt", "The Long Survey.pt-BR.srt", "The Long Survey.fr .srt", "The Long Survey.forced.srt", "forced.srt", "en.srt",
	"The Long Survey.en.hi.forced.srt", "The Long Survey.hi.hi.srt", "The Long Survey.de.HI.srt", "x.SUB", "x.idx",
	"poster.jpg", "folder.jpg", "cover.png", "The Long Survey-poster.jpg", "fanart.jpg", "backdrop.webp", "extrafanart1.jpg", "fanart12.jpg",
	"clearlogo.png", "logo.png", "clearart.png", "discart.png", "cdart.png", "disc.png", "banner.jpg", "landscape.jpg", "thumb.jpg",
	"Show S01E02-thumb.jpg", "season01-poster.jpg", "season-specials-banner.jpg", "season02.jpg", "still.avif", "picture.gif", "movieposter.jpg",
	"movie.nfo", "tvshow.nfo", "season.nfo", "collection.nfo", "Show S01E02.nfo", "seasonal.nfo", "The Long Survey.nfo", "MOVIE.NFO",
	"readme.txt", "noextension", ".hidden", "a.", "", "x.iso", "x.m2ts", "x.ts", "x.webm", "x.avi", "x.bif", "x.tbn", "x.xml",
	"Ünïcode-Trailer.mkv", "Тест.ru.srt", "\u212aino.mkv", "TRA\u0130LER.mkv", "x-tra\u0131ler.mkv", "x.\u017frt", "\u017feason01.nfo",
}

// The volume of two libraries, as a text with the path of each file before
// its content. Every file and folder has the same
// modified time.
func recordedVolume(t *testing.T) string {
	t.Helper()
	text, err := os.ReadFile("programs/testdata/walk/volume.txtar")
	if err != nil {
		t.Fatal(err)
	}
	root := t.TempDir()
	modified := time.Unix(1700000000, 0)
	for file := range strings.SplitSeq(strings.TrimPrefix(string(text), "-- "), "\n-- ") {
		path, content, _ := strings.Cut(file, " --\n")
		path = filepath.Join(root, filepath.FromSlash(path))
		writeFile(t, path, strings.TrimSuffix(content, "\n")+"\n")
		if err := os.Chtimes(path, modified, modified); err != nil {
			t.Fatal(err)
		}
	}
	// The folders too, because the time of some thumbnails is that of theirs.
	if err := filepath.WalkDir(root, func(path string, _ os.DirEntry, err error) error {
		if err != nil {
			return err
		}
		return os.Chtimes(path, modified, modified)
	}); err != nil {
		t.Fatal(err)
	}
	return root
}

// Every row that a catalog has, by table, in an order of its own.
func rowsOfEveryTable(t *testing.T, store *memoryStore) map[string][]map[string]any {
	t.Helper()
	all := map[string][]map[string]any{}
	tables, err := store.db.QueryContext(t.Context(), `SELECT name FROM sqlite_schema WHERE type = 'table' `+
		`AND name NOT LIKE 'sqlite_%' AND name NOT LIKE 'liken_%'`)
	if err != nil {
		t.Fatal(err)
	}
	var names []string
	for tables.Next() {
		var name string
		if err := tables.Scan(&name); err != nil {
			t.Fatal(err)
		}
		names = append(names, name)
	}
	for _, name := range names {
		found, err := store.db.QueryContext(t.Context(), `SELECT * FROM `+name)
		if err != nil {
			t.Fatal(err)
		}
		columns, err := found.Columns()
		if err != nil {
			t.Fatal(err)
		}
		var rows []map[string]any
		for found.Next() {
			cells, into := make([]any, len(columns)), make([]any, len(columns))
			for at := range cells {
				into[at] = &cells[at]
			}
			if err := found.Scan(into...); err != nil {
				t.Fatal(err)
			}
			row := map[string]any{}
			for at, column := range columns {
				row[column] = cells[at]
				// The change time of a file is that of the test.
				if seconds, is := cells[at].(int64); is && seconds > 1750000000 {
					row[column] = "now"
				}
			}
			// The size of a folder is that of its entry in the filesystem of the test.
			if row["type"] == "trickplay" {
				row["size_bytes"] = "of a folder"
			}
			rows = append(rows, row)
		}
		line := func(row map[string]any) string { made, _ := json.Marshal(row); return string(made) }
		slices.SortFunc(rows, func(a, b map[string]any) int { return strings.Compare(line(a), line(b)) })
		if len(rows) > 0 && name != "seen" {
			all[name] = rows
		}
	}
	return all
}

// The rows that a read of each title alone writes.
func TestTheRecordedRowsOfTheVolumeAreCurrent(t *testing.T) {
	type title struct {
		Library string `json:"library"`
		Folder  string `json:"folder"`
		Written int    `json:"written"`
		Removed int    `json:"removed"`
		Failed  bool   `json:"failed"`
	}
	type answer struct {
		Titles []title                     `json:"titles"`
		Rows   map[string][]map[string]any `json:"rows"`
	}
	root := recordedVolume(t)
	catalog, store := newSQLiteCatalog(t)
	var made answer
	for _, one := range []title{
		{Library: "films", Folder: "The Long Survey (1982)"}, {Library: "films", Folder: "Groups/The Nineties"},
		{Library: "films", Folder: "The Second Survey (1990) [tmdbid-1002]"}, {Library: "films", Folder: "Survey III"},
		{Library: "films", Folder: "Broken"}, {Library: "films", Folder: "Nothing Known"}, {Library: "films", Folder: "\u0130stanbul \u6771\u4eac (1953)"},
		{Library: "films", Folder: "Replaced (2010)"},
		{Library: "films", Folder: "Lost (2012)"}, {Library: "films", Folder: "No Ledger (2005)"}, {Library: "films", Folder: "Not There (1999)"},
		{Library: "shows", Folder: "The Harbour Hours"}, {Library: "shows", Folder: "Unknown Show"},
	} {
		scan := folderScan{root: filepath.Join(root, one.Library), library: "house/" + one.Library, kind: libraryKindMovies,
			ignore: ignoreSet{"Extras": true}, dialogueLanguages: []string{"en", "de"}, subgenres: []CatalogSubgenre{
				{Theme: "heist", Name: "Heists", Keywords: []string{"heist"}}, {Theme: "short", Name: "Short Films", MaxMinutes: 40},
				{Theme: "black-and-white", Name: "Black and White", Picture: pictureBlackAndWhite}}}
		if one.Library == "shows" {
			scan.kind = libraryKindSeries
		}
		var err error
		one.Written, one.Removed, _, err = rescanFolder(t.Context(), catalog, scan, filepath.Join(scan.root, one.Folder))
		one.Failed = err != nil
		made.Titles = append(made.Titles, one)
	}
	people := &walkResult{}
	readContributorStore(filepath.Join(root, "films"), "house/films", people)
	for _, person := range []string{"or/oren-tally-imdb-nm9000031", "or/oren-tally-tmdb-31", "ne/nell-quist-imdb-nm9000001"} {
		readContributorFolder(filepath.Join(root, "films"), "house/films", filepath.Join(root, "films", ".contributors", person), people)
	}
	if err := flushWalk(t.Context(), catalog, people, 1); err != nil {
		t.Fatal(err)
	}
	made.Rows = rowsOfEveryTable(t, store)
	keepRecorded(t, "walk/rows.json", made)
}

// The catalog of two libraries after every container of their Jobs, with the
// rows that no walk makes: the estimates, the places that the titles model
// found, and what the Jobs say of themselves. Another walk of the same volume
// changes none of them.
func TestTheRecordedCatalogOfAFinishedJobIsCurrent(t *testing.T) {
	root := recordedVolume(t)
	// A walk of films fails at the broken ledger of this one.
	if err := os.RemoveAll(filepath.Join(root, "films", "No Ledger (2005)")); err != nil {
		t.Fatal(err)
	}
	catalog, store := newSQLiteCatalog(t)
	walk := func() {
		for name, kind := range map[string]string{"films": libraryKindMovies, "shows": libraryKindSeries} {
			scan := &scanner{root: filepath.Join(root, name), library: "house/" + name, kind: kind, catalog: catalog, log: io.Discard,
				ignore: ignoreSet{"Extras": true}, dialogueLanguages: []string{"en", "de"}}
			if err := scan.fullWalk(t.Context()); err != nil {
				t.Fatal(err)
			}
		}
	}
	walk()
	for _, library := range []string{"house/films", "house/shows"} {
		for _, made := range []string{
			`INSERT INTO marks (library, path, ordinal, kind, start_ms, source, confidence) ` +
				`SELECT library, path, -3, 'credits-placement', 5000000, 'titles', 0.5 FROM files WHERE library = ? AND type = 'video'`,
			`INSERT INTO runs (library, worker, job, started, finished) VALUES (?, 'enrich', 'walk-1', 1700000000, 1700000001)`,
			`INSERT INTO confirmations (library, worker, job, confirmer, confirmed) VALUES (?, 'enrich', 'walk-1', 'node-1', 1700000002)`,
			`INSERT INTO tallies (library, worker, job, container, started, metric, labels, value) ` +
				`VALUES (?, 'enrich', 'walk-1', 'art', 1700000000, 'attempts', 'fact=art.poster,result=found', 1.5)`,
		} {
			if _, err := store.db.ExecContext(t.Context(), made, library); err != nil {
				t.Fatal(err)
			}
		}
		if err := deriveMarkEstimates(t.Context(), catalog, library, []string{"en"}); err != nil {
			t.Fatal(err)
		}
	}
	finished := rowsOfEveryTable(t, store)
	walk()
	if again := rowsOfEveryTable(t, store); !reflect.DeepEqual(finished, again) {
		t.Errorf("another walk changed the rows of a finished Job")
	}
	keepRecorded(t, "walk/finished.json", finished)
}

// The themes that a title is in, and why, for the signs of a title in every
// mix.
func TestTheRecordedThemesAreCurrent(t *testing.T) {
	type tag struct {
		Name  string `json:"name"`
		Class bool   `json:"class"`
	}
	type spread struct {
		Theme  string `json:"theme"`
		Lines  int    `json:"lines"`
		Tenths int    `json:"tenths"`
	}
	type theme struct {
		Theme    string       `json:"theme"`
		Name     string       `json:"name"`
		Season   bool         `json:"season"`
		Score    int          `json:"score"`
		Evidence []themePoint `json:"evidence"`
	}
	type answer struct {
		Kind     string     `json:"kind"`
		Title    string     `json:"title"`
		Plot     string     `json:"plot"`
		Tagline  string     `json:"tagline"`
		Released string     `json:"released"`
		Genres   []string   `json:"genres"`
		Tags     []tag      `json:"tags"`
		Votes    int        `json:"votes"`
		Dialogue []spread   `json:"dialogue"`
		Seconds  int64      `json:"seconds"`
		Stated   int64      `json:"stated"`
		Measured int64      `json:"measured"`
		Pictures [][3]int64 `json:"pictures"`
		Themes   []theme    `json:"themes"`
	}
	subgenres := []CatalogSubgenre{{Theme: "heist", Name: "Heists", Keywords: []string{" Heist ", "robbery film"}},
		{Theme: "short", Name: "Short Films", MaxMinutes: 40}, {Theme: "black-and-white", Name: "Black and White", Picture: pictureBlackAndWhite},
		{Theme: "noir", Name: "Noir", Keywords: []string{"film noir"}, Picture: pictureBlackAndWhite, MaxMinutes: 30}}
	texts := []string{"", "", "", "The Long Road", "A Christmas in Millbrook", "He has not been home since Christmas.", "The bar opens on New Year's Eve.",
		"The friends remember their worst Thanksgivings.", "An Easter egg hunt", "A haunted house on Halloween", "a job at the summer camp",
		"Be my Valentine", "Valentine's Day", "last summer"}
	tags := []string{"christmas", "Christmas film", "christmas tree", "halloween", "horror film", "eastern europe", "easter", "HEIST", "robbery film",
		"Film Noir", "summer", "summer vacation", "beach", "valentine's day", "thanksgiving", "new year's eve", ""}
	dates := []string{"", "1994", "1994-01-03", "2001-12-14", "1998-07-01", "1998-10-30", "1998-11-19", "2001-04-01", "1999-02-10", "1988-05-01",
		"1988-09-05", "1988-13-40", "1988-12-26T00:00:00Z"}
	genres := []string{"Action", "Adventure", "Horror", "Documentary", "Comedy", "Mystery", "Science Fiction"}
	random := recordedRandom("themes")
	answers := make([]answer, generatedCases(200))
	for at := range answers {
		one := answer{Kind: oneOf(random, "movies", "movies", "series", "episodes"), Title: oneOf(random, texts...), Plot: oneOf(random, texts...),
			Tagline: oneOf(random, texts...), Released: oneOf(random, dates...), Votes: oneOf(random, 0, 249_999, 250_000, 900_000),
			Seconds: oneOf(random, 0, int64(3599), 3600, 7200), Stated: oneOf(random, 0, int64(600), 2400, 2460, 5700),
			Measured: oneOf(random, 0, int64(760), 2459, 2460, 6000), Genres: []string{}, Tags: []tag{}, Dialogue: []spread{}, Pictures: [][3]int64{}, Themes: []theme{}}
		subject := themeSubject{kind: one.Kind, title: one.Title, plot: one.Plot, tagline: one.Tagline, released: one.Released, imdbVotes: one.Votes,
			seconds: one.Seconds, stated: one.Stated, measured: one.Measured}
		for range random.IntN(4) {
			one.Genres = append(one.Genres, oneOf(random, genres...))
		}
		subject.genres = one.Genres
		for range random.IntN(4) {
			held := tag{oneOf(random, tags...), random.IntN(2) == 0}
			one.Tags = append(one.Tags, held)
			subject.tags = append(subject.tags, themeTag{held.Name, held.Class})
		}
		for range random.IntN(3) {
			held := spread{oneOf(random, seasonThemes...).theme, oneOf(random, 2, 5, 8, 12, 30), 1 + random.IntN(10)}
			one.Dialogue = append(one.Dialogue, held)
			subject.dialogue = append(subject.dialogue, dialogueEvidence{Vocabulary: themeVocabularyVersion,
				Themes: map[string]dialogueSpread{held.Theme: {Lines: held.Lines, Tenths: held.Tenths}}})
		}
		for range random.IntN(3) {
			held := [3]int64{oneOf(random, 29, int64(30), 200), 0, oneOf(random, 0, int64(3600), 5400)}
			held[1] = held[0] * oneOf(random, 0, int64(79), 80, 100) / 100
			one.Pictures = append(one.Pictures, held)
			subject.pictures = append(subject.pictures, pictureEvidence{int(held[0]), int(held[1]), held[2]})
		}
		for _, row := range scoreThemes(subject, subgenres) {
			one.Themes = append(one.Themes, theme{row.Theme, row.Name, row.Season, row.Score, row.Evidence})
		}
		answers[at] = one
	}
	keepCases(t, "themes/scores.jsonl", answers)
}
