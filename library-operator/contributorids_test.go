package main

// What these tests read: the contributor_ids rows and the contributor_merges
// rows the walk of .contributors/ writes, and the prune that removes the rows
// of an entry that left the store, against the shipped schema.

import (
	"path/filepath"
	"slices"
	"strings"
	"testing"
)

// One count out of the catalog, read for the test library.
func catalogCount(t *testing.T, catalog *Catalog, sql string) int {
	t.Helper()
	count, err := catalog.queryInt(t.Context(), sql, []any{contributorLibrary})
	if err != nil {
		t.Fatal(err)
	}
	return count
}

// Two entries that hold one IMDb id are two rows of contributor_ids, and one
// row of contributor_aliases, whose key holds one path for each id.
func TestTheWalkRecordsEveryIDOfEveryEntry(t *testing.T) {
	catalog, _ := newSQLiteCatalog(t)
	root := t.TempDir()
	writeContributorEntry(t, root, "tod-harker", "name: Tod Harker\nids: {imdb: nm9000158, tmdb: 4031}\n")
	writeContributorEntry(t, root, "theodore-harker", "name: Theodore Harker\nids: {imdb: nm9000158}\n")

	if err := upsertWalk(t.Context(), catalog, collectFolders(walkContributors(t.Context(), root, contributorLibrary))); err != nil {
		t.Fatal(err)
	}

	ids := catalogLines(t, catalog, `SELECT path || '|' || scheme || '|' || id FROM contributor_ids `+
		`WHERE library = ? ORDER BY path, scheme`)
	want := []string{
		".contributors/th/theodore-harker|imdb|nm9000158",
		".contributors/to/tod-harker|imdb|nm9000158",
		".contributors/to/tod-harker|tmdb|4031",
	}
	if strings.Join(ids, ",") != strings.Join(want, ",") {
		t.Errorf("contributor_ids = %v, want %v", ids, want)
	}
	if got := catalogCount(t, catalog, `SELECT count(*) FROM contributor_aliases WHERE library = ? AND scheme = 'imdb'`); got != 1 {
		t.Errorf("contributor_aliases holds %d rows of the IMDb id, want 1", got)
	}
}

// Two entries that hold one id are both read on every walk until they merge.
// The alias of the id must not move from one to the other each time, because
// each move is a new version for every copy of the catalog.
func TestTheAliasOfAnIDThatTwoEntriesHoldStays(t *testing.T) {
	plain := contributorAliasRow{Library: contributorLibrary, Scheme: "imdb", ID: "nm9000158", Path: ".contributors/to/tod-harker"}
	suffixed := contributorAliasRow{Library: contributorLibrary, Scheme: "imdb", ID: "nm9000158", Path: ".contributors/to/tod-harker-4031"}
	cases := []struct {
		name  string
		walks [2][]contributorAliasRow
	}{
		{name: "the plain slug first", walks: [2][]contributorAliasRow{{plain, suffixed}, {plain, suffixed}}},
		{name: "the plain slug last", walks: [2][]contributorAliasRow{{suffixed, plain}, {suffixed, plain}}},
		{name: "another order on the second walk", walks: [2][]contributorAliasRow{{plain, suffixed}, {suffixed, plain}}},
		{name: "the entry with a suffix alone, as its own fact writes it", walks: [2][]contributorAliasRow{{plain, suffixed}, {suffixed}}},
	}
	for _, test := range cases {
		t.Run(test.name, func(t *testing.T) {
			catalog, agent := newSQLiteCatalog(t)
			if _, err := catalog.UpsertContributorIDs(t.Context(), test.walks[0]); err != nil {
				t.Fatal(err)
			}
			changes := watchRows(t, agent.db, [][2]string{{"contributor_aliases", "this.id || ' to ' || this.path"}})

			if _, err := catalog.UpsertContributorIDs(t.Context(), test.walks[1]); err != nil {
				t.Fatal(err)
			}

			if got := changes(); len(got) != 0 {
				t.Errorf("the second walk changed %q, want no row", got)
			}
			if got := catalogLines(t, catalog, `SELECT path FROM contributor_aliases WHERE library = ?`); !slices.Equal(got, []string{plain.Path}) {
				t.Errorf("the alias resolves to %v, want the entry at the plain slug", got)
			}
		})
	}
}

