package main

// What these tests prove: the answers in programs/testdata/trailers.json are
// those of this program: what the name of a video says, how sure a trailer is,
// which trailers a title keeps, which file is pulled, and what each provider's
// answer becomes. RECORD=1 writes the file.

import (
	"fmt"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"testing/synctest"
	"time"
)

var recordedVideoNames = []string{
	"KESTREL: PART THREE (2026) - IMAX Trailer [4K Ultra HD]", "KESTREL: PART THREE (2026) - Official Trailer [Full HD]",
	"Won't Stay (1999) TV Spot [HD 1080p]", "Salt & Smoke (2011) (2024) Teaser [720p]", "Salt and Smoke Trailer Song", "Clip",
	"(2020)", "", "  ", "No Year Trailer", "Year (20260) Trailer", "Year(1984)Teaser[sd]", "[HD][4K]", "[none] [480p]", "[", "[]", "[[4k]]",
	"Trailer (2019) Music Video", "TEASER TRAILER", "Spot the Dog (2003)", "Ünïcode Straße (2001) Trailer", "İstanbul (1999) trailer",
	"ΟΔΟΣ (1970) clip", "東京 (1953) 予告編 [1080P]", "٣ numbers (٢٠٠١)", "x² ½ Ⅷ", "a/b\\c:d*e?f\"g<h>i|j", "...hidden", ". .", "- - -", "a\tb\nc",
	"A very long name that goes on and on, with a comma, until it has more than eighty characters in it", strings.Repeat("é.", 60),
	strings.Repeat("a", 79) + " b", "emoji 🎬 trailer", "ca\u0301fe\u0301", "a\u00a0b", "a\u2003b", "e\u200db",
	"Tom Weeks' \"LATE HARBOR CALL\" movie trailer (1940)", "Grey Morning Parade |1968| WebRip US (HD 1080p)", "Late Harbor Call trailer",
	"Movietrailers and Trailers 4k", "\"\" (1940", "A | B (1940)", "Grey [HD] Morning [x Parade", "HD Théâtrical éofficial official_hd", "(1940|", "|1940) rest",
}

type recordedTrailer struct {
	Provider   string `json:"provider"`
	Key        string `json:"key"`
	Site       string `json:"site"`
	URL        string `json:"url"`
	Name       string `json:"name"`
	Kind       string `json:"kind"`
	Language   string `json:"language"`
	Official   bool   `json:"official"`
	Published  string `json:"published"`
	Resolution int    `json:"resolution"`
	Score      int    `json:"score"`
	Reason     string `json:"reason"`
}

func recordedTrailers(entries []trailerEntry) []recordedTrailer {
	held := []recordedTrailer{}
	for _, entry := range entries {
		held = append(held, recordedTrailer{entry.Provider, entry.Key, entry.Site, entry.URL, entry.Name, entry.Kind,
			entry.Language, entry.Official, entry.Published, entry.Resolution, entry.Score, entry.Reason})
	}
	return held
}

func recordedNamesOfVideos() any {
	type name struct {
		Name, Title, Kind, Folded, File, ArchiveTitle, ArchiveKind string
		Year, Height, ArchiveYear                                  int
	}
	names := []name{}
	for _, text := range recordedVideoNames {
		parsed := parseTrailerName(text)
		kind, _ := archiveDocKind(text)
		names = append(names, name{Name: text, Title: parsed.title, Kind: parsed.kind, Year: parsed.year,
			Folded: foldTitle(text), File: safeTrailerName(text), Height: trailerNameResolution(text),
			ArchiveTitle: foldTitle(archiveDocTitle(text)), ArchiveKind: kind, ArchiveYear: archiveDocYear(archiveDoc{Title: text})})
	}
	return names
}

func recordedScores() any {
	type score struct {
		Match, Kind, Language string
		Unofficial            bool
		Score                 int
		Reason                string
	}
	scores := []score{}
	matches := []struct {
		name  string
		match trailerMatch
	}{{"id", trailerMatch{keyed: true}}, {"year", trailerMatch{title: true, year: true, yearKnown: true}},
		{"name", trailerMatch{title: true}}, {"other year", trailerMatch{title: true, yearKnown: true}}, {"other", trailerMatch{year: true}}}
	for _, one := range matches {
		for _, kind := range []string{trailerKindTrailer, trailerKindTeaser, trailerKindSpot, trailerKindClip, trailerKindOther} {
			for _, language := range []string{"", "en", "EN-gb", "fr"} {
				for _, unofficial := range []bool{false, true} {
					entry := trailerEntry{Provider: providerBlockTMDb, Kind: kind, Language: language, Official: !unofficial}
					worth, reason := scoreTrailer(entry, one.match, []string{"de", "en-US"})
					scores = append(scores, score{one.name, kind, language, unofficial, worth, reason})
				}
			}
		}
	}
	return scores
}

