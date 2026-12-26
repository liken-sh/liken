package main

// This file runs the scanner's own SQL against a real SQLite database
// loaded with the shipped schema, so the mark-and-sweep is proved against
// the column names, the key spaces, and the joins of the catalog, and
// not against a fake that reads the statements by keyword. A query that
// names a column the schema does not have fails here.

import (
	"bytes"
	"context"
	"database/sql"
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"
)

// memoryStore is a copy of the catalog in memory. It has no triggers and no
// agent, so it makes a test of the rows fast. The tests of storefile_test.go
// and containercatalog_test.go use a Database that sqlite-operator made.
type memoryStore struct {
	db *sql.DB

	mutex sync.Mutex
	// The most statements that one transaction had, so a test reads the
	// bound of a sweep in batches.
	largestBatch int
	// Every write that changed a row, in order. The place in the list is the
	// sequence of the write.
	edits []string
	// A channel the next write closes, which every follower waits on.
	written chan struct{}
	// How many reads, and how many writes, the store answers before it refuses
	// every later one. Zero answers every request, and a positive number is what
	// a test sets to stop a walk or a sweep at one of its steps.
	queriesLeft      int
	transactionsLeft int
}

var (
	_ storeCopy = (*memoryStore)(nil)
	_ markStore = (*memoryStore)(nil)
)

// memorySite is the one copy that a memoryStore is.
const memorySite = 1

// newSQLiteCatalog is a catalog over an empty database with the shipped schema.
func newSQLiteCatalog(t *testing.T) (*Catalog, *memoryStore) {
	t.Helper()
	store := memoryOver(openEmptyCatalog(t))
	return catalogOver(store), store
}

func memoryOver(db *sql.DB) *memoryStore {
	return &memoryStore{db: db, written: make(chan struct{})}
}

func (m *memoryStore) apply(ctx context.Context, statements []statement) (writeMade, error) {
	if m.refuses(&m.transactionsLeft) {
		return writeMade{}, errRefused
	}
	tx, err := m.db.BeginTx(ctx, nil)
	if err != nil {
		return writeMade{}, err
	}
	defer tx.Rollback()
	applied := 0
	var changed []string
	for _, each := range statements {
		outcome, err := tx.ExecContext(ctx, each.sql, each.params...)
		if err != nil {
			return writeMade{}, err
		}
		if affected, _ := outcome.RowsAffected(); affected > 0 {
			applied += int(affected)
			changed = append(changed, each.sql)
		}
	}
	if err := tx.Commit(); err != nil {
		return writeMade{}, err
	}
	m.mutex.Lock()
	defer m.mutex.Unlock()
	m.largestBatch = max(m.largestBatch, len(statements))
	before := int64(len(m.edits))
	m.edits = append(m.edits, changed...)
	if len(changed) > 0 {
		close(m.written)
		m.written = make(chan struct{})
	}
	return writeMade{applied: applied, actor: siteName(memorySite), after: before, version: int64(len(m.edits))}, nil
}

func (m *memoryStore) query(ctx context.Context, read statement,
	columns func(names []string), row func(cells []any) error) (cursor, error) {
	if m.refuses(&m.queriesLeft) {
		return cursor{}, errRefused
	}
	seen, _ := m.state()
	names, rows, err := m.readAll(read.sql, read.params...)
	if err != nil {
		return cursor{}, err
	}
	if columns != nil {
		columns(names)
	}
	for _, cells := range rows {
		if err := row(cells); err != nil {
			return cursor{}, err
		}
	}
	return seen, nil
}

func (m *memoryStore) follow(ctx context.Context, table string, since cursor, opened, changed func()) error {
	opened()
	for {
		now, written := m.state()
		if m.changedSince(table, since.seq) {
			changed()
		}
		since = now
		select {
		case <-ctx.Done():
			return ctx.Err()
		case <-written:
		}
	}
}

