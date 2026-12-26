package store

import (
	"errors"
	"fmt"
	"maps"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/ncruces/go-sqlite3"

	"github.com/liken-sh/liken/sqlite-operator/replica"
)

const convertedSchema = `
CREATE TABLE t (k TEXT NOT NULL PRIMARY KEY, a TEXT, n INTEGER);
CREATE INDEX t_n ON t (n);
CREATE TABLE u (a INTEGER NOT NULL, b TEXT NOT NULL, rowid TEXT COLLATE NOCASE, PRIMARY KEY (a, b)) WITHOUT ROWID;
CREATE TABLE v (id TEXT NOT NULL PRIMARY KEY, rowid BLOB, _rowid_ REAL);`

// otherPage is a size that no file of this run has yet.
const otherPage = 2048

// allRows is each row of each table, those of the agent too, with the row IDs.
func allRows(t *testing.T, dir string) map[string][]string {
	t.Helper()
	p, rows := program(t, dir), map[string][]string{}
	defer p.Close()
	var tables []string
	if err := each(p, func(row *sqlite3.Stmt) error { tables = append(tables, row.ColumnText(0)); return nil },
		`SELECT name FROM sqlite_schema WHERE type = 'table'`); err != nil {
		t.Fatal(err)
	}
	for _, name := range tables {
		id := "0"
		if count(t, p, `SELECT wr FROM pragma_table_list WHERE name = '`+name+`'`) == 0 {
			id = "oid"
		}
		if err := each(p, func(row *sqlite3.Stmt) error {
			var all []string
			for i := range row.ColumnCount() {
				if name != "liken_copy" || row.ColumnName(i) != "inode" {
					all = append(all, row.ColumnType(i).String()+" "+row.ColumnText(i))
				}
			}
			rows[name] = append(rows[name], strings.Join(all, "|"))
			return nil
		}, `SELECT `+id+`, * FROM "`+name+`" ORDER BY 1, 2`); err != nil {
			t.Fatal(err)
		}
	}
	return rows
}

func filledCopy(t *testing.T) (dir string) {
	t.Helper()
	dir = t.TempDir()
	s, err := Open(t.Context(), Options{Dir: dir, Schema: readSchema(t, convertedSchema), BootID: testBoot})
	if err != nil {
		t.Fatal(err)
	}
	p := program(t, dir)
	must(t, p, `WITH RECURSIVE n(i) AS (SELECT 1 UNION ALL SELECT i + 1 FROM n WHERE i < 3000)
		INSERT INTO t SELECT 'key ' || i, hex(randomblob(20)), i % 7 FROM n;
		INSERT INTO t VALUES ('large', '`+strings.Repeat("z", 30_000)+`', NULL);
		DELETE FROM t WHERE n = 3;
		INSERT INTO u VALUES (1, 'x', 'one'), (1, 'y', NULL), (2, 'X', '2');
		INSERT INTO v VALUES ('7', x'00ff', 1.5), ('900', NULL, 2.0);
		DELETE FROM v WHERE id = '7'`)
	sealAll(t, s)
	must(t, p, `UPDATE t SET a = 'last' WHERE k = 'key 1'`)
	if err := errors.Join(p.Close(), s.Close()); err != nil {
		t.Fatal(err)
	}
	return dir
}

