package main

// What these tests prove: a writer that replaces a set of rows writes only
// the rows that differ. A row that is deleted and inserted again is a new
// version that every copy of the store receives. So the tests read what
// changed out of the database, from triggers on the shipped schemas.

import (
	"context"
	"database/sql"
	"fmt"
	"slices"
	"strings"
	"testing"
)

// watchRows logs each row that a statement inserts, updates, or deletes in
// a table, and answers a function that reads the log, sorted, and empties
// it. tables pairs each table with the SQL that names one of its rows in the
// log, over the row as "this". An update counts also when it writes the
// values that the row had.
func watchRows(t *testing.T, db *sql.DB, tables [][2]string) func() []string {
	t.Helper()
	script := `CREATE TABLE changed_rows (at INTEGER PRIMARY KEY, change TEXT);`
	for _, watched := range tables {
		table, name := watched[0], watched[1]
		for _, act := range [][2]string{{"insert", "NEW"}, {"update", "NEW"}, {"delete", "OLD"}} {
			script += `CREATE TRIGGER ` + act[0] + `_` + table + ` AFTER ` + act[0] + ` ON ` + table +
				` BEGIN INSERT INTO changed_rows (change) VALUES ('` + act[0] + ` ` + table + ` ' || ` +
				strings.ReplaceAll(name, "this.", act[1]+".") + `); END;`
		}
	}
	if _, err := db.Exec(script); err != nil {
		t.Fatal(err)
	}
	return func() []string {
		t.Helper()
		rows, err := db.Query(`DELETE FROM changed_rows RETURNING change`)
		if err != nil {
			t.Fatal(err)
		}
		defer rows.Close()
		var changes []string
		for rows.Next() {
			var change string
			if err := rows.Scan(&change); err != nil {
				t.Fatal(err)
			}
			changes = append(changes, change)
		}
		slices.Sort(changes)
		return changes
	}
}

// Each case writes three credits, then the second set, and names every row
// that the second write changed.
func TestTheCreditsOfATitleAreReplacedInPlace(t *testing.T) {
	credit := func(billing int, name string) creditRow {
		return creditRow{Library: contributorLibrary, Item: "movie:tmdb:1", Billing: billing,
			Contributor: ".contributors/" + name, Name: name, Part: creditPartActor, Role: "The Captain"}
	}
	first := []creditRow{credit(0, "ada"), credit(1, "bram"), credit(2, "cleo")}
	cases := []struct {
		name   string
		second []creditRow
		want   []string
	}{
		{name: "the same credits", second: first},
		{name: "one removed from the middle, and the rest keep their billing",
			second: []creditRow{first[0], first[2]},
			want:   []string{"delete credits 1"}},
		{name: "one removed from the middle, and the rest move up",
			second: []creditRow{first[0], credit(1, "cleo")},
			want:   []string{"delete credits 2", "update credits 1"}},
		{name: "two change places",
			second: []creditRow{first[0], credit(1, "cleo"), credit(2, "bram")},
			want:   []string{"update credits 1", "update credits 2"}},
		{name: "one added at the end",
			second: append(slices.Clone(first), credit(3, "dora")),
			want:   []string{"insert credits 3"}},
		{name: "no credit left",
			want: []string{"delete credits 0", "delete credits 1", "delete credits 2"}},
	}
	for _, test := range cases {
		t.Run(test.name, func(t *testing.T) {
			catalog, agent := newSQLiteCatalog(t)
			other := credit(0, "ada")
			other.Item = "movie:tmdb:2"
			if _, err := catalog.UpsertCredits(t.Context(), append(slices.Clone(first), other)); err != nil {
				t.Fatal(err)
			}
			changed := watchRows(t, agent.db, [][2]string{{"credits", "this.billing"}})

			if _, err := catalog.ReplaceCredits(t.Context(), contributorLibrary, "movie:tmdb:1", test.second); err != nil {
				t.Fatal(err)
			}

			if got := changed(); !slices.Equal(got, test.want) {
				t.Errorf("changes = %q, want %q", got, test.want)
			}
			held := catalogLines(t, catalog, `SELECT billing || ' ' || contributor || ' ' || name || ' ' || part || ' ' || role`+
				` FROM credits WHERE library = ? AND item = 'movie:tmdb:1' ORDER BY billing`)
			if want := creditLines(test.second); !slices.Equal(held, want) {
				t.Errorf("credits = %q, want %q", held, want)
			}
			if left := catalogLines(t, catalog, `SELECT name FROM credits WHERE library = ? AND item = 'movie:tmdb:2'`); len(left) != 1 {
				t.Errorf("the credits of the other title = %q, want its one credit", left)
			}
		})
	}
}