func (m *memoryStore) subscribe(ctx context.Context, read statement,
	ready func(), row func(columns []string, cells []any, deleted bool)) error {
	var before []answerRow
	for first := true; ; first = false {
		_, written := m.state()
		columns, rows, err := m.readAll(read.sql, read.params...)
		if err != nil {
			return err
		}
		var now []answerRow
		for _, cells := range rows {
			now = append(now, answerRow{text: fmt.Sprintf("%#v", cells), cells: cells})
		}
		for _, gone := range missingFrom(now, before) {
			row(columns, gone.cells, true)
		}
		for _, arrived := range missingFrom(before, now) {
			row(columns, arrived.cells, false)
		}
		before = now
		if first && ready != nil {
			ready()
		}
		select {
		case <-ctx.Done():
			return ctx.Err()
		case <-written:
		}
	}
}

func (m *memoryStore) catchUp(ctx context.Context) (cursor, error) {
	now, _ := m.state()
	return now, ctx.Err()
}

func (m *memoryStore) waitDurable(ctx context.Context, _ writeMade, _ func(storeRow) bool) error {
	return ctx.Err()
}

// state is where the store is, and the channel that its next write closes.
func (m *memoryStore) state() (cursor, <-chan struct{}) {
	m.mutex.Lock()
	defer m.mutex.Unlock()
	return cursor{site: memorySite, seq: int64(len(m.edits))}, m.written
}

func (m *memoryStore) changedSince(table string, seq int64) bool {
	m.mutex.Lock()
	defer m.mutex.Unlock()
	return slices.ContainsFunc(m.edits[seq:], regexp.MustCompile(`\b`+table+`\b`).MatchString)
}

// refuses says whether a call is past the number the test allowed.
func (m *memoryStore) refuses(left *int) bool {
	m.mutex.Lock()
	defer m.mutex.Unlock()
	if *left == 0 {
		return false
	}
	*left--
	return *left == 0
}

// Reads one query into its columns and every row's cells.
func (m *memoryStore) readAll(query string, params ...any) ([]string, [][]any, error) {
	rows, err := m.db.Query(query, params...)
	if err != nil {
		return nil, nil, err
	}
	defer rows.Close()
	columns, _ := rows.Columns()
	var out [][]any
	for rows.Next() {
		cells := make([]any, len(columns))
		into := make([]any, len(columns))
		for i := range cells {
			into[i] = &cells[i]
		}
		if err := rows.Scan(into...); err != nil {
			return nil, nil, err
		}
		out = append(out, cells)
	}
	return columns, out, rows.Err()
}

// rowCount reads how many rows one table holds, so a test reads the
// survivors of a sweep.
func (a *memoryStore) rowCount(t *testing.T, table string) int {
	t.Helper()
	count := 0
	if err := a.db.QueryRow(`SELECT count(*) FROM ` + table).Scan(&count); err != nil {
		t.Fatal(err)
	}
	return count
}

// holdsItem reports whether one library still holds one item id. It
// names both, because an id identifies a row only inside its own
// library.
func (a *memoryStore) holdsItem(t *testing.T, table, library, id string) bool {
	t.Helper()
	count := 0
	if err := a.db.QueryRow(`SELECT count(*) FROM `+table+` WHERE library = ? AND id = ?`,
		library, id).Scan(&count); err != nil {
		t.Fatal(err)
	}
	return count > 0
}

// rowsFor reads how many rows of one table one library holds, the
// count a cross-library test reads to prove that one library's prune
// left the other library whole.
func (a *memoryStore) rowsFor(t *testing.T, table, library string) int {
	t.Helper()
	count := 0
	if err := a.db.QueryRow(`SELECT count(*) FROM `+table+` WHERE library = ?`, library).Scan(&count); err != nil {
		t.Fatal(err)
	}
	return count
}