func TestOpenConvertsTheFile(t *testing.T) {
	t.Parallel()
	oneGoroutine(t)
	dir := filledCopy(t)
	before, was := allRows(t, dir), inodeIn(t, dir)
	o := Options{Dir: dir, BootID: testBoot, PageSize: otherPage, Alone: true}
	s, err := Open(t.Context(), o)
	if err != nil {
		t.Fatal(err)
	}
	if s.PageSize() != otherPage || !s.Converted() || s.OldPages() != nil || s.HasNewSite() {
		t.Errorf("got pages of %d bytes, converted %t, a new site %t, and the error %v", s.PageSize(), s.Converted(), s.HasNewSite(), s.OldPages())
	}
	if inodeIn(t, dir) == was {
		t.Error("the file is the old one")
	}
	if page := pageSizeIn(dir); page != otherPage {
		t.Errorf("the headers say %d", page)
	}
	if after := allRows(t, dir); !maps.EqualFunc(before, after, slices.Equal) {
		t.Error("the rows are not the same")
	}
	if _, err := os.Stat(filepath.Join(dir, convertedName)); !errors.Is(err, os.ErrNotExist) {
		t.Errorf("the second file is still there: %v", err)
	}
	// The triggers and the agent work as before.
	must(t, program(t, dir), `INSERT INTO t VALUES ('new', 'x', 1)`)
	checkShadow(t, program(t, dir))
	if err := s.Close(); err != nil {
		t.Fatal(err)
	}
	again, err := Open(t.Context(), o)
	if err != nil {
		t.Fatal(err)
	}
	defer again.Close()
	if again.Converted() || again.HasNewSite() || again.PageSize() != otherPage {
		t.Errorf("the next Open converted %t, with a new site %t and pages of %d bytes", again.Converted(), again.HasNewSite(), again.PageSize())
	}
}

func inodeIn(t *testing.T, dir string) uint64 {
	t.Helper()
	sizes, err := Look(dir)
	if err != nil {
		t.Fatal(err)
	}
	return sizes.Inode
}

// Each of these leaves the old file with every row, and says why.
func TestOpenKeepsTheOldPages(t *testing.T) { // FailIO is for the whole process.
	oneGoroutine(t)
	for name, c := range map[string]struct {
		prepare func(t *testing.T, dir string)
		alone   bool
		want    string
	}{
		"a pod has the volume":   {func(*testing.T, string) {}, false, "a program can have the file open"},
		"a program has the file": {func(t *testing.T, dir string) { must(t, program(t, dir), `SELECT count(*) FROM t`) }, true, "another connection has the file open"},
		"a program reads": {func(t *testing.T, dir string) {
			must(t, program(t, dir), `INSERT INTO t VALUES ('more', 'x', 1)`)
			must(t, program(t, dir), `BEGIN; SELECT count(*) FROM t`)
		}, true, ""},
		"a table of a program": {func(t *testing.T, dir string) {
			p := program(t, dir)
			must(t, p, `CREATE TABLE own (x)`)
			p.Close()
		}, true, `the table "own", which is not in its schema`},
		"no room for the second file": {func(t *testing.T, dir string) {
			t.Cleanup(FailIO(func(op, path string, _ int64) bool {
				return op == "write" && filepath.Base(filepath.Dir(path)) == convertedName
			}))
		}, true, "disk I/O error"},
	} {
		t.Run(name, func(t *testing.T) {
			dir := filledCopy(t)
			c.prepare(t, dir)
			before, was := allRows(t, dir), inodeIn(t, dir)
			s, err := Open(t.Context(), Options{Dir: dir, BootID: testBoot, PageSize: otherPage, Alone: c.alone})
			if err != nil {
				t.Fatal(err)
			}
			defer s.Close()
			if err := s.OldPages(); !errors.Is(err, ErrOldPages) || !strings.Contains(err.Error(), c.want) || s.Converted() || s.PageSize() != testPage || inodeIn(t, dir) != was {
				t.Errorf("got the error %v, want one with %q. Converted %t, pages of %d bytes", err, c.want, s.Converted(), s.PageSize())
			}
			if after := allRows(t, dir); !maps.EqualFunc(before, after, slices.Equal) {
				t.Error("the rows are not the same")
			}
			if _, err := os.Stat(filepath.Join(dir, convertedName)); !errors.Is(err, os.ErrNotExist) {
				t.Errorf("the second file is still there: %v", err)
			}
		})
	}
}

// An agent that was killed leaves a second file that is not complete.
func TestAnUnfinishedSecondFileCountsForNothing(t *testing.T) {
	t.Parallel()
	oneGoroutine(t)
	dir := filledCopy(t)
	before := allRows(t, dir)
	second := filepath.Join(dir, convertedName)
	if err := errors.Join(os.Mkdir(second, 0o755), os.WriteFile(filepath.Join(second, FileName), []byte("half"), 0o600)); err != nil {
		t.Fatal(err)
	}
	for _, size := range []int{0, otherPage} {
		s, err := Open(t.Context(), Options{Dir: dir, BootID: testBoot, PageSize: size, Alone: true})
		if err != nil {
			t.Fatal(err)
		}
		if s.Converted() != (size != 0) || !maps.EqualFunc(before, allRows(t, dir), slices.Equal) || s.Close() != nil {
			t.Errorf("with the size %d: converted %t, or other rows", size, s.Converted())
		}
		if _, err := os.Stat(second); !errors.Is(err, os.ErrNotExist) {
			t.Errorf("the second file is still there: %v", err)
		}
	}
}