func creditLines(rows []creditRow) []string {
	var lines []string
	for _, row := range rows {
		lines = append(lines, fmt.Sprint(row.Billing, " ", row.Contributor, " ", row.Name, " ", row.Part, " ", row.Role))
	}
	return lines
}

func TestTheTrailersOfATitleAreReplacedInPlace(t *testing.T) {
	first := []trailerRow{
		trailerOf(providerBlockPeerTube, "e6b1-4c2f", 40),
		trailerOf(providerBlockTMDb, "Hb5nQw2kR07", 90),
		trailerOf(providerBlockTMDb, "Lm2vTz8cD41", 60),
	}
	cases := []struct {
		name   string
		second []trailerRow
		want   []string
	}{
		{name: "the same trailers", second: first},
		{name: "one removed from the middle",
			second: []trailerRow{first[0], first[2]},
			want:   []string{"delete trailers tmdb Hb5nQw2kR07"}},
		{name: "one with another score",
			second: []trailerRow{first[0], trailerOf(providerBlockTMDb, "Hb5nQw2kR07", 75), first[2]},
			want:   []string{"update trailers tmdb Hb5nQw2kR07"}},
		{name: "the key of one provider given by the other",
			second: []trailerRow{trailerOf(providerBlockTMDb, "e6b1-4c2f", 40), first[1], first[2]},
			want:   []string{"delete trailers peertube e6b1-4c2f", "insert trailers tmdb e6b1-4c2f"}},
		{name: "no trailer left",
			want: []string{"delete trailers peertube e6b1-4c2f", "delete trailers tmdb Hb5nQw2kR07",
				"delete trailers tmdb Lm2vTz8cD41"}},
	}
	for _, test := range cases {
		t.Run(test.name, func(t *testing.T) {
			catalog, agent := newSQLiteCatalog(t)
			if _, err := catalog.UpsertTrailers(t.Context(), first); err != nil {
				t.Fatal(err)
			}
			changed := watchRows(t, agent.db, [][2]string{{"trailers", "this.provider || ' ' || this.key"}})

			if _, err := catalog.ReplaceTrailers(t.Context(), "house/movies", "movie:tmdb:1", test.second); err != nil {
				t.Fatal(err)
			}

			if got := changed(); !slices.Equal(got, test.want) {
				t.Errorf("changes = %q, want %q", got, test.want)
			}
			if held := trailerLines(t, catalog); len(held) != len(test.second) {
				t.Errorf("trailers = %q, want %d", held, len(test.second))
			}
		})
	}
}