// walkOfOneTitle is the rows one movie title folder produces: the item,
// one video file, the link between them, and the two aliases a provider
// id and a folder key give it.
func walkOfOneTitle(library, id, path, folderKey string) *walkResult {
	file := path + "/movie.mkv"
	return &walkResult{
		movies: []movieRow{{
			Id: id, Library: library, Kind: libraryKindMovies, Path: path, Title: id,
		}},
		files: []fileRow{{
			Path: file, Library: library, Present: true, Type: fileTypeVideo,
			Role: fileRolePrimary, Items: wholeItems(id),
		}},
		aliases: []aliasRow{
			{Alias: id, Library: library, Item: id, Source: aliasSourceProvider},
			{Alias: folderKey, Library: library, Item: id, Source: aliasSourceFolder},
		},
		genres: []genreRow{{Library: library, Item: id, Rank: 0, Genre: "Western"}},
		themes: []themeRow{{Library: library, Item: id, Theme: "heists", Kind: "movies", Name: "Heists",
			Score: 4, Evidence: []themePoint{{"class", 4, "heist film"}}}},
		titles: 1,
	}
}

// A full walk writes what it read and marks it, and the prune deletes
// the rows of the title the walk no longer found, in every table: the
// item, its file, the link between them, and its aliases. The other
// library's rows are out of scope and stand.
func TestPruneLibraryAgainstTheRealSchema(t *testing.T) {
	catalog, agent := newSQLiteCatalog(t)
	ctx := t.Context()
	if err := catalog.ensureSeen(ctx); err != nil {
		t.Fatal(err)
	}

	first := time.Now().Add(-time.Hour).UnixNano()
	for _, walk := range []*walkResult{
		walkOfOneTitle("house/movies", "movie:tmdb:1", "One (2001)", "movie:path:one-2001"),
		walkOfOneTitle("house/movies", "movie:tmdb:2", "Two (2002)", "movie:path:two-2002"),
		walkOfOneTitle("studio/films", "movie:tmdb:9", "Ninefold (2009)", "movie:path:ninefold-2009"),
	} {
		if err := flushWalk(ctx, catalog, walk, first); err != nil {
			t.Fatal(err)
		}
	}
	if got := agent.rowCount(t, "movies"); got != 3 {
		t.Fatalf("movies = %d, want the three seeded titles", got)
	}

	// The second walk of this library read the first title alone, so the
	// second title's rows carry the old epoch and leave.
	second := time.Now().UnixNano()
	if err := flushWalk(ctx, catalog, walkOfOneTitle("house/movies", "movie:tmdb:1", "One (2001)", "movie:path:one-2001"), second); err != nil {
		t.Fatal(err)
	}

	removed, err := pruneLibrary(ctx, catalog, "house/movies", second)
	if err != nil {
		t.Fatal(err)
	}
	// The departed title's item, its file, its link, its two aliases, its
	// genre, and its theme.
	if removed != 7 {
		t.Errorf("removed = %d, want the departed title's seven rows", removed)
	}
	if !agent.holdsItem(t, "movies", "house/movies", "movie:tmdb:1") {
		t.Error("the marked title was swept")
	}
	if agent.holdsItem(t, "movies", "house/movies", "movie:tmdb:2") {
		t.Error("the unmarked title stands")
	}
	if !agent.holdsItem(t, "movies", "studio/films", "movie:tmdb:9") {
		t.Error("the other library's title was swept")
	}
	if got := agent.rowCount(t, "files"); got != 2 {
		t.Errorf("files = %d, want the marked file and the other library's", got)
	}
	if got := agent.rowCount(t, "file_items"); got != 2 {
		t.Errorf("file_items = %d, want the links of the two surviving files", got)
	}
	if got := agent.rowCount(t, "aliases"); got != 4 {
		t.Errorf("aliases = %d, want the two aliases of each surviving title", got)
	}
	// The prune cleans the marks behind the current epoch, so the seen
	// table tracks the live catalog.
	if got := agent.rowCount(t, "seen"); got != 7 {
		t.Errorf("seen = %d, want only the marks of the current epoch", got)
	}
}

// A walk of a large library has a mark for every row of the catalog, and a
// sweep that read all of them for each table took a third of the walk.
func TestASweepLooksUpOneMarkForEachRow(t *testing.T) {
	for _, read := range []string{filePruneSQL(), itemPruneSQL("movies", "id", seenItem), contributorAliasPruneSQL()} {
		catalog, agent := newSQLiteCatalog(t)
		if err := catalog.ensureSeen(t.Context()); err != nil {
			t.Fatal(err)
		}
		_, steps, err := agent.readAll(`EXPLAIN QUERY PLAN `+read, "house/movies", 1, pruneBatch)
		if err != nil {
			t.Fatal(err)
		}
		if plan := fmt.Sprint(steps); !strings.Contains(plan, "SEARCH seen") || strings.Contains(plan, "SCAN seen") {
			t.Errorf("SQLite runs %q as %s, want a search of the marks", read, plan)
		}
	}
}

