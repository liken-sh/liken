package store

import (
	"fmt"
	"reflect"
	"strings"
	"testing"

	"github.com/liken-sh/liken/sqlite-operator/replica"
)

// The shadow of these tables has a rowid, and their keys take its names.
// The last one leaves no name for it.
func TestAKeyNamedAfterTheRowID(t *testing.T) {
	t.Parallel()
	oneGoroutine(t)
	for _, names := range [][]string{{"rowid"}, {"OID"}, {"_rowid_"}, {"rowid", "oid", "_rowid_"}} {
		t.Run(strings.Join(names, " "), func(t *testing.T) {
			list := strings.Join(names, ", ")
			schema := fmt.Sprintf(`CREATE TABLE t(%s TEXT NOT NULL, a TEXT, PRIMARY KEY (%s))`, strings.Join(names, " TEXT NOT NULL, "), list)
			row := func(k string) string { return strings.Repeat("'"+k+"', ", len(names)) }
			dir, aside := t.TempDir(), t.TempDir()
			s := openStore(t, dir, schema)
			p := program(t, dir)
			must(t, p, "INSERT INTO t VALUES ("+row("one")+"'x'), ("+row("two")+"'x'), ("+row("three")+"'x')")
			sealAll(t, s)
			must(t, p, fmt.Sprintf("UPDATE t SET a = 'y' WHERE %s = 'one'; DELETE FROM t WHERE %s = 'two'", names[0], names[0]))
			if n := count(t, p, fmt.Sprintf(`SELECT count(*) FROM liken_sync_t AS s WHERE liken_dead <> (%s = 'two')`, names[0])); n != 0 {
				t.Errorf("%d shadow rows are wrong", n)
			}
			if err := setAside(t.Context(), dir, aside); err != nil {
				t.Fatal(err)
			}
			into := openStore(t, t.TempDir(), schema)
			found, err := Salvage(t.Context(), aside, into)
			if err != nil || found.Rows != 3 || len(found.Problems) != 0 || len(changes(t, into, 0)) != 3 {
				t.Errorf("Salvage gave %+v and the error %v", found, err)
			}
			d, err := openDamaged(t.Context(), readOnlyVFS{dir: aside, page: testPage, withLog: true, failed: &unread{}})
			if err != nil {
				t.Fatal(err)
			}
			defer d.close()
			table := newSalvageTable(s.tables["t"])
			for _, way := range append(table.others, table.bySeq) {
				// Two rows have a leaf, or are in the table.
				if alone := scanOnly(t, d, table, way); len(alone.known) < 2 || len(alone.found.Problems) != 0 {
					t.Errorf("%s: %d keys, and the problems %q", way.name, len(alone.known), alone.found.Problems)
				}
			}
		})
	}
}

// Two values that the program's key calls equal are one row of the shadow,
// and two that it calls different are two.
func TestTheShadowKeyIsAsUniqueAsTheKey(t *testing.T) {
	t.Parallel()
	oneGoroutine(t)
	values := []string{"1", "1.0", "'1'", "'1.0'", "' 1'", "x'31'", "'one'", "0.0", "-0.0", "1e3", "'1e3'",
		"9007199254740993", "9007199254740992", "9007199254740992.0", "'9007199254740993'", "9223372036854775807", "9223372036854775808", "9223372036854775807.0", "0.1", "'0.1'", "9e999"}
	for _, kind := range []string{"NUMERIC", "REAL", "DECIMAL(10, 2)", "TEXT", "BLOB", "INTEGER"} {
		t.Run(kind, func(t *testing.T) {
			dir := t.TempDir()
			// Two columns give the INTEGER key a shadow with a rowid too.
			const schema = `CREATE TABLE t(k %s NOT NULL PRIMARY KEY, a TEXT) WITHOUT ROWID; CREATE TABLE u(k %[1]s NOT NULL, b TEXT NOT NULL, a TEXT, PRIMARY KEY (k, b)) WITHOUT ROWID`
			s := openStore(t, dir, fmt.Sprintf(schema, kind))
			p := program(t, dir)
			for _, v := range values {
				must(t, p, "INSERT INTO t VALUES ("+v+", 'x') ON CONFLICT DO UPDATE SET a = a || 'x'; INSERT INTO u VALUES ("+v+", 'b', 'x') ON CONFLICT DO UPDATE SET a = a || 'x'")
			}
			same := func(when string) {
				for _, table := range []string{"t", "u"} {
					if n := count(t, p, "SELECT (SELECT count(*) FROM "+table+") - (SELECT count(*) FROM liken_sync_"+table+")"); n != 0 {
						t.Errorf("%s, table %s has %d rows more than its shadow", when, table, n)
					}
					if n := count(t, p, "SELECT count(*) FROM (SELECT k, typeof(k) FROM "+table+" EXCEPT SELECT k, typeof(k) FROM liken_sync_"+table+")"); n != 0 {
						t.Errorf("%s, table %s has %d keys that its shadow does not", when, table, n)
					}
				}
			}
			same("after the inserts")
			sealAll(t, s)
			var rows []replica.Row
			for _, c := range changes(t, s, 0) {
				rows = append(rows, c.Row)
			}
			other := t.TempDir()
			put(t, openStore(t, other, fmt.Sprintf(schema, kind)), rows...)
			p2 := program(t, other)
			for _, table := range []string{"t", "u", "liken_sync_t", "liken_sync_u"} {
				if a, b := count(t, p, "SELECT count(*) FROM "+table), count(t, p2, "SELECT count(*) FROM "+table); a != b {
					t.Errorf("%d rows of %s are %d in the other copy", a, table, b)
				}
			}
			must(t, p, "DELETE FROM t; DELETE FROM u")
			if n := count(t, p, "SELECT count(*) FROM liken_sync_t WHERE NOT liken_dead"); n != 0 {
				t.Errorf("%d deleted rows are alive in the shadow", n)
			}
			sealAll(t, s)
			if got := changes(t, s, 0); len(got) != len(rows) {
				t.Errorf("%d rows are %d deletions", len(rows), len(got))
			}
		})
	}
}

