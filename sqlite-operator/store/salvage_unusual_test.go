package store

import (
	"encoding/binary"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/liken-sh/liken/sqlite-operator/replica"
)

const sixty = `WITH RECURSIVE n(i) AS (SELECT 1 UNION ALL SELECT i + 1 FROM n WHERE i < 60) `

// rootOf is the first page of a table or an index.
func rootOf(t *testing.T, dir, name string) int64 {
	t.Helper()
	return count(t, program(t, dir), `SELECT rootpage FROM sqlite_schema WHERE name = '`+name+`'`)
}

func TestSalvageOfAnUnusualFile(t *testing.T) {
	t.Parallel()
	oneGoroutine(t)
	var columns strings.Builder
	for i := range 150 {
		fmt.Fprintf(&columns, ", column_with_a_long_name_%d TEXT DEFAULT 'none'", i)
	}
	for _, c := range []struct {
		name, schema, sql string
		harm              func(t *testing.T, dir string)
		into              string // the schema of the new copy, and empty for the same
		want              Salvaged
	}{
		{"a program deleted an index", small, sixty + `INSERT INTO t SELECT i, 'x' FROM n`,
			func(t *testing.T, dir string) { must(t, program(t, dir), `DROP INDEX liken_seq_t`) }, "",
			Salvaged{Rows: 60, Seen: 60, Sites: 1, Problems: []string{"no such index"}}},
		{"the new copy has a table less", small + `; CREATE TABLE u(k TEXT NOT NULL PRIMARY KEY)`, `INSERT INTO t VALUES ('one', 'x'); INSERT INTO u VALUES ('two'), ('three')`, nil, small,
			Salvaged{Rows: 3, Seen: 3, Unknown: 2, Sites: 1}},
		{"a site that no copy can have", small, `INSERT INTO t VALUES ('one', 'x'); INSERT INTO liken_sites VALUES (-5)`, nil, "",
			Salvaged{Rows: 1, Seen: 1, Sites: 2}},
		{"more rows than one merge takes", small, sixty + `INSERT INTO t SELECT i, zeroblob(250000) FROM n`, nil, "",
			Salvaged{Rows: 60, Seen: 60, Sites: 1}},
		{"a long schema on a damaged page", `CREATE TABLE t(k TEXT NOT NULL PRIMARY KEY, a TEXT` + columns.String() + `)`, `INSERT INTO t(k, a) VALUES ('one', 'x'), ('two', 'y')`,
			func(t *testing.T, dir string) { breakFile(t, dir, 0, pageSize) }, "",
			Salvaged{Rows: 2, Seen: 2, Sites: 1, GuessedSchema: true}},
	} {
		t.Run(c.name, func(t *testing.T) {
			t.Parallel()
			dir := t.TempDir()
			s := openStore(t, dir, c.schema)
			must(t, program(t, dir), c.sql)
			sealAll(t, s)
			if _, err := s.Checkpoint(0); err != nil {
				t.Fatal(err)
			}
			aside := t.TempDir()
			if err := os.WriteFile(filepath.Join(aside, FileName), []byte(contents(t, dir)[FileName]), 0o600); err != nil {
				t.Fatal(err)
			}
			if c.harm != nil {
				c.harm(t, aside)
			}
			if c.into == "" {
				c.into = c.schema
			}
			into := openStore(t, t.TempDir(), c.into)
			got, err := Salvage(t.Context(), aside, into)
			if err != nil {
				t.Fatal(err)
			}
			if got.Rows != c.want.Rows || got.Seen != c.want.Seen || got.Unknown != c.want.Unknown || got.Sites != c.want.Sites || got.GuessedSchema != c.want.GuessedSchema || got.Stopped {
				t.Errorf("got %+v, want %+v", got, c.want)
			}
			for _, problem := range c.want.Problems {
				if !strings.Contains(strings.Join(got.Problems, "\n"), problem) {
					t.Errorf("the problems are %q, and %q is not one of them", got.Problems, problem)
				}
			}
			if all := changes(t, into, 0); len(all) != c.want.Rows-c.want.Unknown {
				t.Errorf("the new copy has %d rows", len(all))
			}
		})
	}
}