// A rescan reconciles one folder: the rows under it that the rescan did
// not mark leave, and every row outside it stands, whatever characters
// the folder name holds. The scope is a range over the path, so a name
// with a LIKE metacharacter in it needs no escape.
func TestPruneScopeAgainstTheRealSchema(t *testing.T) {
	catalog, agent := newSQLiteCatalog(t)
	ctx := t.Context()
	if err := catalog.ensureSeen(ctx); err != nil {
		t.Fatal(err)
	}

	first := time.Now().Add(-time.Hour).UnixNano()
	for _, walk := range []*walkResult{
		walkOfOneTitle("house/movies", "movie:tmdb:1", "100% Harbor (2020)", "movie:path:100-harbor-2020"),
		walkOfOneTitle("house/movies", "movie:tmdb:2", "100 Lanterns (2019)", "movie:path:100-lanterns-2019"),
	} {
		if err := flushWalk(ctx, catalog, walk, first); err != nil {
			t.Fatal(err)
		}
	}

	// The folder left the volume, so the rescan marks nothing and every
	// row under it is unmarked.
	removed, err := pruneScope(ctx, catalog, "house/movies", "100% Harbor (2020)", time.Now().UnixNano())
	if err != nil {
		t.Fatal(err)
	}
	if removed != 7 {
		t.Errorf("removed = %d, want the folder's seven rows", removed)
	}
	if agent.holdsItem(t, "movies", "house/movies", "movie:tmdb:1") {
		t.Error("the departed folder's title stands")
	}
	if !agent.holdsItem(t, "movies", "house/movies", "movie:tmdb:2") {
		t.Error("a title outside the folder was swept")
	}
	if got := agent.rowCount(t, "files"); got != 1 {
		t.Errorf("files = %d, want the file outside the folder", got)
	}
	if got := agent.rowCount(t, "aliases"); got != 2 {
		t.Errorf("aliases = %d, want the aliases outside the folder", got)
	}
}

// The alias and item key spaces stay separate under one prune, so a
// title that gained a provider id loses its old path-derived item row
// and keeps the alias that resolves the old id to the new one.
func TestTheKeySpacesSeparateAnAliasFromAnItemAgainstTheRealSchema(t *testing.T) {
	catalog, agent := newSQLiteCatalog(t)
	ctx := t.Context()
	if err := catalog.ensureSeen(ctx); err != nil {
		t.Fatal(err)
	}

	// The first walk read the folder with no .nfo file, so its id is the
	// folder key.
	if err := flushWalk(ctx, catalog, walkOfOneTitle("house/movies", "movie:path:one-2001", "One (2001)", "movie:path:one-2001"), time.Now().Add(-time.Hour).UnixNano()); err != nil {
		t.Fatal(err)
	}

	// The .nfo file arrived, so the title's id is now the provider id and
	// the old id is one of its aliases.
	second := time.Now().UnixNano()
	if err := flushWalk(ctx, catalog, walkOfOneTitle("house/movies", "movie:tmdb:1", "One (2001)", "movie:path:one-2001"), second); err != nil {
		t.Fatal(err)
	}
	if _, err := pruneLibrary(ctx, catalog, "house/movies", second); err != nil {
		t.Fatal(err)
	}

	if agent.holdsItem(t, "movies", "house/movies", "movie:path:one-2001") {
		t.Error("the stale path-derived item stands, so the catalog holds the title twice")
	}
	if !agent.holdsItem(t, "movies", "house/movies", "movie:tmdb:1") {
		t.Error("the provider-derived item was swept")
	}
	if got := agent.rowCount(t, "aliases"); got != 2 {
		t.Errorf("aliases = %d, want the provider id and the folder key", got)
	}
}

