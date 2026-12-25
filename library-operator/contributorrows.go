package main

// The people the catalog holds, derived from the volume alone: the walk of
// .contributors/, the three tables its files become, and the writes and
// deletes that keep them. A lost catalog gets every one of these rows back
// from the volume on the next walk.

import (
	"context"
	"errors"
	"io/fs"
	"iter"
	"os"
	"path/filepath"
	"strconv"
	"strings"
)

// One person as the contributors table holds them: the directory that names
// them, relative to the library root, the name a person reads, the two dates,
// the day the death date was found, and whether the two files are beside the
// entry. The gap query of each contributor fact reads those two marks.
type contributorRow struct {
	Library   string
	Path      string
	Name      string
	Born      string
	Died      string
	DiedFound string
	Biography bool
	Headshot  bool
}

// One id of one person, in the shape the item aliases take: the scheme and the
// id name the person, and the path resolves to the row. One person joins
// across libraries by any id two of them share.
type contributorAliasRow struct {
	Library string
	Scheme  string
	ID      string
	Path    string
}

// One credited person on one title, as credits.yaml states them. The billing
// order is the key beside the item, because it is the one thing a title gives
// each of its people exactly once, and a person with no entry in
// .contributors/ still holds a row with a name and a part.
type creditRow struct {
	Library     string
	Item        string
	Contributor string
	Name        string
	Part        string
	Role        string
	Billing     int
}

// The ledger files a person's own directory holds. They are not in likenFacts,
// because a title folder holds none of them, and a walk that read four files
// per title that are never there would cost a round trip each on a network
// volume.
var contributorLedgerFacts = []string{
	factContributorIDs, factContributorBiography, factContributorHeadshot, factContributorMerge,
}

// The one ledger an entry that a merge removed holds: the attempt at deleting
// it, where the delete failed.
var mergedEntryLedgerFacts = []string{factContributorMerge}

// The walk of one library's .contributors/ store, one person per result. The
// walk of the titles skips every dot directory, and this one is the exception,
// read after the titles and read only. The full walk feeds each person through
// the same buffer as the titles, because a store holds tens of thousands of
// people and their rows do not fit the scanner's memory at once. The first
// result is the store's own ledger, the list of recent deaths. The same pool
// reads both: a person costs several round trips to the volume, and a store
// read one person at a time took most of an hour on a busy server, where the
// titles took two minutes.
func walkContributors(ctx context.Context, root, library string) iter.Seq[*walkResult] {
	people := walkTree(ctx, filepath.Join(root, contributorsDirectory), contributorRule{
		person: func(dir string, result *walkResult) { readContributorFolder(root, library, dir, result) },
	})
	return func(yield func(*walkResult) bool) {
		store := &walkResult{}
		readContributorStore(root, library, store)
		if yield(store) {
			people(yield)
		}
	}
}

// contributorRule reads the store for the pool in walk.go. The store holds a
// directory for each start of a name, and each of those holds the people.
type contributorRule struct {
	person func(dir string, result *walkResult)
}

const contributorDepth = 2

// A store that is not there is no error, because a library whose credits fact
// has not run yet holds none. A directory that does not open marks the pass
// incomplete, so the prune keeps the people under it.
func (r contributorRule) read(dir walkDirectory) (*walkResult, []walkDirectory) {
	if dir.depth == contributorDepth {
		result := &walkResult{}
		r.person(dir.path, result)
		return result, nil
	}
	entries, err := os.ReadDir(dir.path)
	if dir.depth == 0 && errors.Is(err, fs.ErrNotExist) {
		return nil, nil
	}
	if err != nil {
		return readFailed(err), nil
	}
	var children []walkDirectory
	for _, entry := range entries {
		if entry.IsDir() {
			children = append(children, walkDirectory{path: filepath.Join(dir.path, entry.Name()), depth: dir.depth + 1})
		}
	}
	return nil, children
}

// readFailed is the result of a directory the walk could not read: no rows,
// and the incomplete mark.
func readFailed(err error) *walkResult {
	result := &walkResult{}
	result.noteReadError(err)
	return result
}

// One person's directory into its rows. A directory with no contributor.yaml
// is not a person and writes no row, so a stray directory under the store is
// left out of the catalog. An entry that a merge removed is a record of the
// merge and not a person, so it writes its merge row and no person, and the
// people pool and the person pages never show it.
func readContributorFolder(root, library, dir string, result *walkResult) {
	held, data, err := readContributorFile(filepath.Join(dir, contributorFileName))
	result.noteReadError(err)
	if err != nil || data == nil {
		return
	}
	path := relativePath(root, dir)
	if held.MergedInto != "" {
		result.contributorMerges = append(result.contributorMerges, contributorMergeRow{
			Library: library, Path: path, MergedInto: held.MergedInto,
		})
		readLikenDir(likenDir{
			root: root, dir: dir, library: library, item: path, facts: mergedEntryLedgerFacts,
		}, result)
		return
	}
	biography, err := fileExists(filepath.Join(dir, contributorBiographyName))
	result.noteReadError(err)
	headshot, err := fileExists(filepath.Join(dir, contributorHeadshotName))
	result.noteReadError(err)

	result.contributors = append(result.contributors, contributorRow{
		Library: library, Path: path, Name: held.Name,
		Born: held.Born, Died: held.Died, DiedFound: held.DiedFound,
		Biography: biography, Headshot: headshot,
	})
	for _, scheme := range sortedKeys(held.IDs) {
		if id := held.IDs[scheme]; id != "" {
			result.contributorAliases = append(result.contributorAliases, contributorAliasRow{
				Library: library, Scheme: scheme, ID: id, Path: path,
			})
		}
	}
	readLikenDir(likenDir{
		root: root, dir: dir, library: library, item: path, facts: contributorLedgerFacts,
	}, result)
	// A person's folder holds no title, so there is nothing to score.
	result.settleFacts(nil)
}