// A machine that starts again gives the copy a new site, and the agent has to hear of it
// also when the same Open converts the file.
func TestAConvertedFileAfterABoot(t *testing.T) {
	t.Parallel()
	oneGoroutine(t)
	dir := filledCopy(t)
	s, err := Open(t.Context(), Options{Dir: dir, BootID: "boot-2", PageSize: otherPage, Alone: true, Recorded: 1 << 30})
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	if !s.Converted() || !s.HasNewSite() || s.FoundCounter() >= 1<<30 || s.FoundCounter() == 0 {
		t.Errorf("converted %t, a new site %t, and the counter %d", s.Converted(), s.HasNewSite(), s.FoundCounter())
	}
	if err := s.View(func(tx replica.Tx) error {
		state, err := tx.State()
		if state.Seq < s.FoundCounter() {
			t.Errorf("the state is %+v", state)
		}
		return err
	}); err != nil {
		t.Fatal(err)
	}
}

// The first block of the disk has the header of the database, and the log can be empty. The
// pages then tell their size, and a repair needs it.
func TestThePagesTellTheirSize(t *testing.T) {
	t.Parallel()
	oneGoroutine(t)
	for _, size := range []int{1024, 2048, 4096} {
		dir := t.TempDir()
		s, err := Open(t.Context(), Options{Dir: dir, Schema: readSchema(t, convertedSchema), BootID: testBoot, PageSize: size})
		if err != nil {
			t.Fatal(err)
		}
		must(t, program(t, dir), `WITH RECURSIVE n(i) AS (SELECT 1 UNION ALL SELECT i + 1 FROM n WHERE i < 300) INSERT INTO t SELECT i, hex(randomblob(20)), i FROM n;
			INSERT INTO t VALUES ('large', hex(randomblob(50000)), 0)`)
		if got := pageSizeIn(dir); got != pageSize(size) {
			t.Errorf("the headers say %d, want %d", got, size)
		}
		if err := errors.Join(s.emptyForGood(), s.Close()); err != nil {
			t.Fatal(err)
		}
		breakFile(t, dir, 0, blockSize)
		if got := pageSizeIn(dir); got != pageSize(size) {
			t.Errorf("without the header, the pages say %d, want %d", got, size)
		}
	}
}

// TestTheSizeOfThePagesOfLargeRows has a file whose pages mostly have the inside of a value.
func TestTheSizeOfThePagesOfLargeRows(t *testing.T) {
	t.Parallel()
	for _, size := range []int{1024, 2048, 4096} {
		dir := t.TempDir()
		s, err := Open(t.Context(), Options{Dir: dir, Schema: readSchema(t, small), BootID: testBoot, PageSize: size})
		if err != nil {
			t.Fatal(err)
		}
		p := program(t, dir)
		for key := range 4 {
			must(t, p, fmt.Sprintf(`INSERT INTO t VALUES ('%d', hex(randomblob(450000)))`, key))
		}
		sealAll(t, s)
		if _, err := s.Checkpoint(0); err != nil {
			t.Fatal(err)
		}
		aside := t.TempDir()
		if _, err := copyFile(t.Context(), filepath.Join(dir, FileName), filepath.Join(aside, FileName)); err != nil {
			t.Fatal(err)
		}
		breakFile(t, aside, 0, 31)
		if got := pageSizeIn(aside); got != pageSize(size) {
			t.Errorf("without a header, pages of %d bytes seem to have %d", size, got)
		}
		if found, err := Salvage(t.Context(), aside, openStore(t, t.TempDir(), small)); err != nil || found.Rows != 4 {
			t.Errorf("with pages of %d bytes, got %+v and the error %v", size, found, err)
		}
	}
}