// A list of trailers that is the same each time: many with one name, with one
// score, and without a day.
func recordedList(seed, length int) []trailerEntry {
	entries := []trailerEntry{}
	state := uint32(seed)
	next := func(below uint32) int {
		state = state*1103515245 + 12345
		return int(state >> 16 % below)
	}
	for at := range length {
		entries = append(entries, trailerEntry{
			Provider: []string{"tmdb", "peertube", "archive"}[next(3)], Key: fmt.Sprintf("k%02d", (at*7)%length),
			Site: []string{"youtube", "peertube", "archive"}[next(3)], Name: []string{"One", "one!", "Two", "Three", "Four", "Five", "Six", "Seven"}[next(8)],
			Published: []string{"", "2001-02-03", "2001-02-04", "1999-12-31"}[next(4)], Resolution: []int{0, 480, 1080}[next(3)],
			Score: []int{60, 90, 90, 100}[next(4)]})
	}
	return entries
}

func recordedLists() any {
	type list struct {
		Entries, Kept []recordedTrailer
		Pulled        string
	}
	lists := []list{}
	for seed := range 12 {
		entries := recordedList(seed+1, 4+seed*3)
		rows := []trailerRow{}
		for _, entry := range entries {
			rows = append(rows, trailerRow{Key: entry.Key, Site: entry.Site, Score: entry.Score, Resolution: entry.Resolution, Published: entry.Published})
		}
		row, _ := pickTrailerRow(rows, map[string]trailerSource{"archive": {}, "peertube": {}})
		lists = append(lists, list{recordedTrailers(entries), recordedTrailers(sortedTrailers(trimTrailers(entries))), row.Key})
	}
	return lists
}

func recordedFilePicks() any {
	type pick struct {
		Files    [][2]int64
		Ceilings map[string]int
	}
	picks := []pick{}
	for _, files := range [][][2]int64{{}, {{480, 1}, {1080, 2}, {720, 3}}, {{2160, 1}, {1440, 2}}, {{0, 0}, {2160, 5}}, {{1080, 1}, {1080, 2}},
		{{2160, 1}, {2160, 2}}, {{1080, trailerPullLimit + 1}, {480, trailerPullLimit}}, {{1080, trailerPullLimit + 1}}, {{1080, -5}, {0, 0}}} {
		held := pick{Files: files, Ceilings: map[string]int{}}
		if files == nil {
			held.Files = [][2]int64{}
		}
		for _, ceiling := range []int{480, 800, 1080, 2160} {
			list := []trailerFile{}
			for at, file := range files {
				list = append(list, trailerFile{URL: fmt.Sprint(at), Height: int(file[0]), Size: file[1]})
			}
			at := -1
			if file, chosen := pickTrailerFile(list, ceiling); chosen {
				_, _ = fmt.Sscan(file.URL, &at)
			}
			held.Ceilings[fmt.Sprint(ceiling)] = at
		}
		picks = append(picks, held)
	}
	return picks
}

// A server of answers, by the path of the request. It keeps the addresses.
type recordedServer struct {
	t       *testing.T
	answers map[string]string
	mutex   sync.Mutex
	asked   []string
}

func (s *recordedServer) RoundTrip(request *http.Request) (*http.Response, error) {
	s.mutex.Lock()
	defer s.mutex.Unlock()
	s.asked = append(s.asked, request.URL.String())
	status, body := http.StatusNotFound, "no such page"
	if name, held := s.answers[request.URL.Path]; held {
		read, err := os.ReadFile(filepath.Join("programs", "testdata", name))
		if err != nil {
			s.t.Fatal(err)
		}
		status, body = http.StatusOK, string(read)
	}
	return &http.Response{StatusCode: status, Header: http.Header{}, Body: io.NopCloser(strings.NewReader(body)), Request: request}, nil
}