// The credits of one title, lifted out of the ledger the credits fact wrote.
// The row carries the person's directory as the fact recorded it, so the join
// to the contributors table is one column against one column.
func creditRows(library, item string, credits []creditEntry) []creditRow {
	rows := make([]creditRow, 0, len(credits))
	for _, credit := range credits {
		if strings.TrimSpace(credit.Name) == "" {
			continue
		}
		rows = append(rows, creditRow{
			Library: library, Item: item, Contributor: credit.Contributor,
			Name: credit.Name, Part: credit.Part, Role: credit.Role, Billing: credit.Order,
		})
	}
	return rows
}

// The write of one person's row, in place, so a re-walk updates the person
// rather than dropping and creating them.
func (c *Catalog) UpsertContributors(ctx context.Context, rows []contributorRow) (int, error) {
	statements := make([]statement, len(rows))
	for i, row := range rows {
		statements[i] = statement{
			sql: `INSERT INTO contributors (library, path, name, born, died, biography, headshot, died_found) ` +
				`VALUES (?, ?, ?, ?, ?, ?, ?, ?) ` +
				`ON CONFLICT (library, path) DO UPDATE SET ` +
				`name = excluded.name, born = excluded.born, died = excluded.died, ` +
				`biography = excluded.biography, headshot = excluded.headshot, died_found = excluded.died_found`,
			params: []any{row.Library, row.Path, row.Name, row.Born, row.Died,
				presentValue(row.Biography), presentValue(row.Headshot), row.DiedFound},
		}
	}
	return c.apply(ctx, statements)
}

// A mark the catalog holds as an integer, because the column is one.
func presentValue(held bool) int {
	if held {
		return 1
	}
	return 0
}

// The write of each id, in place, into both tables that hold the ids. In
// contributor_ids the entry and the scheme are the key, so two entries that
// hold one id are two rows. In contributor_aliases the scheme and the id are
// the key beside the library, so one of the two entries gets the alias: the
// one with the shortest path, as contributorsWithID orders them. The order of
// a walk must not choose it, because a walk reads both entries every time
// until they merge, and an alias that moves is a new version for every copy
// of the catalog.
//
// An alias also moves when the entry it names no longer holds the id. The rows
// of contributor_ids say so, and they are written first for that reason.
func (c *Catalog) UpsertContributorIDs(ctx context.Context, rows []contributorAliasRow) (int, error) {
	statements := make([]statement, 0, 2*len(rows))
	for _, row := range rows {
		statements = append(statements, statement{
			sql: `INSERT INTO contributor_ids (library, path, scheme, id) VALUES (?, ?, ?, ?) ` +
				`ON CONFLICT (library, path, scheme) DO UPDATE SET id = excluded.id`,
			params: []any{row.Library, row.Path, row.Scheme, row.ID},
		})
	}
	for _, row := range rows {
		statements = append(statements, statement{
			sql: `INSERT INTO contributor_aliases (library, scheme, id, path) VALUES (?, ?, ?, ?) ` +
				`ON CONFLICT (library, scheme, id) DO UPDATE SET path = excluded.path ` +
				`WHERE contributor_aliases.path <> excluded.path AND (` +
				`(length(excluded.path), excluded.path) < (length(contributor_aliases.path), contributor_aliases.path) ` +
				`OR NOT EXISTS (SELECT 1 FROM contributor_ids AS held WHERE held.library = contributor_aliases.library ` +
				`AND held.path = contributor_aliases.path AND held.scheme = contributor_aliases.scheme ` +
				`AND held.id = contributor_aliases.id))`,
			params: []any{row.Library, row.Scheme, row.ID, row.Path},
		})
	}
	return c.apply(ctx, statements)
}

// The write of one credit, in place, keyed by the title and the billing order,
// so a re-cast of one slot updates the row.
func (c *Catalog) UpsertCredits(ctx context.Context, rows []creditRow) (int, error) {
	return c.apply(ctx, creditUpserts(rows))
}

