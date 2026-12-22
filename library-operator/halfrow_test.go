package main

// A copy of the catalog can hold a row before all of its columns arrive, and
// the columns still missing read as their defaults. These tests read such a
// row, whose path is empty, through the two readers that name the folder a
// fact writes to.

import "testing"

func TestATitleWhosePathHasNotArrivedIsNoIdentityItem(t *testing.T) {
	cases := []struct {
		name string
		id   string
	}{
		{name: "a movie", id: "movie:tmdb:1001"},
		{name: "a series", id: "series:tmdb:2002"},
	}
	for _, test := range cases {
		t.Run(test.name, func(t *testing.T) {
			catalog := catalogOfHalfRows(t)

			item, held, err := catalog.identityItem(t.Context(), artLibrary, test.id)

			if err != nil {
				t.Fatal(err)
			}
			if held {
				t.Errorf("the read held %+v, want no item", item)
			}
		})
	}
}

func TestATitleWhosePathHasNotArrivedHasNoArtToWrite(t *testing.T) {
	for _, fact := range []string{factPoster, factBackdrop, factSeasonPoster, factEpisodeThumb} {
		t.Run(fact, func(t *testing.T) {
			if gaps := artGapsOf(t, catalogOfHalfRows(t), fact); len(gaps) != 0 {
				t.Errorf("gaps = %+v, want none", gaps)
			}
		})
	}
}

// A movie, and a series with one episode, each with its provider id and no
// path.
func catalogOfHalfRows(t *testing.T) *Catalog {
	t.Helper()
	catalog, _ := newSQLiteCatalog(t)
	seed := &walkResult{
		movies:   []movieRow{{Id: "movie:tmdb:1001", Library: artLibrary}},
		series:   []seriesRow{{Id: "series:tmdb:2002", Library: artLibrary}},
		episodes: []episodeRow{{Id: "series:tmdb:2002/s01e01", Library: artLibrary, Series: "series:tmdb:2002", Season: 1, Episode: 1}},
		aliases: []aliasRow{
			{Alias: "movie:tmdb:1001", Library: artLibrary, Item: "movie:tmdb:1001", Source: aliasSourceProvider},
			{Alias: "series:tmdb:2002", Library: artLibrary, Item: "series:tmdb:2002", Source: aliasSourceProvider},
		},
	}
	if err := upsertWalk(t.Context(), catalog, seed); err != nil {
		t.Fatal(err)
	}
	return catalog
}
