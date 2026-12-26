package store

import (
	"bytes"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/liken-sh/liken/sqlite-operator/replica"
)

// scanOnly reads a table in one way, with no help from the others.
func scanOnly(t *testing.T, d *damaged, table *salvageTable, way salvageWay) *salvage {
	t.Helper()
	s := &salvage{ctx: t.Context(), from: d, known: map[[16]byte]keyState{}, records: map[replica.Sum]bool{}, sites: map[int64]bool{}, proven: map[string]bool{}}
	if err := s.scan(table, way); err != nil {
		t.Fatal(err)
	}
	return s
}

// Each way through a table finds all keys but those of the damaged page.
// Salvage uses several ways, which hides a fault in one of them.
func TestSalvageScansFromBothEnds(t *testing.T) {
	t.Parallel()
	oneGoroutine(t)
	w := newWreck(t)
	parts := map[string][]string{
		"t": {"t", "liken_sync_t", "sqlite_autoindex_liken_sync_t_1", "liken_seq_t", "liken_leaf_t"},
		"w": {"w", "liken_sync_w", "liken_seq_w", "liken_leaf_w"},
	}
	count := map[string]int{"t": 5, "w": 5} // two ways read liken_sync_w
	for _, names := range parts {
		for _, name := range names {
			w.flip(t, name, 1)
		}
	}
	d, err := openDamaged(t.Context(), readOnlyVFS{dir: w.dir, page: testPage, withLog: true, failed: &unread{}})
	if err != nil {
		t.Fatal(err)
	}
	defer d.close()
	for name, table := range prepareTables(readSchema(t, salvageSchema)) {
		table := newSalvageTable(table)
		ways := append(table.others, table.bySeq)
		if len(ways) != count[name] {
			t.Errorf("table %s has %d ways", name, len(ways))
		}
		for _, way := range ways {
			s := scanOnly(t, d, table, way)
			scans := slices.DeleteFunc(slices.Clone(s.found.Problems), func(p string) bool { return !strings.HasPrefix(p, "reading table") })
			if len(s.known) < oldRows*85/100 || len(s.known) == oldRows || len(scans) != 1 {
				t.Errorf("%s %s: %d of %d keys, and the problems %q", name, way.name, len(s.known), oldRows, s.found.Problems)
			}
		}
	}
}

// A program can use every number as a key, negative ones too. The indexes are
// gone, so only the order of the key leads past the damaged pages.
func TestSalvageFindsTheNumbersBetweenDamagedPages(t *testing.T) {
	t.Parallel()
	oneGoroutine(t)
	const integer = `CREATE TABLE t(k INTEGER NOT NULL PRIMARY KEY, a TEXT) WITHOUT ROWID`
	for _, c := range []struct{ name, key string }{
		{"positive keys", "i"},
		{"negative keys", "-i"},
		{"keys on both sides of 0", "i - 1000"},
		{"keys far from 0", "i + 1000000000000"},
		{"the largest keys", "9223372036854775807 - i"},
		{"the smallest keys", "i - 1 - 9223372036854775807"},
	} {
		t.Run(c.name, func(t *testing.T) {
			t.Parallel()
			dir, aside := t.TempDir(), t.TempDir()
			s := openStore(t, dir, integer)
			p := program(t, dir)
			must(t, p, `WITH RECURSIVE n(i) AS (SELECT 0 UNION ALL SELECT i + 1 FROM n WHERE i < 1999) INSERT INTO t SELECT `+c.key+`, 'x' FROM n`)
			sealAll(t, s)
			if _, err := s.Checkpoint(0); err != nil {
				t.Fatal(err)
			}
			file, err := os.ReadFile(filepath.Join(dir, FileName))
			if err != nil {
				t.Fatal(err)
			}
			if err := os.WriteFile(filepath.Join(aside, FileName), file, 0o600); err != nil {
				t.Fatal(err)
			}
			w := &wreck{dir: aside, pages: map[string][]int64{}}
			for _, name := range []string{"liken_sync_t", "liken_seq_t", "liken_leaf_t"} {
				w.pages[name] = leaves(file, count(t, p, `SELECT rootpage FROM sqlite_schema WHERE name = '`+name+`'`))
			}
			versions := w.pages["liken_sync_t"]
			broken := []int64{versions[0], versions[4], versions[8], versions[len(versions)-1]}
			most := w.entries(t, broken)
			for _, page := range slices.Concat(broken, w.pages["liken_seq_t"], w.pages["liken_leaf_t"]) {
				breakFile(t, aside, (page-1)*testPage, testPage)
			}
			found, err := Salvage(t.Context(), aside, openStore(t, t.TempDir(), integer))
			if err != nil {
				t.Fatal(err)
			}
			t.Logf("%d of 2000 rows, and %d of %d pages were broken with %d rows", found.Rows, len(broken), len(versions), most)
			if found.Rows < 2000-most {
				t.Errorf("%d rows were lost, and the broken pages cost %d at most: %q", 2000-found.Rows, most, found.Problems)
			}
		})
	}
}

func TestSalvageInventsNoDeletion(t *testing.T) {
	t.Parallel()
	oneGoroutine(t)
	const integer = `CREATE TABLE t(k INTEGER NOT NULL PRIMARY KEY, a TEXT) WITHOUT ROWID`
	const hidden = `CREATE TABLE t(rowid TEXT NOT NULL, oid TEXT NOT NULL, _rowid_ TEXT NOT NULL, PRIMARY KEY (rowid, oid, _rowid_))`
	for _, c := range []struct{ name, schema, insert, page, key, other string }{
		{"the versions", small, `('victim', 'x')`, "liken_sync_t", "victim", "victor"},
		{"the index of the key", small, `('victim', 'x')`, "sqlite_autoindex_liken_sync_t_1", "victim", "victor"},
		{"the versions with an integer key", integer, `(1886217588, 'x')`, "liken_sync_t", "pmet", "pmat"},
		{"the versions with no name for the row ID", hidden, `('victim', 'x', 'y')`, "liken_sync_t", "victim", "victor"},
		{"the index with no name for the row ID", hidden, `('victim', 'x', 'y')`, "sqlite_autoindex_liken_sync_t_1", "victim", "victor"},
	} {
		t.Run(c.name, func(t *testing.T) {
			dir, aside := t.TempDir(), t.TempDir()
			s := openStore(t, dir, c.schema)
			p := program(t, dir)
			must(t, p, `INSERT INTO t VALUES `+c.insert+`; DELETE FROM t`)
			if _, err := s.Checkpoint(0); err != nil {
				t.Fatal(err)
			}
			root := count(t, p, `SELECT rootpage FROM sqlite_schema WHERE name = '`+c.page+`'`)
			file, err := os.ReadFile(filepath.Join(dir, FileName))
			if err != nil {
				t.Fatal(err)
			}
			page := file[(root-1)*testPage : root*testPage]
			copy(page, bytes.ReplaceAll(page, []byte(c.key), []byte(c.other)))
			if err := os.WriteFile(filepath.Join(aside, FileName), file, 0o600); err != nil {
				t.Fatal(err)
			}
			into := openStore(t, t.TempDir(), c.schema)
			found, err := Salvage(t.Context(), aside, into)
			if err != nil || !bytes.Contains(page, []byte(c.other)) || found.Rows != 0 || found.Seen != 2 || len(changes(t, into, 0)) != 0 {
				t.Errorf("got %+v and the error %v", found, err)
			}
		})
	}
}
