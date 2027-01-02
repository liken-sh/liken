package main

// These tests write a store that sqlite-operator made, so its schema, its
// triggers, and its counter are the real ones. Only the agent on the socket
// is the fake of sqlite-operator.

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"sync"
	"testing"
	"testing/synctest"

	"github.com/liken-sh/liken/sqlite-operator/notify"
	"github.com/liken-sh/liken/sqlite-operator/notify/notifytest"
	"github.com/liken-sh/liken/sqlite-operator/store"
)

// testDatabase makes the volume of a Database with the schema of the file.
func testDatabase(t *testing.T, schemaPath string) string {
	t.Helper()
	text, err := os.ReadFile(schemaPath)
	if err != nil {
		t.Fatal(err)
	}
	schema, err := store.ReadSchema(t.Context(), string(text))
	if err != nil {
		t.Fatal(err)
	}
	dir := t.TempDir()
	made, err := store.Open(t.Context(), store.Options{
		Dir: dir, Schema: schema, BootID: "00000000-0000-4000-8000-000000000001"})
	if err != nil {
		t.Fatal(err)
	}
	if err := made.Close(); err != nil {
		t.Fatal(err)
	}
	return dir
}

// openTestStore opens the volume, with a fake agent that has the State of the
// file. The test calls Changed after a write.
func openTestStore(t *testing.T, dir string) (*storeFile, *notifytest.Server) {
	t.Helper()
	file, err := openStoreFile(t.Context(), "catalog", dir, "")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(file.close)
	agent := notifytest.NewFor(func() notify.State {
		state, err := notify.ReadState(context.Background(), file.reader)
		if err != nil {
			t.Error(err)
		}
		return state
	})
	t.Cleanup(agent.Stop)
	file.agent = agent.Client()
	return file, agent
}

func writeGenre(item, genre string) statement {
	return statement{
		sql: `INSERT INTO genres (library, item, rank, genre) VALUES ('media/films', ?, 0, ?)` +
			` ON CONFLICT (library, item, rank) DO UPDATE SET genre = excluded.genre`,
		params: []any{item, genre},
	}
}

var genresOfFilms = statement{sql: `SELECT item, genre FROM genres WHERE library = ? ORDER BY item`, params: []any{"media/films"}}

// answered returns the rows of a read, each as its cells with spaces between.
func answered(t *testing.T, held storeCopy, read statement) []string {
	t.Helper()
	var rows []string
	if _, err := held.query(t.Context(), read, nil, func(cells []any) error {
		rows = append(rows, strings.TrimSuffix(fmt.Sprintln(cells...), "\n"))
		return nil
	}); err != nil {
		t.Fatal(err)
	}
	return rows
}

func wrote(t *testing.T, held storeCopy, statements ...statement) writeMade {
	t.Helper()
	made, err := held.apply(t.Context(), statements)
	if err != nil {
		t.Fatal(err)
	}
	return made
}

func TestAWriteToTheFileHasTheNameOfItsEdits(t *testing.T) {
	file, _ := openTestStore(t, testDatabase(t, catalogSchemaPath))

	first := wrote(t, file, writeGenre("movie:tmdb:1", "Drama"), writeGenre("movie:tmdb:2", "Crime"))
	same := wrote(t, file, writeGenre("movie:tmdb:1", "Drama"))
	later := wrote(t, file, writeGenre("movie:tmdb:1", "Comedy"))

	if first.applied != 2 || first.version != first.after+2 {
		t.Errorf("the first write is %+v, want two rows and two edits", first)
	}
	if same.changed() || same.version != first.version {
		t.Errorf("a write of what is there is %+v, want no edit after %d", same, first.version)
	}
	if later.after != first.version || later.version != first.version+1 || later.actor != first.actor {
		t.Errorf("the later write is %+v, want one edit after %+v", later, first)
	}
}