// The namespace's tables hold every library, so two libraries can carry a
// title under the same provider id at the same relative path. The library
// leads every key, so the two are two rows in every table and neither
// walk overwrites the other.
func TestTwoLibrariesHoldTheSameIdAndPathAgainstTheRealSchema(t *testing.T) {
	catalog, agent := newSQLiteCatalog(t)
	ctx := t.Context()
	if err := catalog.ensureSeen(ctx); err != nil {
		t.Fatal(err)
	}

	for _, library := range []string{"house/movies", "studio/films"} {
		walk := walkOfOneTitle(library, "movie:tmdb:1", "One (2001)", "movie:path:one-2001")
		if err := flushWalk(ctx, catalog, walk, time.Now().Add(-time.Hour).UnixNano()); err != nil {
			t.Fatal(err)
		}
	}

	for _, table := range []struct {
		name string
		want int
	}{
		{"movies", 1}, {"files", 1}, {"file_items", 1}, {"aliases", 2},
	} {
		for _, library := range []string{"house/movies", "studio/films"} {
			if got := agent.rowsFor(t, table.name, library); got != table.want {
				t.Errorf("%s of %s = %d, want %d", table.name, library, got, table.want)
			}
		}
		if got := agent.rowCount(t, table.name); got != 2*table.want {
			t.Errorf("%s = %d, want the rows of both libraries", table.name, got)
		}
	}
}

// seedTwoLibraries writes the same two titles into two libraries, at the
// same relative paths and under the same provider ids, and marks them all
// with one epoch.
func seedTwoLibraries(t *testing.T, catalog *Catalog, epoch int64) {
	t.Helper()
	for _, library := range []string{"house/movies", "studio/films"} {
		for _, title := range []struct{ id, path, key string }{
			{"movie:tmdb:1", "One (2001)", "movie:path:one-2001"},
			{"movie:tmdb:2", "Two (2002)", "movie:path:two-2002"},
		} {
			walk := walkOfOneTitle(library, title.id, title.path, title.key)
			if err := flushWalk(t.Context(), catalog, walk, epoch); err != nil {
				t.Fatal(err)
			}
		}
	}
}

// libraryRows is the row count of each table one seeded library holds, the
// shape a cross-library test reads back after the other library's prune.
func libraryRows(t *testing.T, agent *memoryStore, library string) map[string]int {
	t.Helper()
	rows := map[string]int{}
	for _, table := range []string{"movies", "files", "file_items", "aliases"} {
		rows[table] = agent.rowsFor(t, table, library)
	}
	return rows
}

// A full walk and its prune reach one library alone. The other library
// holds the same ids at the same paths, and every one of its rows stands.
func TestPruneLibraryLeavesTheOtherLibrarysIdenticalRows(t *testing.T) {
	catalog, agent := newSQLiteCatalog(t)
	ctx := t.Context()
	if err := catalog.ensureSeen(ctx); err != nil {
		t.Fatal(err)
	}
	seedTwoLibraries(t, catalog, time.Now().Add(-time.Hour).UnixNano())
	before := libraryRows(t, agent, "studio/films")

	// The next walk of this library read the first title alone, so the
	// second title's rows carry the old epoch and leave.
	second := time.Now().UnixNano()
	walk := walkOfOneTitle("house/movies", "movie:tmdb:1", "One (2001)", "movie:path:one-2001")
	if err := flushWalk(ctx, catalog, walk, second); err != nil {
		t.Fatal(err)
	}

	removed, err := pruneLibrary(ctx, catalog, "house/movies", second)
	if err != nil {
		t.Fatal(err)
	}
	if removed != 7 {
		t.Errorf("removed = %d, want the departed title's seven rows", removed)
	}
	if !agent.holdsItem(t, "movies", "house/movies", "movie:tmdb:1") {
		t.Error("the marked title was swept")
	}
	if agent.holdsItem(t, "movies", "house/movies", "movie:tmdb:2") {
		t.Error("the unmarked title stands")
	}
	after := libraryRows(t, agent, "studio/films")
	for table, want := range before {
		if after[table] != want {
			t.Errorf("%s of the other library = %d, want the %d it held before the prune", table, after[table], want)
		}
	}
}

