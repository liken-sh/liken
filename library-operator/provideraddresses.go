package main

// provideraddresses.go is where each provider is, and the call that the
// operator's check makes to it: the cheapest read that proves the key, or that
// the service answers where it takes no key. No check names a title of a
// library.

import (
	"encoding/hex"
	"encoding/json"
	"net/http"
	"strings"
)

// A key that travels as a query parameter, which is the form OMDb and
// Fanart.tv take. The name is the parameter the provider reads it from.
func queryKey(name, key string) func(*http.Request) {
	return func(request *http.Request) {
		query := request.URL.Query()
		query.Set(name, key)
		request.URL.RawQuery = query.Encode()
	}
}

// The same, in the shape the check calls an authorization in.
func authorizeParameter(name string) func(*http.Request, string) {
	return func(request *http.Request, key string) {
		queryKey(name, key)(request)
	}
}

const (
	tmdbAPIBase           = "https://api.themoviedb.org"
	tmdbConfigurationPath = "/3/configuration"
	tmdbV3KeyLength       = 32
)

// TMDb takes two credential kinds. A v3 API key is 32 hex characters and
// travels as the api_key query parameter. Anything else is a v4 read access
// token and travels as a bearer token. TMDb refuses a v3 key sent as a bearer
// token, checked against the real API on 2026-09-03.
func authorizeTMDb(request *http.Request, key string) {
	if _, err := hex.DecodeString(key); err == nil && len(key) == tmdbV3KeyLength {
		queryKey("api_key", key)(request)
		return
	}
	request.Header.Set("Authorization", "Bearer "+key)
}

const (
	omdbAPIBase         = "https://www.omdbapi.com"
	omdbCheckPath       = "/?i=tt0068646"
	omdbAPIKeyParameter = "apikey"
	omdbLimitPhrase     = "limit"
)

// Whether the body of a 401 says the key has spent its calls for the day.
// OMDb answers a key it does not accept and a key past its limit with the
// same 401, and names which one in the Error field: "Invalid API key!" or
// "Request limit reached!". A body that is not OMDb's JSON is a refusal.
func omdbLimitAnswer(body []byte) bool {
	var answer struct{ Error string }
	if json.Unmarshal(body, &answer) != nil {
		return false
	}
	return strings.Contains(strings.ToLower(answer.Error), omdbLimitPhrase)
}

// The check of Fanart.tv reads a movie that every account can read, so a key
// that answers it is a key that works.
const (
	fanartAPIBase     = "https://webservice.fanart.tv"
	fanartAPIKeyParam = "api_key"
	fanartCheckPath   = "/v3/movies/550"
)

// TVmaze takes no account. The check reads the first show it holds.
const (
	tvmazeAPIBase   = "https://api.tvmaze.com"
	tvmazeCheckPath = "/shows/1"
)

// An instance of PeerTube is a server of its own, so the spec names its
// address.
const peertubeCheckPath = "/api/v1/config"

// The check of the Internet Archive searches the collection of trailers for no
// rows at all, so it reads that the collection answers and carries no result
// back.
const (
	archiveAPIBase   = "https://archive.org"
	archiveCheckPath = "/advancedsearch.php?q=collection%3Amovie_trailers&rows=0&output=json"
)

// The health path of TheIntroDB carries no rate limit and no daily allowance,
// so the check spends none of the allowance the marks fact needs. It reads no
// key, and TheIntroDB answers a key it does not recognize as it answers no
// key, so no check can find a refused key.
const (
	theintrodbAPIBase   = "https://api.theintrodb.org"
	theintrodbCheckPath = "/health"
)

const (
	introdbAPIBase   = "https://api.introdb.app"
	introdbCheckPath = "/health"
)

// The check of Wikidata asks the query service for an empty answer.
const (
	wikidataAPIBase   = "https://query.wikidata.org"
	wikidataCheckPath = "/sparql?format=json&query=ASK%7B%7D"
)

// Wikimedia's policy asks every client to name itself, with its version and a
// place to reach its authors, and it can block one that does not. The name
// says nothing about who runs the program.
var wikidataUserAgent = "library-operator/" + version + " (https://liken.sh)"

func authorizeWikidata(request *http.Request, _ string) {
	request.Header.Set("User-Agent", wikidataUserAgent)
}