func TestAFailedWriteLeavesNothing(t *testing.T) {
	file, _ := openTestStore(t, testDatabase(t, catalogSchemaPath))

	_, err := file.apply(t.Context(), []statement{
		writeGenre("movie:tmdb:1", "Drama"),
		{sql: `INSERT INTO genres (library, item, rank, genre) VALUES ('media/films', 'movie:tmdb:2', NULL, 'Secret')`},
	})

	if err == nil || strings.Contains(err.Error(), "Secret") || strings.Contains(err.Error(), "tmdb") {
		t.Errorf("the write answered %v, want an error that has no value of a row", err)
	}
	wrote(t, file, writeGenre("movie:tmdb:3", "Crime"))
	if got, want := answered(t, file, genresOfFilms), []string{"movie:tmdb:3 Crime"}; !slices.Equal(got, want) {
		t.Errorf("the file has %q, want %q", got, want)
	}
}

func TestAWriteThatWaitsForItsTurnEndsWithItsContext(t *testing.T) {
	file, _ := openTestStore(t, testDatabase(t, catalogSchemaPath))
	ended, end := context.WithCancel(t.Context())
	end()

	err := file.writer.transact(t.Context(), func(runner) error {
		_, err := file.apply(ended, []statement{writeGenre("movie:tmdb:1", "Drama")})
		return err
	})

	if !errors.Is(err, context.Canceled) {
		t.Errorf("the write answered %v, want the error of its context", err)
	}
}

// Two containers of a pod, or the pods of two libraries, write one file.
func TestTwoProgramsWriteOneFile(t *testing.T) {
	dir := testDatabase(t, catalogSchemaPath)
	first, _ := openTestStore(t, dir)
	second, _ := openTestStore(t, dir)

	var writing sync.WaitGroup
	for at, file := range []*storeFile{first, second, first, second} {
		writing.Go(func() {
			for n := range 25 {
				if _, err := file.apply(t.Context(), []statement{writeGenre(fmt.Sprintf("movie:tmdb:%d-%d", at, n), "Drama")}); err != nil {
					t.Error(err)
				}
			}
		})
	}
	writing.Wait()

	if got := len(answered(t, first, genresOfFilms)); got != 100 {
		t.Errorf("the file has %d rows, want 100", got)
	}
}

// SQLite compiles the triggers of a table with each statement, so a walk that
// does not keep its statements takes about ten times as long.
func TestAWriterKeepsItsStatementsAcrossTransactions(t *testing.T) {
	file, _ := openTestStore(t, testDatabase(t, catalogSchemaPath))
	first := writeGenre("movie:tmdb:1", "Drama")
	wrote(t, file, first)
	compiled := file.writer.kept[first.sql]

	wrote(t, file, writeGenre("movie:tmdb:2", "Crime"))

	if len(file.writer.kept) != 1 || compiled == nil || file.writer.kept[first.sql] != compiled {
		t.Errorf("the writer keeps %d statements, want the one it compiled first", len(file.writer.kept))
	}
}

// Without its log, the copy of the machine is damaged. The user of the test
// may delete it, as root may in a pod.
func TestTheLastConnectionLeavesTheLog(t *testing.T) {
	dir := testDatabase(t, catalogSchemaPath)
	file, err := openStoreFile(t.Context(), "catalog", dir, "")
	if err != nil {
		t.Fatal(err)
	}
	wrote(t, file, writeGenre("movie:tmdb:1", "Drama"))

	file.close()

	if _, err := os.Stat(filepath.Join(dir, storeFileName+"-wal")); err != nil {
		t.Errorf("the log is gone: %v", err)
	}
}

// A statement has as many placeholders as values, so a long run sends more
// texts than a connection keeps.
func TestAWriterForgetsStatementsWhenItHasTooMany(t *testing.T) {
	file, _ := openTestStore(t, testDatabase(t, catalogSchemaPath))
	var statements []statement
	for n := range maxKeptStatements + 10 {
		statements = append(statements, statement{sql: fmt.Sprintf(`DELETE FROM genres WHERE rank = %d`, n)})
	}

	wrote(t, file, statements...)

	if got := len(file.writer.kept); got > maxKeptStatements {
		t.Errorf("the writer keeps %d statements, want at most %d", got, maxKeptStatements)
	}
}