func TestTheRecordedTrailersAreCurrent(t *testing.T) {
	type answer struct {
		Provider, Title, Kind string
		Year                  int
		TMDb                  string
		Asked                 []string
		Answers               map[string]string
		Trailers              []recordedTrailer
		Error                 string
	}
	type files struct {
		Site    string
		Asked   []string
		Answers map[string]string
		Files   []trailerFile
	}
	recorded := struct {
		Names, Scores, Lists, FilePicks any
		Answers                         []answer
		Files                           []files
	}{Names: recordedNamesOfVideos(), Scores: recordedScores(), Lists: recordedLists(), FilePicks: recordedFilePicks()}

	search, metadata := archiveSearchPath, archiveMetadataPath
	asks := []struct {
		provider string
		answers  map[string]string
		title    trailerTitle
	}{
		{"tmdb", map[string]string{"/3/movie/1001/videos": "tmdb-videos-movie.json"}, trailerTitle{kind: libraryKindMovies, ids: providerIDs{"tmdb": "1001"}}},
		{"tmdb", map[string]string{"/3/tv/1001/videos": "tmdb-videos-movie.json"}, trailerTitle{kind: libraryKindSeries, ids: providerIDs{"tmdb": "1001"}}},
		{"tmdb", nil, trailerTitle{kind: libraryKindMovies, ids: providerIDs{"tmdb": "1001"}}},
		{"tmdb", nil, trailerTitle{kind: libraryKindMovies, ids: providerIDs{"tmdb": "tt1"}}},
		{"tmdb", nil, trailerTitle{kind: libraryKindMovies}},
		{"peertube", map[string]string{peertubeSearchPath: "peertube-search.json"}, trailerTitle{title: "Kestrel - Part Three", year: 2026}},
		{"peertube", map[string]string{peertubeSearchPath: "peertube-search.json"}, trailerTitle{title: "Kestrel & Part \"Three\"", year: 2026}},
		{"peertube", nil, trailerTitle{title: "Kestrel - Part Three", year: 2026}},
		{"peertube", nil, trailerTitle{}},
		{"archive", map[string]string{search: "archive-search.json", metadata + "trailer_item_71": "archive-item-trailer.json"},
			trailerTitle{title: "Late Harbor Call", year: 1940}},
		{"archive", map[string]string{search: "archive-search.json"}, trailerTitle{title: "Late Harbor Call", year: 1940}},
		{"archive", map[string]string{search: "archive-search-odd.json", metadata + "a_long_name": "archive-item-film.json",
			metadata + "bare_name": "archive-item-odd.json"}, trailerTitle{title: "Grey Morning \"Parade\"", year: 1968}},
		{"archive", map[string]string{search: "archive-search-odd.json"}, trailerTitle{title: "Grey Morning Parade"}},
		{"archive", nil, trailerTitle{title: "Late Harbor Call", year: 1940}},
		{"archive", nil, trailerTitle{}},
	}
	builds := map[string]func(http.RoundTripper) trailerAnswerer{}
	for name, build := range trailerAnswerers {
		base := "https://" + name + ".example.org"
		builds[name] = func(transport http.RoundTripper) trailerAnswerer { return build(base, "", transport, nil) }
	}
	for _, ask := range asks {
		synctest.Test(t, func(t *testing.T) {
			server := &recordedServer{t: t, answers: map[string]string{}}
			for path, name := range ask.answers {
				server.answers[path] = filepath.Join("trailers", name)
			}
			ask.title.languages = []string{"en"}
			entries, err := builds[ask.provider](server).trailers(t.Context(), ask.title)
			held := answer{Provider: ask.provider, Title: ask.title.title, Kind: ask.title.kind, Year: ask.title.year,
				TMDb: ask.title.ids["tmdb"], Answers: server.answers, Asked: append([]string{}, server.asked...), Trailers: recordedTrailers(entries)}
			if err != nil {
				held.Error = err.Error()
			}
			// The metadata of several items is asked for at once.
			if ask.provider == "archive" && len(held.Asked) > 1 {
				rest := held.Asked[1:]
				for at := range rest {
					for other := at + 1; other < len(rest); other++ {
						if rest[other] < rest[at] {
							rest[at], rest[other] = rest[other], rest[at]
						}
					}
				}
			}
			recorded.Answers = append(recorded.Answers, held)
			time.Sleep(time.Hour)
		})
	}
	for _, ask := range []struct{ site, name string }{{"archive", "archive-item-trailer.json"}, {"archive", "archive-item-odd.json"},
		{"peertube", "peertube-video-files.json"}, {"peertube", "peertube-video-hls.json"}} {
		synctest.Test(t, func(t *testing.T) {
			path := map[string]string{"archive": metadata, "peertube": peertubeVideoPath}[ask.site] + "one"
			server := &recordedServer{t: t, answers: map[string]string{path: filepath.Join("trailers", ask.name)}}
			source := trailerFetchers[ask.site].build("https://"+ask.site+".example.org", "", server, nil)
			list, err := source.fetcher.files(t.Context(), trailerRow{Key: "one"})
			if err != nil {
				t.Fatal(err)
			}
			recorded.Files = append(recorded.Files, files{ask.site, server.asked, server.answers, list})
		})
	}
	keepRecorded(t, "trailers.json", recorded)
}
