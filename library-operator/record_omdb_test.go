package main

// What this test proves: the answers in programs/testdata/omdb are those of
// this program. RECORD=1 writes them.

import (
	"encoding/json"
	"io"
	"net/http"
	"strings"
	"testing"
	"testing/synctest"
)

// What a fact gets from one answer, with the fields that OMDb can fill.
type recordedOMDbAnswer struct {
	Held          bool     `json:"held"`
	Plot          string   `json:"plot"`
	Genres        []string `json:"genres"`
	Premiered     string   `json:"premiered"`
	Runtime       int      `json:"runtime"`
	Certification string   `json:"certification"`
	Rating        *float64 `json:"rating"`
	Votes         int      `json:"votes"`
}

func TestTheRecordedOMDbAnswersAreCurrent(t *testing.T) {
	type answer struct {
		Body  string                        `json:"body"`
		Found bool                          `json:"found"`
		Facts map[string]recordedOMDbAnswer `json:"facts"`
	}
	bodies := []string{
		`{"Title":"Winter Harbour","Year":"2011","Rated":"PG-13","Released":"06 May 2011","Runtime":"101 min","Genre":"Drama, Mystery & Suspense",
		"Plot":"A keeper watches the ice.\n\nTwice.","Ratings":[{"Source":"Internet Movie Database","Value":"7.9/10"},{"Source":"Rotten Tomatoes","Value":"91%"},
		{"Source":"Metacritic","Value":"76/100"}],"Metascore":"77","imdbRating":"8.0","imdbVotes":"1,234,567","Response":"True"}`,
		`{"Rated":"N/A","Released":"N/A","Runtime":"N/A","Genre":"N/A","Plot":"N/A","Ratings":[],"Metascore":"N/A","imdbRating":"N/A","imdbVotes":"N/A","Response":"True"}`,
		`{"Rated":" n/a ","Released":"6 May 2011","Runtime":"101","Genre":" Drama ,, N/A ","Plot":" n/a ","Ratings":null,"Response":"true"}`,
		`{"Rated":"Not Rated","Released":"06 may 2011","Runtime":" 101min ","Genre":"Drama","Plot":" x ","Response":"True"}`,
		`{"Rated":"UNRATED","Released":"31 Feb 2011","Runtime":"1 h 41 min","Response":"True"}`,
		`{"Rated":"Unrated ","Released":"2011-05-06","Runtime":"-5 min","Response":"True"}`,
		`{"Released":"29 Feb 2012","Runtime":"0 min","Response":"True"}`,
		`{"Released":"006 May 2011","Runtime":"1,001 min","Response":"True"}`,
		`{"Released":"06  May 2011","Runtime":"101 mins","Response":"True"}`,
		`{"Released":"06 June 2011","Runtime":"101 MIN","Response":"True"}`,
		`{"Released":"06 May 11","Response":"True"}`,
		`{"Released":"32 May 2011","Response":"True"}`,
		`{"Released":"0 May 2011","Response":"True"}`,
		`{"Released":"06 May 2011 ","Runtime":"+7 min","Response":"True"}`,
		`{"imdbRating":"N/A","Ratings":[{"Source":"Internet Movie Database","Value":"6.5/10"}],"imdbVotes":"12","Metascore":"0","Response":"True"}`,
		`{"imdbRating":"0.0","Ratings":[{"Source":"Metacritic","Value":"55/100"},{"Source":"Metacritic","Value":"56/100"},{"Source":"Rotten Tomatoes","Value":" 8 % "}],"Response":"True"}`,
		`{"imdbRating":"-1","Ratings":[{"Source":"rotten tomatoes","Value":"91%"}],"imdbVotes":"-5","Metascore":"7e1","Response":"True"}`,
		`{"imdbRating":"1e999","Metascore":"x","imdbVotes":"1.5","Response":"True"}`,
		`{"imdbRating":"8,0","Metascore":"/100","imdbVotes":"1 000","Ratings":[{"Source":"Rotten Tomatoes","Value":"91%%"}],"Response":"True"}`,
		`{"Title":"Winter Harbour","Plot":"x","Response":"False","Error":"Movie not found!"}`,
		`{"Title":"Winter Harbour","Plot":"x","Response":"false"}`,
		`{"Title":"Winter Harbour","Plot":"x"}`,
		`{"Plot":null,"Response":"True"}`,
	}
	answers := make([]answer, 0, len(bodies))
	for _, body := range bodies {
		var title omdbTitle
		if err := json.Unmarshal([]byte(body), &title); err != nil {
			t.Fatal(err)
		}
		made := answer{Body: body, Found: title.found(), Facts: map[string]recordedOMDbAnswer{}}
		for _, fact := range nfoFacts {
			if !blockServes(providerBlockOMDb, fact) {
				continue
			}
			given := omdbAnswerOf(fact, title)
			held := recordedOMDbAnswer{Held: answersFact(fact, given), Plot: given.Plot, Genres: given.Genres,
				Premiered: given.Premiered, Runtime: given.RuntimeMinutes, Certification: given.Certification}
			if given.Rating != nil {
				held.Rating, held.Votes = &given.Rating.Value, given.Rating.Votes
			}
			made.Facts[fact] = held
		}
		answers = append(answers, made)
	}
	keepRecorded(t, "omdb/answers.json", answers)
}

