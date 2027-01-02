package main

// What these tests prove: the answers in programs/testdata/art.json are those
// of this program: the name of each picture, what each provider's answer
// becomes, and which picture is chosen. RECORD=1 writes the file.

import (
	"maps"
	"path/filepath"
	"testing"
	"testing/synctest"
	"time"
)

func TestTheRecordedArtIsCurrent(t *testing.T) {
	type show struct {
		ID     string
		Season int
	}
	type candidate struct {
		URL, Language string
		Votes         float64
	}
	type ask struct {
		Provider, Fact, Kind, TMDb string
		Season, Episode            int
		IDs                        map[string]string
		Shows                      map[string]show
		// The file that answers each path.
		Answers    map[string]string
		Asked      []string
		Candidates []candidate
		Chosen     string
		Error      string
	}
	type name struct {
		Fact, Key, File string
		Season          int
	}
	recorded := struct {
		Names []name
		Asks  []ask
	}{}
	for _, fact := range artFactNames {
		for _, gap := range []artGap{{key: "x/y.jpg"}, {key: "x/Season 1/The.Long.Ward.S01E02.mkv", season: 1}, {key: "x/no ending", season: 12}, {key: "x/.a", season: 123}} {
			recorded.Names = append(recorded.Names, name{fact, gap.key, artTypes[fact].fileFor(gap), gap.season})
		}
	}

	movies, series := libraryKindMovies, libraryKindSeries
	film := map[string]string{"/v3/movies/1002": "fanart-movie.json"}
	ward := map[string]string{"/v3/tv/800002": "fanart-series.json"}
	images := func(paths ...string) map[string]string {
		answers := map[string]string{"/3/configuration": "tmdb-configuration.json"}
		for _, path := range paths {
			answers[path] = "tmdb-images.json"
		}
		return answers
	}
	maze := map[string]string{"/lookup/shows": "tvmaze-show.json", "/shows/77/images": "tvmaze-images.json"}
	var asks []ask
	for _, fact := range artFactNames {
		asks = append(asks,
			ask{Provider: "fanart", Fact: fact, Kind: movies, TMDb: "1002", Answers: film},
			ask{Provider: "fanart", Fact: fact, Kind: series, TMDb: "1002", Season: 2, IDs: map[string]string{"tvdb": " 800002 "}, Answers: ward},
			ask{Provider: "tmdb", Fact: fact, Kind: movies, TMDb: "1002", Answers: images("/3/movie/1002/images")},
			ask{Provider: "tmdb", Fact: fact, Kind: series, TMDb: "1002", Season: 2, Episode: 3,
				Answers: images("/3/tv/1002/images", "/3/tv/1002/season/2/images", "/3/tv/1002/season/2/episode/3/images")},
			ask{Provider: "tvmaze", Fact: fact, Kind: movies, IDs: map[string]string{"imdb": "tt9001002"}, Answers: maze},
			ask{Provider: "tvmaze", Fact: fact, Kind: series, IDs: map[string]string{"imdb": "tt9001002", "tvdb": "800002"}, Answers: maze})
	}
	mapped := map[string]show{"tmdb": {"2001", 1}, "tvdb": {"800009", 4}}
	asks = append(asks,
		ask{Provider: "fanart", Fact: factPoster, Kind: movies, IDs: map[string]string{"tmdb": " ", "imdb": "tt9001002"}},
		ask{Provider: "fanart", Fact: factPoster, Kind: movies},
		ask{Provider: "fanart", Fact: factPoster, Kind: series, TMDb: "1002"},
		ask{Provider: "fanart", Fact: factSeasonPoster, Kind: series, Season: 1, IDs: map[string]string{"tvdb": "800002"}, Shows: mapped,
			Answers: map[string]string{"/v3/tv/800009": "fanart-series.json"}},
		ask{Provider: "fanart", Fact: factSeasonPoster, Kind: series, Season: 0, IDs: map[string]string{"tvdb": "800002"}, Answers: ward},
		ask{Provider: "tmdb", Fact: factSeasonPoster, Kind: series, TMDb: "1002", Season: 2, Shows: mapped, Answers: images("/3/tv/2001/season/1/images")},
		ask{Provider: "tmdb", Fact: factEpisodeThumb, Kind: series, TMDb: "1002", Season: 2, Episode: 5, Shows: mapped,
			Answers: images("/3/tv/2001/season/1/episode/5/images")},
		ask{Provider: "tmdb", Fact: factPoster, Kind: movies, TMDb: "1002", Answers: map[string]string{"/3/movie/1002/images": "tmdb-no-images.json"}},
		ask{Provider: "tmdb", Fact: factPoster, Kind: movies, TMDb: "1002"},
		ask{Provider: "tmdb", Fact: factPoster, Kind: movies, TMDb: "1002", Answers: map[string]string{"/3/movie/1002/images": "tmdb-images.json"}},
		ask{Provider: "tmdb", Fact: factPoster, Kind: movies, TMDb: "1002",
			Answers: map[string]string{"/3/movie/1002/images": "tmdb-images.json", "/3/configuration": "tmdb-no-host.json"}},
		ask{Provider: "tvmaze", Fact: factPoster, Kind: series, IDs: map[string]string{"imdb": "tt9001002", "tvdb": "800002"}},
		ask{Provider: "tvmaze", Fact: factPoster, Kind: series, IDs: map[string]string{"tvdb": "800002"}, Answers: map[string]string{"/lookup/shows": "tvmaze-show.json"}},
		ask{Provider: "tvmaze", Fact: factPoster, Kind: series, IDs: map[string]string{"tvdb": "800002"}, Answers: map[string]string{"/lookup/shows": "tvmaze-no-show.json"}},
		ask{Provider: "tvmaze", Fact: factPoster, Kind: series})

	for _, one := range asks {
		synctest.Test(t, func(t *testing.T) {
			server := &recordedServer{t: t, answers: map[string]string{}}
			for path, file := range one.Answers {
				server.answers[path] = filepath.Join("art", file)
			}
			answerer := artAnswerers[one.Provider]("https://"+one.Provider+".example.org", "", server, nil)
			gap := artGap{key: "x/y.jpg", tmdb: one.TMDb, season: one.Season, episode: one.Episode, shows: seasonShows{}}
			for provider, held := range one.Shows {
				gap.shows[provider] = showRef{id: held.ID, season: held.Season}
			}
			candidates, err := answerer.candidates(t.Context(), one.Fact, gap, titleRef{kind: one.Kind, ids: one.IDs})
			if err != nil {
				one.Error = err.Error()
			}
			one.Candidates = []candidate{}
			for _, held := range candidates {
				one.Candidates = append(one.Candidates, candidate{held.URL, held.Language, held.Votes})
			}
			chosen, _ := chooseArt(candidates, artTypes[one.Fact].languages(artLanguage))
			one.Chosen = chosen.URL
			one.Asked = append([]string{}, server.asked...)
			one.Answers = maps.Clone(server.answers)
			if one.IDs == nil {
				one.IDs = map[string]string{}
			}
			if one.Shows == nil {
				one.Shows = map[string]show{}
			}
			recorded.Asks = append(recorded.Asks, one)
			time.Sleep(time.Hour)
		})
	}
	keepRecorded(t, "art.json", recorded)
}