// The alias follows the entry that holds the id now, in the same walk, also
// where the entry that lost the id would win against it.
func TestTheAliasLeavesAnEntryThatLostTheID(t *testing.T) {
	before := []contributorAliasRow{
		{Library: contributorLibrary, Scheme: "imdb", ID: "nm9000158", Path: ".contributors/to/tod-harker"},
		{Library: contributorLibrary, Scheme: "imdb", ID: "nm9000158", Path: ".contributors/to/tod-harker-4031"},
	}
	cases := []struct {
		name string
		walk []contributorAliasRow
	}{
		{name: "it holds another id", walk: []contributorAliasRow{before[1],
			{Library: contributorLibrary, Scheme: "imdb", ID: "nm9000999", Path: before[0].Path}}},
		{name: "it left the store", walk: before[1:]},
	}
	for _, test := range cases {
		t.Run(test.name, func(t *testing.T) {
			catalog, _ := newSQLiteCatalog(t)
			if err := catalog.ensureSeen(t.Context()); err != nil {
				t.Fatal(err)
			}
			if _, err := catalog.UpsertContributorIDs(t.Context(), before); err != nil {
				t.Fatal(err)
			}

			epoch, walk := int64(1000), &walkResult{contributorAliases: test.walk}
			if _, err := catalog.markSeen(t.Context(), markKeys(walk), epoch); err != nil {
				t.Fatal(err)
			}
			if err := upsertWalk(t.Context(), catalog, walk); err != nil {
				t.Fatal(err)
			}
			if _, err := pruneLibrary(t.Context(), catalog, contributorLibrary, epoch); err != nil {
				t.Fatal(err)
			}

			got := catalogLines(t, catalog, `SELECT path FROM contributor_aliases WHERE library = ? AND id = 'nm9000158'`)
			if !slices.Equal(got, []string{before[1].Path}) {
				t.Errorf("the alias resolves to %v, want the entry that holds the id", got)
			}
		})
	}
}

// An entry a merge removed is a record of the merge and no person: the walk
// writes its merge row and its merge attempts, and no contributors row, no id,
// and no alias.
func TestTheWalkReadsAMergedEntryAsARecordOfTheMerge(t *testing.T) {
	catalog, _ := newSQLiteCatalog(t)
	root := t.TempDir()
	writeContributorEntry(t, root, "theodore-harker", "mergedInto: .contributors/to/tod-harker\n")
	writeFile(t, filepath.Join(root, contributorDirectory("theodore-harker"), likenDirectory,
		likenLedgerName(factContributorMerge)), "attempts:\n  - path: .\n    at: 2026-09-25T00:00:00Z\n    result: error\n")

	result := collectFolders(walkContributors(t.Context(), root, contributorLibrary))
	if err := upsertWalk(t.Context(), catalog, result); err != nil {
		t.Fatal(err)
	}

	for _, table := range []string{"contributors", "contributor_ids", "contributor_aliases"} {
		if got := catalogCount(t, catalog, `SELECT count(*) FROM `+table+` WHERE library = ?`); got != 0 {
			t.Errorf("%s holds %d rows, want none for a merged entry", table, got)
		}
	}
	merges := catalogLines(t, catalog, `SELECT path || '|' || merged_into FROM contributor_merges WHERE library = ?`)
	if len(merges) != 1 || merges[0] != ".contributors/th/theodore-harker|.contributors/to/tod-harker" {
		t.Errorf("contributor_merges = %v, want the record of the merge", merges)
	}
	if len(result.attempts) != 1 || result.attempts[0].Fact != factContributorMerge {
		t.Errorf("attempts = %+v, want the merge attempt", result.attempts)
	}
}

// The rows of an entry that left the store leave the catalog, the ids and the
// merge records the same way as the people.
func TestPruningTheIDsAndTheMergesTheWalkDidNotMark(t *testing.T) {
	catalog, _ := newSQLiteCatalog(t)
	ctx := t.Context()
	if err := catalog.ensureSeen(ctx); err != nil {
		t.Fatal(err)
	}
	held := &walkResult{
		contributorAliases: []contributorAliasRow{
			{Library: contributorLibrary, Scheme: "tmdb", ID: "4031", Path: ".contributors/to/tod-harker"},
			{Library: contributorLibrary, Scheme: "imdb", ID: "nm9000158", Path: ".contributors/to/tod-harker"},
		},
		contributorMerges: []contributorMergeRow{
			{Library: contributorLibrary, Path: ".contributors/th/theodore-harker", MergedInto: ".contributors/to/tod-harker"},
		},
	}
	if err := upsertWalk(ctx, catalog, held); err != nil {
		t.Fatal(err)
	}

	epoch := int64(1000)
	stayed := &walkResult{contributorAliases: held.contributorAliases[:1]}
	if _, err := catalog.markSeen(ctx, markKeys(stayed), epoch); err != nil {
		t.Fatal(err)
	}
	if _, err := pruneLibrary(ctx, catalog, contributorLibrary, epoch); err != nil {
		t.Fatal(err)
	}

	ids := catalogLines(t, catalog, `SELECT scheme FROM contributor_ids WHERE library = ?`)
	if len(ids) != 1 || ids[0] != "tmdb" {
		t.Errorf("contributor_ids = %v, want the id the walk read", ids)
	}
	if merges := catalogLines(t, catalog, `SELECT path FROM contributor_merges WHERE library = ?`); len(merges) != 0 {
		t.Errorf("contributor_merges = %v, want none", merges)
	}
}
