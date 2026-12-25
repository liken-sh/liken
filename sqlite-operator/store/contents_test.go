package store

import (
	"slices"
	"testing"

	"github.com/liken-sh/liken/sqlite-operator/replica"
)

// The agent can delete a damaged file without a person when the peers had
// everything in it, and it compares the contents for that. So Salvage knows them
// only when nothing in the file speaks against them.
func TestSalvageNamesTheContents(t *testing.T) {
	t.Parallel()
	oneGoroutine(t)
	const withoutTheIndex = `PRAGMA writable_schema = ON;
		CREATE TEMP TABLE hidden AS SELECT * FROM sqlite_schema WHERE name = 'liken_lost_day';
		DELETE FROM sqlite_schema WHERE name = 'liken_lost_day'; PRAGMA writable_schema = RESET;
		DELETE FROM liken_lost WHERE n = 1;
		PRAGMA writable_schema = ON; INSERT INTO sqlite_schema SELECT * FROM hidden; PRAGMA writable_schema = RESET`
	for _, c := range []struct {
		name, change string
		known, same  bool
	}{
		{"a whole file", ``, true, true},
		{"a row is damaged", `UPDATE liken_sync_t SET liken_sum = zeroblob(16) WHERE k = 'one'`, false, false},
		{"a row is missing", `PRAGMA recursive_triggers = OFF; DROP TRIGGER liken_delete_t; DELETE FROM t WHERE k = 'one'`, false, false},
		{"a version is missing", `DELETE FROM liken_sync_t WHERE k = 'one'`, false, false},
		{"a row and its version are missing", `DROP TRIGGER liken_delete_t; DELETE FROM t WHERE k = 'one'; DELETE FROM liken_sync_t WHERE k = 'one'`, true, false},
		{"one more edit", `INSERT INTO t VALUES ('three', 'x')`, true, false},
		{"one record less", `DELETE FROM liken_lost WHERE n = 1`, true, false},
		{"no record", `DELETE FROM liken_lost`, true, false},
		{"another site", `INSERT INTO liken_sites VALUES (5); UPDATE liken_state SET site = 5`, true, false},
		{"a site that is not in the list", `UPDATE liken_state SET site = 5`, false, false},
		{"another counter", `UPDATE liken_state SET seq = 1`, false, false},
		{"an old page with the counter", `UPDATE liken_state SET seq = 1, stamps = 1`, false, false},
		{"no counter", `DELETE FROM liken_state`, false, false},
		{"a record is damaged", `UPDATE liken_lost SET row = zeroblob(length(row)) WHERE n = 1`, false, false},
		{"an old page with the records", withoutTheIndex, false, false},
	} {
		t.Run(c.name, func(t *testing.T) {
			dir, aside := t.TempDir(), t.TempDir()
			s := openStore(t, dir, small)
			p := program(t, dir)
			must(t, p, `INSERT INTO t VALUES ('one', 'x'), ('two', 'x')`)
			sealAll(t, s)
			lose(t, s, lostEdit(1).Row)
			lose(t, s, lostEdit(2).Row)
			logic, err := replica.Open(s, 1, replica.Config{NewSite: NewSite})
			if err != nil {
				t.Fatal(err)
			}
			want := logic.Contents()
			must(t, p, c.change)
			if err := setAside(t.Context(), dir, aside); err != nil {
				t.Fatal(err)
			}
			found, err := Salvage(t.Context(), aside, openStore(t, t.TempDir(), small))
			if err != nil || found.ContentsKnown != c.known || (found.Contents == want) != c.same && c.known {
				t.Errorf("got %+v and the error %v, want known %t, and equal to %+v %t", found, err, c.known, want, c.same)
			}
			before := contents(t, dir)
			inPlace, examined, err := Examine(t.Context(), dir)
			if err != nil {
				t.Fatal(err)
			}
			if err := inPlace.Close(); err != nil {
				t.Fatal(err)
			}
			if examined.Contents != found.Contents || examined.ContentsKnown != found.ContentsKnown || examined.Rows != found.Rows || examined.Seen != found.Seen ||
				examined.Lost != found.Lost || examined.LostUnreadable != found.LostUnreadable || !slices.Equal(examined.Problems, found.Problems) {
				t.Errorf("in place, the file has %+v, and its copy has %+v", examined, found)
			}
			after := contents(t, dir)
			if after[FileName] != before[FileName] || after[FileName+"-wal"] != before[FileName+"-wal"] {
				t.Error("Examine changed the files")
			}
		})
	}
}

// The columns of the table have all the names of the row ID, so nothing can list its
// rows by that.
func TestARowWithoutAVersionCountsInEveryTable(t *testing.T) {
	t.Parallel()
	oneGoroutine(t)
	const schema = `CREATE TABLE t (k TEXT NOT NULL PRIMARY KEY, rowid TEXT, oid TEXT, _rowid_ TEXT)`
	dir := t.TempDir()
	s := openStore(t, dir, schema)
	p := program(t, dir)
	must(t, p, `INSERT INTO t(k) VALUES ('one'), ('two')`)
	sealAll(t, s)
	must(t, p, `DELETE FROM liken_sync_t WHERE k = 'one'`)
	found, err := Salvage(t.Context(), dir, openStore(t, t.TempDir(), schema))
	if err != nil || found.ContentsKnown || found.Rows != 1 || found.Seen != 2 {
		t.Errorf("got %+v and the error %v, want 1 row of 2, and unknown contents", found, err)
	}
}
