package main

// The rating column: the one number a wall of a media browser sorts by. The
// scan and the nfo phase write it from the ratings in the body.

import (
	"context"
	"path/filepath"
	"testing"
)

func TestAWallSortsByTheIMDbRatingAndThenByTMDbs(t *testing.T) {
	cases := []struct {
		name    string
		ratings map[string]float64
		want    any
	}{
		{"both sites", map[string]float64{"imdb": 6.4, "themoviedb": 8.1}, 6.4},
		{"TMDb alone, to one decimal", map[string]float64{"themoviedb": 7.348}, 7.3},
		{"two sites that score out of 100", map[string]float64{"metacritic": 74, "tomatometerallcritics": 91}, nil},
		{"no score", nil, nil},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			if got := wallRating(c.ratings); got != c.want {
				t.Errorf("wallRating(%v) = %v, want %v", c.ratings, got, c.want)
			}
		})
	}
}

// The rating column of one title, as the agent holds it.
func ratingColumn(t *testing.T, agent *memoryStore, table, id string) any {
	t.Helper()
	_, rows, err := agent.readAll(`SELECT rating FROM `+table+` WHERE library = ? AND id = ?`,
		"house/movies", id)
	if err != nil || len(rows) != 1 {
		t.Fatalf("read %s %s: %v %v", table, id, rows, err)
	}
	return rows[0][0]
}

func TestAScanWritesTheRatingOfAMovieAndASeries(t *testing.T) {
	catalog, agent := newSQLiteCatalog(t)
	ctx := context.Background()
	movie := movieRow{Id: "movie:tmdb:1", Library: "house/movies", Body: movieBody{Ratings: map[string]float64{"imdb": 6.4}}}
	show := seriesRow{Id: "series:tvdb:2", Library: "house/movies", Body: seriesBody{Ratings: map[string]float64{"themoviedb": 8.06}}}
	bare := movieRow{Id: "movie:tmdb:3", Library: "house/movies"}
	if _, err := catalog.UpsertMovies(ctx, []movieRow{movie, bare}); err != nil {
		t.Fatal(err)
	}
	if _, err := catalog.UpsertSeries(ctx, []seriesRow{show}); err != nil {
		t.Fatal(err)
	}

	if got := ratingColumn(t, agent, "movies", movie.Id); got != 6.4 {
		t.Errorf("the movie's rating = %v, want 6.4", got)
	}
	if got := ratingColumn(t, agent, "series", show.Id); got != 8.1 {
		t.Errorf("the series' rating = %v, want 8.1", got)
	}
	if got := ratingColumn(t, agent, "movies", bare.Id); got != nil {
		t.Errorf("the rating of a movie with no score = %v, want null", got)
	}
}

// The nfo phase rewrites a body when a rating fact answers, and the column
// follows the body in the same statement.
func TestABodyRewriteMovesTheRatingWithIt(t *testing.T) {
	catalog, agent := newSQLiteCatalog(t)
	ctx := context.Background()
	movie := movieRow{Id: "movie:tmdb:1", Library: "house/movies", Body: movieBody{Ratings: map[string]float64{"themoviedb": 7}}}
	if _, err := catalog.UpsertMovies(ctx, []movieRow{movie}); err != nil {
		t.Fatal(err)
	}
	work := &enricher{catalog: catalog, kind: libraryKindMovies}
	movie.Body.Ratings["imdb"] = 5.9

	if err := work.writeBodyRows(ctx, &walkResult{movies: []movieRow{movie}}); err != nil {
		t.Fatal(err)
	}

	if got := ratingColumn(t, agent, "movies", movie.Id); got != 5.9 {
		t.Errorf("the rating = %v, want 5.9", got)
	}
}

// A row written before the column existed holds a null, and no file of the
// title has to change to fill it: a full walk writes every row it reads.
func TestAFullWalkFillsTheRatingOfATitleThatDidNotChange(t *testing.T) {
	root := t.TempDir()
	folder := filepath.Join(root, "Winter Harbour (2011)")
	writeFile(t, filepath.Join(folder, "Winter Harbour (2011).mkv"), "a film")
	writeFile(t, filepath.Join(folder, movieNFOName), ratedMovieNFO)
	scan, agent := sqliteScanner(t, root)
	if err := scan.fullWalk(t.Context()); err != nil {
		t.Fatal(err)
	}
	if _, err := agent.db.Exec(`UPDATE movies SET rating = NULL`); err != nil {
		t.Fatal(err)
	}

	if err := scan.fullWalk(t.Context()); err != nil {
		t.Fatal(err)
	}

	if got := ratingColumn(t, agent, "movies", "movie:tmdb:4242"); got != 7.1 {
		t.Errorf("the rating after a walk of unchanged files = %v, want 7.1", got)
	}
}