// A walk writes every row that it read, and nearly all of them are in the
// catalog already.
func TestARowThatDidNotChangeIsNotWritten(t *testing.T) {
	const library = "house/movies"
	start := int64(1950)
	type upsert func(ctx context.Context, c *Catalog, title string) (int, error)
	cases := []struct {
		table string
		write upsert
	}{
		{"movies", func(ctx context.Context, c *Catalog, title string) (int, error) {
			return c.UpsertMovies(ctx, []movieRow{{Library: library, Id: "a", Title: title, Arts: []string{"poster.jpg"}}})
		}},
		{"sets", func(ctx context.Context, c *Catalog, title string) (int, error) {
			return c.UpsertSets(ctx, []setRow{{Library: library, Id: "a", Title: title}})
		}},
		{"series", func(ctx context.Context, c *Catalog, title string) (int, error) {
			return c.UpsertSeries(ctx, []seriesRow{{Library: library, Id: "a", Title: title}})
		}},
		{"episodes", func(ctx context.Context, c *Catalog, title string) (int, error) {
			return c.UpsertEpisodes(ctx, []episodeRow{{Library: library, Id: "a", Title: title}})
		}},
		{"files", func(ctx context.Context, c *Catalog, codec string) (int, error) {
			return c.UpsertFiles(ctx, []fileRow{{Library: library, Path: "a", VideoCodec: codec}})
		}},
		{"aliases", func(ctx context.Context, c *Catalog, item string) (int, error) {
			return c.UpsertAliases(ctx, []aliasRow{{Library: library, Alias: "a", Item: item}})
		}},
		{"attempts", func(ctx context.Context, c *Catalog, result string) (int, error) {
			return c.UpsertAttempts(ctx, []attemptRow{{Library: library, Item: "a", Fact: "f", Result: result}})
		}},
		{"genres", func(ctx context.Context, c *Catalog, genre string) (int, error) {
			return c.UpsertGenres(ctx, []genreRow{{Library: library, Item: "a", Genre: genre}})
		}},
		{"themes", func(ctx context.Context, c *Catalog, name string) (int, error) {
			return c.UpsertThemes(ctx, []themeRow{{Library: library, Item: "a", Theme: "t", Name: name}})
		}},
		{"contributors", func(ctx context.Context, c *Catalog, name string) (int, error) {
			return c.UpsertContributors(ctx, []contributorRow{{Library: library, Path: "a", Name: name}})
		}},
		{"contributor_ids", func(ctx context.Context, c *Catalog, id string) (int, error) {
			return c.UpsertContributorIDs(ctx, []contributorAliasRow{{Library: library, Path: "a", Scheme: "imdb", ID: id}})
		}},
		{"contributor_merges", func(ctx context.Context, c *Catalog, into string) (int, error) {
			return c.UpsertContributorMerges(ctx, []contributorMergeRow{{Library: library, Path: "a", MergedInto: into}})
		}},
		{"franchises", func(ctx context.Context, c *Catalog, title string) (int, error) {
			return c.UpsertFranchises(ctx, []franchiseRow{{Library: library, Id: "a", Title: title}})
		}},
		{"franchise_members", func(ctx context.Context, c *Catalog, title string) (int, error) {
			return c.UpsertFranchiseMembers(ctx, []franchiseMemberRow{{Library: library, Franchise: "a", Title: title}})
		}},
		{"streams", func(ctx context.Context, c *Catalog, codec string) (int, error) {
			return c.UpsertStreams(ctx, []streamRow{{Library: library, Path: "a", Codec: codec}})
		}},
		{"marks", func(ctx context.Context, c *Catalog, source string) (int, error) {
			return c.UpsertMarks(ctx, []fileRow{{Library: library, Path: "a", Type: fileTypeVideo}}, []markRow{{Library: library, Path: "a", Start: &start, Source: source}})
		}},
	}
	for _, test := range cases {
		t.Run(test.table, func(t *testing.T) {
			catalog, agent := newSQLiteCatalog(t)
			changed := watchRows(t, agent.db, [][2]string{{test.table, "'row'"}})
			steps := []struct{ value, want string }{
				{"first", "insert " + test.table + " row"}, {"first", ""}, {"second", "update " + test.table + " row"},
			}
			for _, step := range steps {
				if _, err := test.write(t.Context(), catalog, step.value); err != nil {
					t.Fatal(err)
				}
				if got := strings.Join(changed(), ", "); got != step.want {
					t.Errorf("a write of %q changed %q, want %q", step.value, got, step.want)
				}
			}
		})
	}
}