func TestAReadOfTheFile(t *testing.T) {
	file, _ := openTestStore(t, testDatabase(t, catalogSchemaPath))
	made := wrote(t, file, writeGenre("movie:tmdb:1", "Drama"))

	var columns []string
	var cells []any
	seen, err := file.query(t.Context(), statement{sql: `SELECT item, rank, NULL AS none, 0.5 AS half FROM genres`},
		func(names []string) { columns = names },
		func(row []any) error { cells = row; return nil })

	if err != nil {
		t.Fatal(err)
	}
	if want := []string{"item", "rank", "none", "half"}; !slices.Equal(columns, want) {
		t.Errorf("the columns are %q, want %q", columns, want)
	}
	if want := []any{"movie:tmdb:1", int64(0), nil, 0.5}; !slices.Equal(cells, want) {
		t.Errorf("the cells are %#v, want %#v", cells, want)
	}
	if !isAfter(seen, made) {
		t.Errorf("the read saw %+v, want the state after %+v", seen, made)
	}
}

// isAfter says whether this is the state of the copy that the write left.
func isAfter(seen cursor, made writeMade) bool {
	return strconv.FormatInt(seen.site, 10) == made.actor && seen.seq == made.version
}

func TestAReadEndsWithTheErrorOfItsCaller(t *testing.T) {
	file, _ := openTestStore(t, testDatabase(t, catalogSchemaPath))
	enough := errors.New("enough")

	_, err := file.query(t.Context(), statement{sql: `SELECT 1`}, nil, func([]any) error { return enough })

	if !errors.Is(err, enough) {
		t.Errorf("the read answered %v, want the error of its caller", err)
	}
}

// A volume that is not mounted is an empty directory. SQLite would make a
// file there, which no agent has.
func TestAStoreThatIsNotThereIsAnError(t *testing.T) {
	dir := t.TempDir()

	if _, err := openStoreFile(t.Context(), "catalog", dir, ""); err == nil {
		t.Error("an empty directory opened as a store, want an error")
	}

	if made, _ := os.ReadDir(dir); len(made) != 0 {
		t.Errorf("the directory has %v now, want nothing", made)
	}
}

func TestAFollowerHearsOfEachChangeOfItsTable(t *testing.T) {
	dir := testDatabase(t, catalogSchemaPath)
	synctest.Test(t, func(t *testing.T) {
		file, agent := openTestStore(t, dir)
		before, err := file.query(t.Context(), statement{sql: `SELECT 1`}, nil, func([]any) error { return nil })
		if err != nil {
			t.Fatal(err)
		}
		wrote(t, file, writeGenre("movie:tmdb:1", "Drama"))
		opened, changes := 0, 0
		go file.follow(t.Context(), "genres", before, func() { opened++ }, func() { changes++ })

		synctest.Wait()
		if opened != 1 || changes != 1 {
			t.Errorf("opened %d times with %d changes, want the change after the cursor at once", opened, changes)
		}
		wrote(t, file, statement{sql: `INSERT INTO sets (library, id) VALUES ('media/films', 'set:tmdb:1')`})
		agent.Changed()
		synctest.Wait()
		if changes != 1 {
			t.Errorf("heard of %d changes, want none for another table", changes)
		}
		wrote(t, file, statement{sql: `DELETE FROM genres`})
		agent.Changed()
		synctest.Wait()
		if changes != 2 {
			t.Errorf("heard of %d changes, want 2 after the delete", changes)
		}
	})
}

// A cursor of a copy that is gone says nothing about this one.
func TestAFollowerOfAnotherCopyReadsAgain(t *testing.T) {
	dir := testDatabase(t, catalogSchemaPath)
	synctest.Test(t, func(t *testing.T) {
		file, _ := openTestStore(t, dir)
		wrote(t, file, writeGenre("movie:tmdb:1", "Drama"))
		changes := 0
		go file.follow(t.Context(), "genres", cursor{site: 1, seq: 1000}, func() {}, func() { changes++ })

		synctest.Wait()

		if changes != 1 {
			t.Errorf("heard of %d changes, want 1", changes)
		}
	})
}

