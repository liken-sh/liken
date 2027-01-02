package main

// What this test proves: the answers in programs/testdata/nfofacts/answers.json
// are those of this program. Each case is one fact of one title, what the
// provider's server answers to each path, and what the fact gets from it.
// RECORD=1 writes them.

import (
	"errors"
	"io"
	"net/http"
	"strings"
	"testing"
	"testing/synctest"
)

type recordedReply struct {
	Status int    `json:"status"`
	Body   string `json:"body"`
}

type recordedQuestion struct {
	Block   string                   `json:"block"`
	Kind    string                   `json:"kind"`
	Fact    string                   `json:"fact"`
	IDs     providerIDs              `json:"ids"`
	Replies map[string]recordedReply `json:"replies"`
	// The paths with their queries, without a key.
	Requests []string       `json:"requests"`
	Result   string         `json:"result"`
	Answer   *recordedGiven `json:"answer,omitempty"`
	Billing  []billedPerson `json:"billing,omitempty"`
}

func (q *recordedQuestion) RoundTrip(request *http.Request) (*http.Response, error) {
	query := request.URL.Query()
	query.Del("apikey")
	path := request.URL.Path
	if len(query) > 0 {
		path += "?" + query.Encode()
	}
	q.Requests = append(q.Requests, path)
	reply, held := q.Replies[path]
	if !held {
		reply = recordedReply{Status: 404, Body: "{}"}
	}
	return &http.Response{StatusCode: reply.Status, Header: http.Header{}, Request: request,
		Body: io.NopCloser(strings.NewReader(reply.Body))}, nil
}

func givenOf(answer factAnswer) *recordedGiven {
	given := &recordedGiven{Plot: answer.Plot, Tagline: answer.Tagline, Genres: answer.Genres, Studios: answer.Studios,
		Creators: answer.Creators, Premiered: answer.Premiered, Runtime: answer.RuntimeMinutes, Certification: answer.Certification}
	if answer.Rating != nil {
		given.Rating, given.Votes = &answer.Rating.Value, answer.Rating.Votes
	}
	for _, one := range answer.Cast {
		given.Cast = append(given.Cast, recordedPerson{Name: one.Name, Role: one.Role, Thumb: one.Thumb, IDs: one.IDs})
	}
	people := func(people []creditedPerson) (recorded []recordedPerson) {
		for _, one := range people {
			recorded = append(recorded, recordedPerson{Name: one.Name, IDs: one.IDs})
		}
		return recorded
	}
	given.Directors, given.Writers = people(answer.Directors), people(answer.Writers)
	return given
}

func (q *recordedQuestion) ask(t *testing.T) {
	t.Helper()
	q.Requests = []string{}
	synctest.Test(t, func(t *testing.T) {
		one := nfoAnswerers[q.Block]("http://provider.test", "token", q, nil)
		if !one.serves(q.Fact) {
			q.Result = "unserved"
			return
		}
		answer, held, err := one.answer(t.Context(), q.Fact, titleRef{kind: q.Kind, ids: q.IDs})
		switch {
		case errors.Is(err, errDailyLimit):
			q.Result = "spent"
		case err != nil:
			q.Result = "error"
		case !held:
			q.Result = "nothing"
		default:
			q.Result, q.Answer, q.Billing = "found", givenOf(answer), answer.Billing
		}
	})
}