// Both scans see the records at the ends, and each one counts once.
func TestSalvageOfLostRecordsAroundADamagedPage(t *testing.T) {
	t.Parallel()
	oneGoroutine(t)
	dir, aside := t.TempDir(), t.TempDir()
	s := openStore(t, dir, small)
	for n := range int64(200) {
		lose(t, s, remote(fmt.Sprint(strings.Repeat("x", 200), n), n+1))
	}
	if _, err := s.Checkpoint(0); err != nil {
		t.Fatal(err)
	}
	file := []byte(contents(t, dir)[FileName])
	if err := os.WriteFile(filepath.Join(aside, FileName), file, 0o600); err != nil {
		t.Fatal(err)
	}
	pages := leaves(file, rootOf(t, dir, "liken_lost"))
	broken := pages[len(pages)/2]
	breakFile(t, aside, (broken-1)*pageSize, pageSize)
	on := int(binary.BigEndian.Uint16(file[(broken-1)*pageSize+3:]))
	fresh := t.TempDir()
	found, err := Salvage(t.Context(), aside, openStore(t, fresh, small))
	if err != nil {
		t.Fatal(err)
	}
	// A table without row IDs has records on the pages above the leaves too.
	if there := count(t, program(t, fresh), `SELECT count(*) FROM liken_lost`); found.Lost < 200-on-1 || found.Lost > 200-on || there != int64(found.Lost) {
		t.Errorf("got %d records, and %d are in the new copy: the broken page had %d of 200", found.Lost, there, on)
	}
}

// swapEntries exchanges the first and the last entry of a page, so its order is
// wrong and every entry is whole.
func swapEntries(t *testing.T, dir string, page int64) {
	t.Helper()
	path := filepath.Join(dir, FileName)
	file, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	b := file[(page-1)*pageSize : page*pageSize]
	const pointers = 8
	last := pointers + 2*(int(binary.BigEndian.Uint16(b[3:]))-1)
	first := slices.Clone(b[pointers : pointers+2])
	copy(b[pointers:], b[last:last+2])
	copy(b[last:], first)
	if err := os.WriteFile(path, file, 0o600); err != nil {
		t.Fatal(err)
	}
}

// A page with its entries in the wrong order hides rows from a search, and SQLite
// reads it without an error.
func TestAPageInTheWrongOrderIsDamage(t *testing.T) {
	t.Parallel()
	oneGoroutine(t)
	for _, c := range []struct {
		name string
		read func(replica.Tx) error
	}{
		{"liken_lost", func(tx replica.Tx) error {
			_, _, err := tx.CheckLost(nil, 100, func(replica.CheckedRecord) {})
			return err
		}},
		{"liken_seq_t", func(tx replica.Tx) error { return tx.Changes(0, func(replica.Change) bool { return true }) }},
	} {
		t.Run(c.name, func(t *testing.T) {
			dir := t.TempDir()
			s := openStore(t, dir, small)
			must(t, program(t, dir), `INSERT INTO t VALUES ('one', 'x'), ('two', 'y'), ('three', 'z')`)
			for n := range int64(3) {
				lose(t, s, remote("lost", n+1))
			}
			if _, err := s.Checkpoint(0); err != nil {
				t.Fatal(err)
			}
			root := rootOf(t, dir, c.name)
			aside := t.TempDir()
			if err := os.WriteFile(filepath.Join(aside, FileName), []byte(contents(t, dir)[FileName]), 0o600); err != nil {
				t.Fatal(err)
			}
			swapEntries(t, aside, root)
			// The same boot and the same inode need no check of the whole file.
			p := program(t, aside)
			must(t, p, fmt.Sprintf(`UPDATE liken_copy SET inode = %d`, inodeAt(t, aside)))
			again, err := Open(t.Context(), Options{Dir: aside, BootID: testBoot})
			if err != nil {
				t.Fatal(err)
			}
			defer again.Close()
			if err := again.View(c.read); !errors.Is(err, ErrDamaged) {
				t.Errorf("got the error %v", err)
			}
		})
	}
}