func TestASubscriptionReportsWhatDiffers(t *testing.T) {
	dir := testDatabase(t, catalogSchemaPath)
	synctest.Test(t, func(t *testing.T) {
		file, agent := openTestStore(t, dir)
		wrote(t, file, writeGenre("movie:tmdb:1", "Drama"), writeGenre("movie:tmdb:2", "Crime"))
		var heard []string
		go file.subscribe(t.Context(), genresOfFilms, func() { heard = append(heard, "ready") },
			func(columns []string, cells []any, deleted bool) {
				item, _ := cellNamed(columns, cells, "item")
				genre, _ := cellNamed(columns, cells, "genre")
				heard = append(heard, fmt.Sprint(item, " ", genre, " ", deleted))
			})
		synctest.Wait()
		wrote(t, file, writeGenre("movie:tmdb:1", "Comedy"))
		agent.Changed()
		synctest.Wait()
		wrote(t, file, statement{sql: `DELETE FROM genres WHERE item = 'movie:tmdb:2'`})
		agent.Changed()
		synctest.Wait()

		want := []string{
			"movie:tmdb:1 Drama false", "movie:tmdb:2 Crime false", "ready",
			"movie:tmdb:1 Drama true", "movie:tmdb:1 Comedy false",
			"movie:tmdb:2 Crime true",
		}
		if !slices.Equal(heard, want) {
			t.Errorf("heard %q, want %q", heard, want)
		}
	})
}

func TestAWaitForTheRowsOfAFile(t *testing.T) {
	ownRow := notify.Row{Table: "genres", Key: []string{"media/films", "movie:tmdb:1", "0"}}
	otherRow := notify.Row{Table: "genres", Key: []string{"media/films", "movie:tmdb:9", "0"}}
	own := func(row storeRow) bool { return row.key[1] == "movie:tmdb:1" }
	cases := []struct {
		name string
		does func(agent *notifytest.Server, made writeMade)
		wait func(made writeMade) writeMade
		want error
	}{
		{name: "the edits are safe"},
		{name: "a row lost to another machine", want: errWriteAgain,
			does: func(agent *notifytest.Server, made writeMade) { agent.Overwrite(made.version, ownRow) }},
		{name: "a row of another program lost",
			does: func(agent *notifytest.Server, made writeMade) { agent.Overwrite(made.version, otherRow) }},
		{name: "a damaged row", want: errWriteAgain, wait: writeMade.unchanged,
			does: func(agent *notifytest.Server, _ writeMade) { agent.Doubt(ownRow) }},
		{name: "a damaged row of another program", wait: writeMade.unchanged,
			does: func(agent *notifytest.Server, _ writeMade) { agent.Doubt(otherRow) }},
		{name: "another copy", want: errWriteAgain,
			wait: func(made writeMade) writeMade { made.actor = "1"; return made }},
		{name: "a write of nothing", wait: func(writeMade) writeMade { return writeMade{} }},
		{name: "a write to another kind of store", want: errAny,
			wait: func(writeMade) writeMade { return writeMade{actor: "a-word"} }},
	}
	for _, each := range cases {
		t.Run(each.name, func(t *testing.T) {
			file, agent := openTestStore(t, testDatabase(t, catalogSchemaPath))
			made := wrote(t, file, writeGenre("movie:tmdb:1", "Drama"))
			agent.Changed()
			if each.does != nil {
				each.does(agent, made)
			}
			if each.wait != nil {
				made = each.wait(made)
			}

			err := file.waitDurable(t.Context(), made, own)

			if (err == nil) != (each.want == nil) || each.want == errWriteAgain && !errors.Is(err, errWriteAgain) {
				t.Errorf("the wait answered %v, want %v", err, each.want)
			}
		})
	}
}

// errAny stands for any error in a table of cases.
var errAny = errors.New("any error")