// A rescan of one folder reaches one library alone. The other library
// holds a folder of the same name, and every row under it stands.
func TestPruneScopeLeavesTheOtherLibrarysFolder(t *testing.T) {
	catalog, agent := newSQLiteCatalog(t)
	ctx := t.Context()
	if err := catalog.ensureSeen(ctx); err != nil {
		t.Fatal(err)
	}
	seedTwoLibraries(t, catalog, time.Now().Add(-time.Hour).UnixNano())
	before := libraryRows(t, agent, "studio/films")

	// The folder left this library's volume, so the rescan marks nothing
	// and every row under it is unmarked.
	removed, err := pruneScope(ctx, catalog, "house/movies", "One (2001)", time.Now().UnixNano())
	if err != nil {
		t.Fatal(err)
	}
	if removed != 7 {
		t.Errorf("removed = %d, want the folder's seven rows", removed)
	}
	if agent.holdsItem(t, "movies", "house/movies", "movie:tmdb:1") {
		t.Error("the departed folder's title stands")
	}
	if !agent.holdsItem(t, "movies", "house/movies", "movie:tmdb:2") {
		t.Error("a title outside the folder was swept")
	}
	if !agent.holdsItem(t, "movies", "studio/films", "movie:tmdb:1") {
		t.Error("the other library's folder of the same name was swept")
	}
	after := libraryRows(t, agent, "studio/films")
	for table, want := range before {
		if after[table] != want {
			t.Errorf("%s of the other library = %d, want the %d it held before the prune", table, after[table], want)
		}
	}
}

// A prune whose catalog stops answering stops where it stopped. It reports
// the error and the rows it removed up to that point, so the next walk
// finishes the sweep rather than reading a count that lies. Every step of the
// sweep answers the same way, whichever one fails.
func TestPruneLibraryStopsAtTheStepItsCatalogRefuses(t *testing.T) {
	// The sweep reads once per table plus the count of marks, and the
	// franchise tables are the last of them.
	for step := 1; step <= 20; step++ {
		t.Run(fmt.Sprintf("the read %d of the sweep", step), func(t *testing.T) {
			catalog, agent := newSQLiteCatalog(t)
			ctx := t.Context()
			epoch := seedOnePrunableTitle(t, catalog, agent)
			agent.queriesLeft = step

			removed, err := pruneLibrary(ctx, catalog, "house/movies", epoch)

			if err == nil {
				t.Fatalf("the prune removed %d rows and reported no error, want the refused read", removed)
			}
			if removed < 0 || removed > 7 {
				t.Errorf("removed = %d, want the rows it took before the read it could not make", removed)
			}
		})
	}
}

// A refused write stops the prune the same way a refused read does: the
// streams and the marks of a file, the file, each item table, and the
// cleanup of the walk's marks all report the refusal.
func TestPruneLibraryStopsAtTheWriteItsCatalogRefuses(t *testing.T) {
	for step := 1; step <= 8; step++ {
		t.Run(fmt.Sprintf("the write %d of the sweep", step), func(t *testing.T) {
			catalog, agent := newSQLiteCatalog(t)
			epoch := seedOnePrunableTitle(t, catalog, agent)
			agent.transactionsLeft = step

			removed, err := pruneLibrary(t.Context(), catalog, "house/movies", epoch)

			if err == nil {
				t.Fatalf("the prune removed %d rows and reported no error, want the refused write", removed)
			}
		})
	}
}