// A row that already holds these values takes no write.
func creditUpserts(rows []creditRow) []statement {
	statements := make([]statement, len(rows))
	for i, row := range rows {
		statements[i] = statement{
			sql: `INSERT INTO credits (library, item, billing, contributor, name, part, role) ` +
				`VALUES (?, ?, ?, ?, ?, ?, ?) ` +
				`ON CONFLICT (library, item, billing) DO UPDATE SET ` +
				`contributor = excluded.contributor, name = excluded.name, ` +
				`part = excluded.part, role = excluded.role ` +
				`WHERE credits.contributor <> excluded.contributor OR credits.name <> excluded.name ` +
				`OR credits.part <> excluded.part OR credits.role <> excluded.role`,
			params: []any{row.Library, row.Item, row.Billing, row.Contributor, row.Name,
				row.Part, row.Role},
		}
	}
	return statements
}

// The removes the sweep makes, each naming every key column of its own table,
// so a delete reaches one row and never another library's.
func (c *Catalog) DeleteContributors(ctx context.Context, library string, paths []string) (int, error) {
	return c.apply(ctx, deleteByKey("contributors", "path", library, paths))
}

func (c *Catalog) DeleteContributorAliases(ctx context.Context, library string, keys []contributorAliasKey) (int, error) {
	statements := make([]statement, len(keys))
	for i, key := range keys {
		statements[i] = statement{
			sql:    `DELETE FROM contributor_aliases WHERE library = ? AND scheme = ? AND id = ?`,
			params: []any{library, key.Scheme, key.ID},
		}
	}
	return c.apply(ctx, statements)
}

func (c *Catalog) DeleteCredits(ctx context.Context, library string, keys []creditKey) (int, error) {
	statements := make([]statement, len(keys))
	for i, key := range keys {
		statements[i] = statement{
			sql:    `DELETE FROM credits WHERE library = ? AND item = ? AND billing = ?`,
			params: []any{library, key.Item, key.Billing},
		}
	}
	return c.apply(ctx, statements)
}

// The two composite keys the sweeps read back, each of them the row's own key
// columns after the library.
type contributorAliasKey struct {
	Scheme string
	ID     string
}

type creditKey struct {
	Item    string
	Billing int
}

// The keys travel through the sweep as one string, joined by the separator no
// path, scheme, or id holds, the way a link key does.
func contributorAliasSeenKey(row contributorAliasRow) string {
	return row.Scheme + linkKeySeparator + row.ID
}

func creditSeenKey(row creditRow) string {
	return row.Item + linkKeySeparator + strconv.Itoa(row.Billing)
}

func contributorAliasKeys(keys []string) []contributorAliasKey {
	out := make([]contributorAliasKey, len(keys))
	for i, key := range keys {
		scheme, id, _ := strings.Cut(key, linkKeySeparator)
		out[i] = contributorAliasKey{Scheme: scheme, ID: id}
	}
	return out
}

func creditKeys(keys []string) []creditKey {
	out := make([]creditKey, len(keys))
	for i, key := range keys {
		item, billing, _ := strings.Cut(key, linkKeySeparator)
		number, _ := strconv.Atoi(billing)
		out[i] = creditKey{Item: item, Billing: number}
	}
	return out
}

// The reads of the rows this library holds that the current epoch did not
// mark, one bounded batch, with the two key columns joined the way the mark
// joined them. SQL rebuilds the identical string with char(31).
func contributorAliasPruneSQL() string {
	return `SELECT scheme || char(31) || id FROM contributor_aliases` +
		` WHERE library = ?` +
		` AND ` + unmarkedClause(seenContributorAlias, `scheme || char(31) || id`) +
		` LIMIT ?`
}

func creditPruneSQL() string {
	return `SELECT item || char(31) || billing FROM credits` +
		` WHERE library = ?` +
		` AND ` + unmarkedClause(seenCredit, `item || char(31) || billing`) +
		` LIMIT ?`
}

// scopedCreditPruneSQL selects the credits of one title folder that the
// current epoch did not mark. A rescan reaches them through the title
// row the folder holds, so this sweep runs before the item sweeps take
// that row, the way the genre sweep does. An .nfo file that lists fewer
// people than before leaves its higher billings unmarked, and this sweep
// removes them.
func scopedCreditPruneSQL() string {
	scope := func(table string) string {
		return `SELECT id FROM ` + table + ` WHERE library = ? AND ` + pathScopeClause("path")
	}
	return `SELECT item || char(31) || billing FROM credits` +
		` WHERE library = ?` +
		` AND ` + unmarkedClause(seenCredit, `item || char(31) || billing`) +
		` AND item IN (` + scope("movies") + ` UNION ` + scope("series") + `)` +
		` LIMIT ?`
}

func scopedCreditPruneParams(library, folder string, epoch int64) []any {
	params := []any{library, epoch}
	for range 2 {
		params = append(params, library)
		params = append(params, pathScopeParams(folder)...)
	}
	return append(params, pruneBatch)
}

// One bounded batch of one library's credits, and one of its contributor
// aliases, for the whole-library sweep. Each joins its two key columns
// the way the prune reads join them.
func librarySweepCreditSQL() string {
	return `SELECT item || char(31) || billing FROM credits WHERE library = ? LIMIT ?`
}

func librarySweepContributorAliasSQL() string {
	return `SELECT scheme || char(31) || id FROM contributor_aliases WHERE library = ? LIMIT ?`
}