func TestTheRecordedAnswersOfProvidersAreCurrent(t *testing.T) {
	ok := func(body string) recordedReply { return recordedReply{Status: 200, Body: body} }
	tmdb, both := providerIDs{"tmdb": "42"}, providerIDs{"imdb": " tt1 ", "tvdb": "7", "tmdb": "42"}
	const movie = `{"overview":" A keeper.\nTwice. ","tagline":"Ice\u0000 &\n  sea ","genres":[{"name":"Drama"},{"name":" "}],` +
		`"production_companies":[{"name":"Harbour Pictures "}],"networks":[{"name":"No"}],"release_date":" 2011-05-06","runtime":101,` +
		`"vote_average":7.25,"vote_count":12}`
	const series = `{"overview":"","tagline":" ","networks":[{"name":"Nine"}],"created_by":[{"name":"Ilse Marr"},{"name":""}],` +
		`"first_air_date":"1999-01-02","episode_run_time":[44,50],"vote_average":0,"vote_count":3}`
	const show = `{"id":5,"name":"Long Survey","premiered":" 1999-01-02 ","genres":["Drama","Ice"],"runtime":0,"averageRuntime":47,` +
		`"summary":"<p>One &amp; <b>two</b>.</p><p>Three.</p>","network":{"name":" "},"webChannel":{"name":"Stream Nine"}}`
	movies, shows := libraryKindMovies, libraryKindSeries
	questions := []recordedQuestion{
		{Block: "tvmaze", Kind: movies, Fact: factOverview, IDs: both},
		{Block: "tvmaze", Kind: shows, Fact: factOverview, IDs: tmdb},
		{Block: "tvmaze", Kind: shows, Fact: factTagline, IDs: both},
		{Block: "tvmaze", Kind: shows, Fact: factOverview, IDs: both},
		{Block: "tvmaze", Kind: shows, Fact: factOverview, IDs: both, Replies: map[string]recordedReply{
			"/lookup/shows?imdb=tt1": ok(show),
			"/shows/5/crew": ok(`[{"type":"Creator","person":{"name":" Ilse Marr "}},{"type":"Developer","person":{"name":"Tom Reeve"}},` +
				`{"type":"Creator","person":{"name":"Ilse Marr"}},{"type":"Creator","person":{"name":""}}]`)}},
		{Block: "tvmaze", Kind: shows, Fact: factOverview, IDs: both, Replies: map[string]recordedReply{
			"/lookup/shows?thetvdb=7": ok(`{"id":6,"runtime":30,"averageRuntime":47,"network":{"name":"Nine"}}`), "/shows/6/crew": ok(`[]`)}},
		{Block: "tvmaze", Kind: shows, Fact: factOverview, IDs: both, Replies: map[string]recordedReply{
			"/lookup/shows?imdb=tt1": ok(`{"id":6}`), "/shows/6/crew": ok(`[]`)}},
		{Block: "tvmaze", Kind: shows, Fact: factOverview, IDs: both, Replies: map[string]recordedReply{
			"/lookup/shows?imdb=tt1": ok(show), "/shows/5/crew": {Status: 500, Body: "down"}}},
		{Block: "tvmaze", Kind: shows, Fact: factOverview, IDs: both, Replies: map[string]recordedReply{
			"/lookup/shows?imdb=tt1": {Status: 500, Body: "down"}}},
		{Block: "tvmaze", Kind: shows, Fact: factCredits, IDs: both, Replies: map[string]recordedReply{
			"/lookup/shows?imdb=tt1": ok(show), "/shows/5/cast": ok(`[{"person":{"name":" Nora Vance ","image":{"original":" http://x/a.jpg "}},` +
				`"character":{"name":" Keeper "}},{"person":{"name":"Ada Ferris","image":null},"character":null},{"person":{"name":""}}]`)}},
		{Block: "tvmaze", Kind: shows, Fact: factCredits, IDs: both, Replies: map[string]recordedReply{
			"/lookup/shows?imdb=tt1": ok(show), "/shows/5/cast": ok(`[]`)}},
	}
	for _, ids := range []providerIDs{{}, {"tmdb": "x"}, {"tmdb": "0"}, {"tmdb": " 42"}, {"imdb": "tt1"}} {
		questions = append(questions, recordedQuestion{Block: "tmdb", Kind: movies, Fact: factOverview, IDs: ids})
	}
	const credits = `{"cast":[{"id":2,"name":"Ada Ferris","character":"","order":1,"profile_path":"","roles":[{"character":"Pilot"},{"character":"No"}]},` +
		`{"id":1,"name":" Nora Vance ","character":" Keeper ","order":0,"profile_path":"/a.jpg"}],"crew":[{"id":3,"name":"Ilse Marr","job":"Director",` +
		`"department":"Directing"},{"id":3,"name":"Ilse Marr","job":"Screenplay","department":"Writing"},{"id":4,"name":"Tom Reeve","job":"Producer","department":"Production"}]}`
	for _, fact := range []string{factOverview, factTagline, factCertification, factRatingTMDb, factRatingIMDb, factCredits} {
		for _, replies := range []map[string]recordedReply{
			nil,
			{"/3/movie/42": ok(movie), "/3/movie/42/credits": ok(credits),
				"/3/movie/42/release_dates": ok(`{"results":[{"iso_3166_1":"GB","release_dates":[{"certification":"15"}]},` +
					`{"iso_3166_1":"US","release_dates":[{"certification":" "},{"certification":" PG-13 "}]}]}`)},
			{"/3/movie/42": ok(`{"runtime":-5}`), "/3/movie/42/credits": ok(`{"cast":[],"crew":[{"id":4,"name":"Tom Reeve","job":"Producer","department":"Production"}]}`),
				"/3/movie/42/release_dates": ok(`{"results":[]}`)},
			{"/3/movie/42": {Status: 503, Body: "down"}, "/3/movie/42/credits": {Status: 503, Body: "down"}, "/3/movie/42/release_dates": ok(`not json`)},
		} {
			questions = append(questions, recordedQuestion{Block: "tmdb", Kind: movies, Fact: fact, IDs: both, Replies: replies})
		}
		questions = append(questions, recordedQuestion{Block: "tmdb", Kind: shows, Fact: fact, IDs: tmdb, Replies: map[string]recordedReply{
			"/3/tv/42": ok(series), "/3/tv/42/aggregate_credits": ok(credits),
			"/3/tv/42/content_ratings": ok(`{"results":[{"iso_3166_1":"US","rating":"TV-14"}]}`)}})
	}
	for _, fact := range []string{factOverview, factTagline, factCertification, factRatingIMDb, factRatingRottenTomatoes, factRatingMetacritic} {
		for _, body := range []string{`{"Response":"False"}`, `{"Plot":"N/A","Response":"True"}`,
			`{"Plot":" A keeper. ","Genre":"Drama, Ice","Released":"06 May 2011","Runtime":"101 min","Rated":"Unrated","imdbRating":"7.1",` +
				`"imdbVotes":"1,234","Metascore":"66","Ratings":[{"Source":"Rotten Tomatoes","Value":"91%"}],"Response":"True"}`} {
			questions = append(questions, recordedQuestion{Block: "omdb", Kind: movies, Fact: fact, IDs: both,
				Replies: map[string]recordedReply{"/?i=tt1&plot=full": ok(body)}})
		}
	}
	questions = append(questions,
		recordedQuestion{Block: "omdb", Kind: movies, Fact: factOverview, IDs: tmdb},
		recordedQuestion{Block: "omdb", Kind: movies, Fact: factOverview, IDs: both, Replies: map[string]recordedReply{
			"/?i=tt1&plot=full": {Status: 401, Body: `{"Error":"Request limit reached!"}`}}},
		recordedQuestion{Block: "omdb", Kind: movies, Fact: factOverview, IDs: both, Replies: map[string]recordedReply{
			"/?i=tt1&plot=full": {Status: 401, Body: `{"Error":"Invalid API key!"}`}}})
	for at := range questions {
		questions[at].ask(t)
	}
	keepRecorded(t, "nfofacts/answers.json", questions)
}