// One library with one title the next walk did not mark, and the epoch that
// walk carried. The other library's identical rows stand beside it, so a
// sweep that reaches too far is visible.
func seedOnePrunableTitle(t *testing.T, catalog *Catalog, agent *memoryStore) int64 {
	t.Helper()
	ctx := t.Context()
	if err := catalog.ensureSeen(ctx); err != nil {
		t.Fatal(err)
	}
	first := time.Now().Add(-time.Hour).UnixNano()
	for _, walk := range []*walkResult{
		walkOfOneTitle("house/movies", "movie:tmdb:1", "One (2001)", "movie:path:one-2001"),
		walkOfOneTitle("house/movies", "movie:tmdb:2", "Two (2002)", "movie:path:two-2002"),
	} {
		if err := flushWalk(ctx, catalog, walk, first); err != nil {
			t.Fatal(err)
		}
	}
	second := time.Now().UnixNano()
	if err := flushWalk(ctx, catalog,
		walkOfOneTitle("house/movies", "movie:tmdb:1", "One (2001)", "movie:path:one-2001"),
		second); err != nil {
		t.Fatal(err)
	}
	if got := agent.rowCount(t, "movies"); got != 2 {
		t.Fatalf("movies = %d, want the two seeded titles", got)
	}
	return second
}

// A scoped prune whose catalog stops answering stops where it stopped, the
// way the whole-library sweep does. A webhook rescan then leaves the folder's
// rows for the next walk.
func TestPruneScopeStopsAtTheStepItsCatalogRefuses(t *testing.T) {
	for step := 1; step <= 7; step++ {
		t.Run(fmt.Sprintf("the read %d of the sweep", step), func(t *testing.T) {
			catalog, agent := newSQLiteCatalog(t)
			ctx := t.Context()
			epoch := seedOnePrunableTitle(t, catalog, agent)
			agent.queriesLeft = step

			removed, err := pruneScope(ctx, catalog, "house/movies", "Two (2002)", epoch)

			if err == nil {
				t.Fatalf("the prune removed %d rows and reported no error, want the refused read", removed)
			}
		})
	}
}

// A full walk whose catalog refuses a write fails the Job and prunes nothing,
// so the rows the last good walk left stand. Every write of the walk answers
// the same way, whichever one is refused.
func TestTheFullWalkFailsAndPrunesNothingOnARefusedWrite(t *testing.T) {
	for step := 1; step <= 4; step++ {
		t.Run(fmt.Sprintf("the write %d of the walk", step), func(t *testing.T) {
			scan, agent := sqliteScanner(t, titleTree(t, "One (2001)", "Two (2002)"))
			seeded := time.Now().Add(-time.Hour).UnixNano()
			if err := scan.catalog.ensureSeen(t.Context()); err != nil {
				t.Fatal(err)
			}
			if err := flushWalk(t.Context(), scan.catalog,
				walkOfOneTitle("house/movies", "movie:tmdb:9", "Ninefold (2009)", "movie:path:ninefold-2009"),
				seeded); err != nil {
				t.Fatal(err)
			}
			agent.transactionsLeft = step

			err := scan.fullWalk(t.Context())

			if err == nil {
				t.Fatal("the walk finished, want it failed on the refused write")
			}
			if !agent.holdsItem(t, "movies", "house/movies", "movie:tmdb:9") {
				t.Error("the seeded title was swept by a walk that could not write")
			}
		})
	}
}

// A rescan of one folder whose catalog refuses a step reports which step, so
// the pod log names it. The rescan writes no count when it could not finish,
// because a partial count would move the library's numbers.
func TestTheRescanReportsTheStepItsCatalogRefused(t *testing.T) {
	for step := 1; step <= 3; step++ {
		t.Run(fmt.Sprintf("the write %d of the rescan", step), func(t *testing.T) {
			root := titleTree(t, "One (2001)")
			scan, agent := sqliteScanner(t, root)
			agent.transactionsLeft = step

			_, _, _, err := rescanFolder(t.Context(), scan.catalog, scan.folderScan(),
				filepath.Join(root, "One (2001)"))

			if err == nil {
				t.Fatal("the rescan finished, want it failed on the refused write")
			}
		})
	}
}