type omdbStep struct {
	Status int    `json:"status"`
	Body   string `json:"body"`
}

type omdbRun struct {
	// The fact and the IMDb id of each ask, in order.
	Asks [][2]string `json:"asks"`
	// What the server answers, in order.
	Answers  []omdbStep `json:"answers"`
	Requests []string   `json:"requests"`
	Results  []string   `json:"results"`
}

// What the line of the providers does with a run of answers: the requests that
// go out, and what each title gets.
func TestTheRecordedOMDbRunsAreCurrent(t *testing.T) {
	found := `{"Plot":"x","Rated":"PG","imdbRating":"7.9","Response":"True"}`
	runs := []omdbRun{
		{Asks: [][2]string{{factOverview, "tt1"}, {factCertification, "tt1"}, {factCredits, "tt1"}, {factRatingIMDb, " tt1 "},
			{factRatingMetacritic, "tt1"}, {factOverview, ""}, {factOverview, "tt 2&i=3"}},
			Answers: []omdbStep{{200, found}, {200, found}}},
		{Asks: [][2]string{{factOverview, "tt1"}, {factCertification, "tt1"}, {factOverview, "tt2"}},
			Answers: []omdbStep{{200, `{"Response":"False","Error":"Incorrect IMDb ID."}`}, {200, found}}},
		{Asks: [][2]string{{factOverview, "tt1"}, {factOverview, "tt2"}, {factCertification, "tt1"}},
			Answers: []omdbStep{{401, `{"Response":"False","Error":"Request limit reached!"}`}}},
		{Asks: [][2]string{{factOverview, "tt1"}, {factOverview, "tt2"}, {factOverview, "tt3"}},
			Answers: []omdbStep{{401, `{"Response":"False","Error":"Invalid API key!"}`}, {200, found}, {401, `{"Error":"Invalid API key!"}`}}},
		{Asks: [][2]string{{factOverview, "tt1"}, {factOverview, "tt1"}, {factOverview, "tt1"}, {factOverview, "tt1"}},
			Answers: []omdbStep{{500, "down"}, {404, ""}, {200, "<html>"}, {200, found}}},
	}
	synctest.Test(t, func(t *testing.T) { runOMDb(t, runs) })
	keepRecorded(t, "omdb/runs.json", runs)
}

func runOMDb(t *testing.T, runs []omdbRun) {
	for at := range runs {
		one := &runs[at]
		one.Requests, one.Results = []string{}, []string{}
		client := newOMDbClient(omdbAPIBase, "s3cret", roundTrips(func(request *http.Request) (*http.Response, error) {
			next := one.Answers[len(one.Requests)]
			one.Requests = append(one.Requests, strings.ReplaceAll(request.URL.RequestURI(), "s3cret", "KEY"))
			return &http.Response{StatusCode: next.Status, Header: http.Header{}, Request: request,
				Body: io.NopCloser(strings.NewReader(next.Body))}, nil
		}))
		line := lineOf(newOMDbAnswerer(client))
		for _, ask := range one.Asks {
			answers, spent, err := line.ask(t.Context(), ask[0], titleRef{kind: libraryKindMovies, ids: providerIDs{"imdb": ask[1]}})
			result := "nothing"
			switch {
			case err != nil:
				result = "error"
			case len(answers) > 0:
				result = "found"
			case spent:
				result = "spent"
			}
			one.Results = append(one.Results, result)
		}
	}
}

type roundTrips func(*http.Request) (*http.Response, error)

func (r roundTrips) RoundTrip(request *http.Request) (*http.Response, error) { return r(request) }
