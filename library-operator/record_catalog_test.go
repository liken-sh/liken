package main

// What these tests prove: the answers in programs/testdata/catalog are those
// of this program. The program in programs/ has to give the same ones, and its
// own tests read the files. RECORD=1 writes them.

import (
	"bytes"
	"encoding/json"
	"os"
	"path/filepath"
	"testing"
	"time"
)

// keepRecorded compares an answer with its file under programs/testdata, or
// writes the file.
func keepRecorded(t *testing.T, name string, answer any) {
	t.Helper()
	var made bytes.Buffer
	encoder := json.NewEncoder(&made)
	encoder.SetEscapeHTML(false)
	encoder.SetIndent("", "  ")
	if err := encoder.Encode(answer); err != nil {
		t.Fatal(err)
	}
	path := filepath.Join("programs", "testdata", filepath.FromSlash(name))
	if os.Getenv("RECORD") != "" {
		if err := os.WriteFile(path, made.Bytes(), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	held, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	if !bytes.Equal(held, made.Bytes()) {
		t.Errorf("%s is not what this program answers. RECORD=1 writes it again.", path)
	}
}

// Names of folders and files as tools and people write them. The last ones
// are where languages differ about letters: İ has a lower-case form of two
// characters in Unicode's full mapping, and the last Σ of a word has one of
// its own.
var recordedNames = []string{
	"The Long Survey (1982)", "The Long Survey [1982]", "The.Long.Survey.1982.1080p.BluRay.x264-GROUP.mkv",
	"the_long_survey_1982_720p.mp4", "2001 A Space Survey (1968)", "1984", "1984 (1984)", "1984.1956.1080p.mkv",
	"Half-Light.2019.WEB-DL.mkv", "Half-Light 2019 x265-GRP", "The Long Survey (1982) [tmdbid-1001]",
	"The Long Survey [IMDBid-tt9001001] [tmdbid-1001] [TMDBID-1002] (1982)", "[tvdbid-800001]", "[tmdbid-]", "[tmdbid-a b]",
	"(1982)", "", " ", "...", ".mkv", "a.MKV", "a.Mp4", "No Year", "No.Year.PROPER.mkv", "Year (198)", "Year (19820)",
	"Year (1700)", "Year.1700.mkv", "Year.2100.mkv", "Year 2099", "Two Years 1950 1960", "x264", "Web", "The Web 2010",
	"A Quiet Harbor", "a quiet harbor", "An Hour", "THE END", "The", "The ", "Theory", "A", "Ana",
	"Season 1", "season 02", "SEASON 003", "Season  4", "Season1", "Season 1 Extras", "Specials", " specials ", "Season x",
	"Season 99999999999999999999", "Show.S01E02.mkv", "Show s1e2", "Show S01.E02", "Show S01-E02", "Show S01_E02", "Show S01 E02",
	"Show s04e10-e11", "Show s04e10-11", "Show s04e10e11", "Show s04e10 e11", "Show s01e05-1080p", "Show s01e05-108", "Show s01e05-06.mkv",
	"Show s01e05-08", "Show s01e05-09", "Show s01e05-05", "Show s01e05-04", "Show s01e05-06a", "Show s01e05-06\u00e9", "Show 2x05", "Show 12x345", "Show 1920x1080",
	"Show s1000e1", "Show s001e0001", "Show.2160p.mkv", "Show 4K", "Show 1080i", "Show 480p", "Show 1080P",
	"Ça va (2003)", "Ærø Œuvre ß ŉ", "Łódź 1999", "Café & Bar", "Ñandú", "naïve-Élan", "Ÿ", "Đ ð þ", "e\u0301clair",
	"東京の夜 (1953)", "東京の夜", "夜 (1953)", "Ночь 1970", "Ночь", "ليل (1970)", "Ελληνικός Δρόμος", "ΟΔΟΣ", "Οδός",
	"İstanbul (1999)", "İ", "I ı İ i", "ıssız", "DIŞ", "ＦＵＬＬ ＷＩＤＴＨ ２００１", "٢٠٠١", "Season ٢", "s٠١e٠٢",
	"Kelvin \u212a (1990)", "S\u017fong \u017f01e02", "\u1e9e", "\u01c5", "\U00010400", "a\u00a0b\u2003c", "a\u200bb", "tab\tand\nline", "emoji 🎬 1990",
}

func TestTheRecordedNamesAreCurrent(t *testing.T) {
	type answer struct {
		Name      string            `json:"name"`
		Title     string            `json:"title"`
		Year      int               `json:"year"`
		IDs       map[string]string `json:"ids"`
		Season    *int              `json:"season"`
		Marked    *int              `json:"markedSeason"`
		Episodes  []int             `json:"episodes"`
		Width     int               `json:"width"`
		Height    int               `json:"height"`
		Container string            `json:"container"`
		SortKey   string            `json:"sortKey"`
		Slug      string            `json:"slug"`
		SlugYear  string            `json:"slugOf1982"`
		FolderKey string            `json:"folderKey"`
	}
	answers := make([]answer, 0, len(recordedNames))
	for _, name := range recordedNames {
		made := answer{Name: name, IDs: parseProviderIDs(name), Container: containerFromExtension(name),
			SortKey: sortKey(name), Slug: slug(name, 0), SlugYear: slug(name, 1982), FolderKey: folderKey(name)}
		made.Title, made.Year = parseReleaseName(name)
		if season, ok := parseSeasonFolder(name); ok {
			made.Season = &season
		}
		if season, episodes, ok := parseEpisodeMarker(name); ok {
			made.Marked, made.Episodes = &season, episodes
		}
		made.Width, made.Height = resolutionFromName(name)
		answers = append(answers, made)
	}
	keepRecorded(t, "names/names.json", answers)
}

func TestTheRecordedIDsAreCurrent(t *testing.T) {
	type answer struct {
		Scope   string            `json:"scope"`
		IDs     map[string]string `json:"ids"`
		Folder  string            `json:"folder"`
		ID      string            `json:"id"`
		Episode string            `json:"episode"`
		Aliases [][2]string       `json:"aliases"`
	}
	answers := []answer{}
	for _, scope := range []string{scopeMovie, scopeSeries, scopeEpisode} {
		for _, ids := range []map[string]string{nil, {"tmdb": "1001"}, {"imdb": "tt9001001"}, {"tvdb": "800001"}, {"tmdb": ""},
			{"tmdb": "1001", "imdb": "tt9001001", "tvdb": "800001", "other": "1"}} {
			for _, folder := range []string{"", "the-long-survey-1982"} {
				made := answer{Scope: scope, IDs: ids, Folder: folder, ID: itemID(scope, ids, folder), Aliases: [][2]string{}}
				made.Episode = episodeID(made.ID, 2, 105)
				for _, alias := range aliasRowsForItem("films", scope, ids, folder, made.ID) {
					made.Aliases = append(made.Aliases, [2]string{alias.Alias, alias.Source})
				}
				answers = append(answers, made)
			}
		}
	}
	keepRecorded(t, "catalog/ids.json", answers)
}

func TestTheRecordedGapQueriesAreCurrent(t *testing.T) {
	type answer struct {
		SQL    string   `json:"sql"`
		Params []any    `json:"params"`
		Tables []string `json:"tables"`
	}
	now := time.Date(2026, 3, 1, 23, 30, 0, 0, time.FixedZone("", -5*3600))
	reopen := reopenTime{refresh: now.Add(-time.Hour), retry: now.Add(time.Hour)}
	answers := map[string]answer{}
	for fact, query := range gapQueries {
		answers[fact] = answer{SQL: query, Params: gapParams(fact, "films", now, reopen), Tables: gapTables([]string{fact})}
	}
	keepRecorded(t, "catalog/gaps.json", answers)
}