// A merge keeps the rowid of a version. A VACUUM of a program can change
// it, also between two reads of one View, so nothing in the store may keep
// one.
func TestOtherRowIDs(t *testing.T) {
	t.Parallel()
	oneGoroutine(t)
	for _, schema := range []string{small, `CREATE TABLE t(k INTEGER NOT NULL PRIMARY KEY, a TEXT) WITHOUT ROWID`} {
		t.Run(schema, func(t *testing.T) {
			from, dir := t.TempDir(), t.TempDir()
			remote, s := openStore(t, from, schema), openStore(t, dir, schema)
			far, p := program(t, from), program(t, dir)
			must(t, far, `WITH RECURSIVE n(i) AS (SELECT 1 UNION ALL SELECT i + 1 FROM n WHERE i < 500) INSERT INTO t SELECT i * 7919 % 1009, 'far' FROM n`)
			sealAll(t, remote)
			for _, c := range changes(t, remote, 0) {
				put(t, s, c.Row)
			}
			must(t, p, `UPDATE t SET a = 'near' WHERE k % 3 = 0; DELETE FROM t WHERE k % 5 = 0`)
			must(t, far, `UPDATE t SET a = 'again' WHERE k % 7 = 0`)
			sealAll(t, remote)
			for _, c := range changes(t, remote, 500) {
				put(t, s, c.Row)
			}
			if schema == small {
				if n := count(t, p, `SELECT max(rowid) - count(*) FROM liken_sync_t`); n != 0 {
					t.Errorf("a merge gave %d rows another rowid", n)
				}
			}
			want := changes(t, s, 0)
			var inside []replica.Change
			if err := s.View(func(tx replica.Tx) error {
				if err := tx.Changes(0, func(c replica.Change) bool { inside = append(inside, c); return len(inside) < 100 }); err != nil {
					return err
				}
				must(t, p, `VACUUM`)
				return tx.Changes(inside[99].Seq, func(c replica.Change) bool { inside = append(inside, c); return true })
			}); err != nil {
				t.Fatal(err)
			}
			if !reflect.DeepEqual(inside, want) || !reflect.DeepEqual(changes(t, s, 0), want) {
				t.Errorf("the changes differ after VACUUM")
			}
			sealAll(t, s)
			must(t, p, `UPDATE t SET a = 'last' WHERE k % 11 = 0`)
			checkShadow(t, p)
			if err := s.Check(); err != nil {
				t.Error(err)
			}
		})
	}
}

// The insert into the shadow has a rowid of its own, and SQLite puts back
// the one that the program asks for.
func TestTheLastRowIDIsTheProgramsOwn(t *testing.T) {
	t.Parallel()
	oneGoroutine(t)
	dir := t.TempDir()
	openStore(t, dir, small)
	p := program(t, dir)
	must(t, p, `INSERT INTO t VALUES ('one', 'x'); DELETE FROM t; INSERT INTO t(rowid, k) VALUES (70, 'two')`)
	if n := count(t, p, `SELECT last_insert_rowid()`); n != 70 {
		t.Errorf("last_insert_rowid() is %d", n)
	}
}
