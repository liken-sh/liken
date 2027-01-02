package main

import (
	"fmt"
	"net/http"
	"testing"
)

// A stand-in that panics closes the connection, and the program under test then
// has a failure that no provider gave it.
func TestEachRecordedAnswerOfAProviderIsThere(t *testing.T) {
	p := newProviders(makeWorld(librarySizes["small"], 1), "../testdata")
	addresses := []string{
		"https://datasets.imdbws.com/title.episode.tsv.gz",
		"https://datasets.imdbws.com/title.ratings.tsv.gz",
	}
	for n, f := range p.world.Films {
		addresses = append(addresses,
			fmt.Sprintf("https://api.themoviedb.org/3/movie/%d/videos", f.TMDb),
			fmt.Sprintf("https://archive.org/metadata/trailer_item_%d", n),
			fmt.Sprintf("https://peertube.example/api/v1/videos/video-%d", n))
	}
	for _, address := range addresses {
		in, err := http.NewRequest(http.MethodGet, address, nil)
		if err != nil {
			t.Fatal(err)
		}
		if got := p.answer(in, in.URL.Query(), 1); got.status == http.StatusOK && len(got.body) == 0 {
			t.Errorf("%s has an empty answer", address)
		}
	}
}