func inodeAt(t *testing.T, dir string) uint64 {
	t.Helper()
	sizes, err := Look(dir)
	if err != nil {
		t.Fatal(err)
	}
	return sizes.Inode
}

// Nobody knows whether the contents of a doubtful row are true. A salvage says no
// more about it, and a whole version in the new copy stays.
func TestSalvageOfADoubtfulRow(t *testing.T) {
	t.Parallel()
	oneGoroutine(t)
	row := remote("one", -1000)
	row.Version.Columns = []replica.Column{{Name: "a", Value: str("doubtful")}}
	for _, c := range []struct {
		name, sql, want string
		doubtful        int64
	}{
		{"a new copy", ``, "doubtful", 1},
		{"a copy with a whole version", `INSERT INTO t VALUES ('one', 'whole')`, "whole", 0},
	} {
		t.Run(c.name, func(t *testing.T) {
			aside, dir := t.TempDir(), t.TempDir()
			put(t, openStore(t, aside, small), row)
			into := openStore(t, dir, small)
			p := program(t, dir)
			if c.sql != "" {
				must(t, p, c.sql)
			}
			if found, err := Salvage(t.Context(), aside, into); err != nil || found.Rows != 1 {
				t.Fatalf("got %+v and the error %v", found, err)
			}
			if got := textOf(t, p, `SELECT a FROM t`); got != c.want {
				t.Errorf("the row has the contents %q, want %q", got, c.want)
			}
			if err := into.View(func(tx replica.Tx) error {
				counts, err := tx.Doubtful()
				state, stateErr := tx.State()
				if counts["t"] != c.doubtful || state.Whole {
					t.Errorf("got the doubtful rows %v and the state %+v", counts, state)
				}
				return errors.Join(err, stateErr)
			}); err != nil {
				t.Error(err)
			}
		})
	}
}

// The new copy has a damaged row where the old one has a whole one. Its next edits
// need a new site, because the damaged row can have been a later edit.
func TestSalvageReplacesADamagedRowOfTheNewCopy(t *testing.T) {
	t.Parallel()
	oneGoroutine(t)
	aside, dir := t.TempDir(), t.TempDir()
	openStore(t, aside, small)
	must(t, program(t, aside), `INSERT INTO t VALUES ('one', 'whole')`)
	into := openStore(t, dir, small)
	before, err := into.state()
	if err != nil {
		t.Fatal(err)
	}
	p := program(t, dir)
	must(t, p, `INSERT INTO t VALUES ('one', 'damaged')`)
	sealAll(t, into)
	must(t, p, `UPDATE liken_sync_t SET liken_sum = zeroblob(16)`)
	if found, err := Salvage(t.Context(), aside, into); err != nil || found.Rows != 1 {
		t.Fatalf("got %+v and the error %v", found, err)
	}
	if got := textOf(t, p, `SELECT a FROM t`); got != "whole" {
		t.Errorf("the row has the contents %q", got)
	}
	if after, err := into.state(); err != nil || after.Site == before.Site {
		t.Errorf("the site is still %d, with the error %v", after.Site, err)
	}
	if n := count(t, p, fmt.Sprintf(`SELECT count(*) FROM liken_sites WHERE site IN (SELECT site FROM liken_state) OR site = %d`, before.Site)); n != 2 {
		t.Errorf("the copy knows %d of its two sites", n)
	}
	must(t, p, `UPDATE t SET a = 'next'`)
}