// Two folders whose .nfo files hold one provider id are one title in the
// catalog, because the id is the item's key. The walk reports the titles the
// catalog holds and the folders it read, so the number in the log is the
// number the Library's status carries.
func TestTheWalkReportsTheTitlesTheCatalogHoldsAndTheFoldersItRead(t *testing.T) {
	root := t.TempDir()
	for _, folder := range []string{"The Long Survey (1982)", "The Long Survey (1982) [4K]"} {
		writeFile(t, filepath.Join(root, folder, "movie.mkv"), "x")
		writeFile(t, filepath.Join(root, folder, "movie.nfo"),
			"<movie><title>The Long Survey</title><year>1982</year>"+
				"<uniqueid type=\"tmdb\">1002</uniqueid></movie>")
	}
	scan, agent := sqliteScanner(t, root)
	log := &bytes.Buffer{}
	scan.log = log

	if err := scan.fullWalk(t.Context()); err != nil {
		t.Fatal(err)
	}

	if held := agent.rowsFor(t, "movies", "house/movies"); held != 1 {
		t.Fatalf("movies holds %d rows, want the one title the two folders name", held)
	}
	if !strings.Contains(log.String(), "1 titles from 2 folders") {
		t.Errorf("the log reads %q, want the one title the catalog holds from the two folders",
			log.String())
	}
}

// A folder the scanner cannot stat is not a folder that left the volume. A
// rescan of it writes nothing and sweeps nothing, so a share that refuses one
// directory for a moment never empties a title's rows. The failure reaches
// the caller, which fails the Job and retries.
func TestARescanSweepsNothingForAFolderItCannotStat(t *testing.T) {
	root := t.TempDir()
	writeFile(t, filepath.Join(root, "One (2001)", "movie.mkv"), "x")
	scan, agent := sqliteScanner(t, root)
	folder := filepath.Join(root, "One (2001)")
	if _, _, _, err := rescanFolder(t.Context(), scan.catalog, scan.folderScan(), folder); err != nil {
		t.Fatal(err)
	}
	if held := agent.rowsFor(t, "movies", "house/movies"); held != 1 {
		t.Fatalf("movies holds %d rows, want the one the first rescan wrote", held)
	}

	// The share refuses the directory that holds the title, so every stat
	// of the title's own folder fails.
	if err := os.Chmod(root, 0o000); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = os.Chmod(root, 0o755) })
	_, removed, _, err := rescanFolder(t.Context(), scan.catalog, scan.folderScan(), folder)

	if err == nil {
		t.Error("the rescan reported no error for a folder it could not read")
	}
	if removed != 0 {
		t.Errorf("the rescan removed %d rows, want none", removed)
	}
	if held := agent.rowsFor(t, "movies", "house/movies"); held != 1 {
		t.Errorf("movies holds %d rows, want the title the volume still has", held)
	}
}

// A credit the folder no longer names leaves the catalog on a rescan of that
// folder, the way a genre does. A folder's credits key on its title's own id,
// so a scoped sweep reaches them through the title row.
func TestARescanSweepsACreditTheFolderNoLongerNames(t *testing.T) {
	catalog, agent := newSQLiteCatalog(t)
	ctx := t.Context()
	if err := catalog.ensureSeen(ctx); err != nil {
		t.Fatal(err)
	}
	credited := func(billing int) *walkResult {
		walk := walkOfOneTitle("house/movies", "movie:tmdb:1", "One (2001)", "movie:path:one-2001")
		for i := range billing {
			walk.credits = append(walk.credits, creditRow{
				Library: "house/movies", Item: "movie:tmdb:1", Billing: i,
				Contributor: ".contributors/person", Name: "A Person", Part: creditPartActor,
			})
		}
		return walk
	}
	if err := flushWalk(ctx, catalog, credited(3), time.Now().Add(-time.Hour).UnixNano()); err != nil {
		t.Fatal(err)
	}
	if held := agent.rowsFor(t, "credits", "house/movies"); held != 3 {
		t.Fatalf("credits holds %d rows, want the three the folder named", held)
	}

	epoch := time.Now().UnixNano()
	if err := flushWalk(ctx, catalog, credited(1), epoch); err != nil {
		t.Fatal(err)
	}
	if _, err := pruneScope(ctx, catalog, "house/movies", "One (2001)", epoch); err != nil {
		t.Fatal(err)
	}

	if held := agent.rowsFor(t, "credits", "house/movies"); held != 1 {
		t.Errorf("credits holds %d rows, want the one the folder names now", held)
	}
}