func TestAWaitEndsWithItsContext(t *testing.T) {
	dir := testDatabase(t, catalogSchemaPath)
	waits := map[string]func(ctx context.Context, file *storeFile, made writeMade) error{
		"for a write": func(ctx context.Context, file *storeFile, made writeMade) error {
			return file.waitDurable(ctx, made, nil)
		},
		"for the other machines": func(ctx context.Context, file *storeFile, _ writeMade) error {
			_, err := file.catchUp(ctx)
			return err
		},
	}
	for name, wait := range waits {
		t.Run(name, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				file, agent := openTestStore(t, dir)
				made := wrote(t, file, writeGenre("movie:tmdb:1", name))
				agent.Hold()
				agent.Changed()
				ctx, end := context.WithCancel(t.Context())
				answer := make(chan error, 1)
				go func() { answer <- wait(ctx, file, made) }()
				synctest.Wait()

				end()

				if err := <-answer; !errors.Is(err, context.Canceled) {
					t.Errorf("the wait answered %v, want the error of its context", err)
				}
			})
		})
	}
}

func TestACopyThatHasEverythingHasCaughtUp(t *testing.T) {
	file, _ := openTestStore(t, testDatabase(t, catalogSchemaPath))
	made := wrote(t, file, writeGenre("movie:tmdb:1", "Drama"))

	caughtUp, err := file.catchUp(t.Context())

	if err != nil || !isAfter(caughtUp, made) {
		t.Errorf("caught up at %+v with %v, want the state after %+v", caughtUp, err, made)
	}
}

// The agent can have answered for the copy that is gone.
func TestACopyThatBecomesAnotherOneCatchesUpAgain(t *testing.T) {
	dir := testDatabase(t, catalogSchemaPath)
	synctest.Test(t, func(t *testing.T) {
		file, agent := openTestStore(t, dir)
		agent.Hold()
		var caughtUp cursor
		done := make(chan error, 1)
		go func() {
			var err error
			caughtUp, err = file.catchUp(t.Context())
			done <- err
		}()
		synctest.Wait()

		wrote(t, file, anotherSite)
		agent.Release()
		agent.Hold()
		synctest.Wait()
		if len(done) != 0 {
			t.Error("took the answer about the first copy for one about the second")
		}
		agent.Release()

		if err := <-done; err != nil || caughtUp.site != 77 {
			t.Errorf("caught up at %+v with %v, want the copy 77", caughtUp, err)
		}
	})
}

// anotherSite makes the copy another one, as sqlite-operator does when it
// replaces a damaged file.
var anotherSite = statement{sql: `UPDATE liken_state SET site = 77`}

// SQLite deletes a temporary file as soon as it is open, so the test looks for
// deleted ones among the open files of the process while a transaction runs.
// The second case proves that the test sees such a file.
func TestTheStoreNeedsNoTemporaryDirectory(t *testing.T) {
	cases := []struct {
		name    string
		address func(path string) string
		files   bool
	}{
		{name: "the client of the store", address: func(path string) string { return fileAddress(path) }},
		{name: "a connection with the defaults of SQLite", files: true, address: func(path string) string { return "file:" + path }},
	}
	for _, each := range cases {
		t.Run(each.name, func(t *testing.T) {
			db, err := sql.Open("sqlite", each.address(filepath.Join(testDatabase(t, catalogSchemaPath), storeFileName)))
			if err != nil {
				t.Fatal(err)
			}
			defer db.Close()
			tx, err := db.Begin()
			if err != nil {
				t.Fatal(err)
			}
			defer tx.Rollback()
			for row := range 1000 {
				write := writeGenre(fmt.Sprintf("movie:tmdb:%d", row*7919%1000), strings.Repeat("x", 80))
				if _, err := tx.Exec(write.sql, write.params...); err != nil {
					t.Fatal(err)
				}
			}

			if got := unnamedOpenFiles(t); (len(got) > 0) != each.files {
				t.Errorf("SQLite has the temporary files %q, want some: %v", got, each.files)
			}
		})
	}
}

func unnamedOpenFiles(t *testing.T) []string {
	t.Helper()
	open, err := filepath.Glob("/proc/self/fd/*")
	if err != nil {
		t.Fatal(err)
	}
	var unnamed []string
	for _, descriptor := range open {
		if name, err := os.Readlink(descriptor); err == nil && strings.HasSuffix(name, " (deleted)") && !strings.Contains(name, storeFileName) {
			unnamed = append(unnamed, name)
		}
	}
	return unnamed
}
