package store

import (
	"errors"
	"fmt"
	"strings"
	"testing"

	"github.com/ncruces/go-sqlite3"

	"github.com/liken-sh/liken/sqlite-operator/replica"
)

// listedAndRunning gives the checksums of each leaf, once from the rows of the table and once
// from the index alone. It reads the leaves that the tables or their indexes name.
func listedAndRunning(t *testing.T, s *Store) (listed, running map[uint16][]replica.Sum) {
	t.Helper()
	listed, running = map[uint16][]replica.Sum{}, map[uint16][]replica.Sum{}
	if err := s.View(func(x replica.Tx) error {
		tx, leaves := x.(*tx), map[uint16]bool{}
		for name := range tx.tables {
			shadow := quote(shadowName(name))
			for _, from := range []string{" NOT INDEXED", " INDEXED BY " + quote("liken_leaf_"+name)} {
				if err := tx.conn.each(func(row *sqlite3.Stmt) error { leaves[uint16(row.ColumnInt64(0))] = true; return nil },
					"SELECT liken_leaf FROM "+shadow+from+" WHERE liken_leaf IS NOT NULL"); err != nil {
					return err
				}
			}
		}
		for leaf := range leaves {
			if err := errors.Join(
				tx.Leaf(leaf, func(l replica.Listed) bool { listed[leaf] = append(listed[leaf], l.Sum); return true }),
				tx.LeafSums(leaf, func(sum replica.Sum) { running[leaf] = append(running[leaf], sum) }),
			); err != nil {
				return err
			}
		}
		return nil
	}); err != nil {
		t.Fatal(err)
	}
	return listed, running
}

// onlyInTheTable changes the versions of a table, and the schema hides their indexes meanwhile.
// So the indexes keep what they had, as when the disk damages only a page of the table.
func onlyInTheTable(t *testing.T, p *sqlite3.Conn, table, change string) {
	t.Helper()
	names := `('liken_seq_` + table + `', 'liken_leaf_` + table + `', 'liken_doubtful_` + table + `')`
	must(t, p, `CREATE TEMP TABLE hidden AS SELECT * FROM sqlite_schema WHERE name IN `+names+`;
		PRAGMA writable_schema = ON; DELETE FROM sqlite_schema WHERE name IN `+names+`; PRAGMA writable_schema = RESET;
		`+change+`;
		PRAGMA writable_schema = ON; INSERT INTO sqlite_schema SELECT * FROM hidden; PRAGMA writable_schema = RESET; DROP TABLE hidden`)
}

// onlyInTheIndex gives the index of the leaves another checksum than the table has.
func onlyInTheIndex(t *testing.T, p *sqlite3.Conn, table string) {
	t.Helper()
	must(t, p, `CREATE TEMP TABLE sums AS SELECT liken_seq, liken_sum FROM liken_sync_`+table)
	must(t, p, `UPDATE liken_sync_`+table+` SET liken_sum = randomblob(16)`)
	onlyInTheTable(t, p, table, `UPDATE liken_sync_`+table+` AS s SET liken_sum = (SELECT liken_sum FROM sums WHERE liken_seq = s.liken_seq)`)
	must(t, p, `DROP TABLE sums`)
}

const twoShapes = `CREATE TABLE t (k TEXT PRIMARY KEY NOT NULL, a TEXT);
CREATE TABLE w (id INTEGER PRIMARY KEY NOT NULL, a TEXT) WITHOUT ROWID;`

func sameSums(a, b map[uint16][]replica.Sum) bool {
	total := func(m map[uint16][]replica.Sum) map[string]int {
		all := map[string]int{}
		for leaf, sums := range m {
			for _, sum := range sums {
				all[fmt.Sprintf("%d %x", leaf, sum)]++
			}
		}
		return all
	}
	return fmt.Sprint(total(a)) == fmt.Sprint(total(b))
}

func TestTheIndexHasTheSumsOfALeaf(t *testing.T) {
	t.Parallel()
	oneGoroutine(t)
	dir := t.TempDir()
	s := restartedWith(t, dir, "boot", twoShapes)
	p := program(t, dir)
	must(t, p, `WITH RECURSIVE n(i) AS (SELECT 1 UNION ALL SELECT i + 1 FROM n WHERE i < 50) INSERT INTO t SELECT 'key ' || i, i FROM n`)
	must(t, p, `INSERT INTO w SELECT rowid, a FROM t`)
	sealAll(t, s)
	must(t, p, `UPDATE t SET a = 'again' WHERE rowid % 3 = 0; DELETE FROM w WHERE id % 5 = 0`)
	listed, running := listedAndRunning(t, s)
	if len(listed) < 50 || !sameSums(listed, running) {
		t.Errorf("the table has the checksums of %d leaves, and the index of %d", len(listed), len(running))
	}
	for _, table := range []string{"t", "w"} {
		stmt, _, err := p.Prepare(`EXPLAIN QUERY PLAN SELECT liken_sum FROM liken_sync_` + table + ` INDEXED BY liken_leaf_` + table + ` WHERE liken_leaf = 1 AND liken_sum IS NOT NULL`)
		if err != nil {
			t.Fatal(err)
		}
		stmt.Step()
		plan := stmt.ColumnText(3)
		if err := stmt.Close(); err != nil {
			t.Fatal(err)
		}
		if !strings.Contains(plan, "COVERING INDEX") {
			t.Errorf("SQLite reads the sums of %s with %q", table, plan)
		}
	}
}

// A comparison lists and sends what the table has. When only the index is wrong, the list
// still has the checksum of the table.
func TestTheRowsOfALeafComeFromTheTable(t *testing.T) {
	t.Parallel()
	oneGoroutine(t)
	for _, table := range []string{"t", "w"} {
		dir := t.TempDir()
		s := restartedWith(t, dir, "boot", twoShapes)
		p := program(t, dir)
		must(t, p, `INSERT INTO t VALUES ('one', 'x'); INSERT INTO w VALUES (1, 'x')`)
		sealAll(t, s)
		before, _ := listedAndRunning(t, s)
		onlyInTheIndex(t, p, table)
		listed, running := listedAndRunning(t, s)
		if !sameSums(before, listed) {
			t.Errorf("%s: the list has the checksum of the index", table)
		}
		if sameSums(listed, running) {
			t.Errorf("%s: the index has the checksum of the table, so this tests nothing", table)
		}
	}
}

// A file of an earlier build has the index without the checksum. Open makes it again.
func TestAnOldLeafIndexIsMadeAgain(t *testing.T) {
	t.Parallel()
	oneGoroutine(t)
	for name, change := range map[string]string{
		"without the checksum": `DROP INDEX liken_leaf_t; CREATE INDEX "liken_leaf_t" ON "liken_sync_t"(liken_leaf) WHERE liken_leaf IS NOT NULL`,
		"missing":              `DROP INDEX liken_leaf_t`,
	} {
		t.Run(name, func(t *testing.T) {
			dir := t.TempDir()
			s := restartedWith(t, dir, "boot", twoShapes)
			p := program(t, dir)
			must(t, p, `INSERT INTO t VALUES ('one', 'x'), ('two', 'x')`)
			sealAll(t, s)
			want := textOf(t, p, `SELECT sql FROM sqlite_schema WHERE name = 'liken_leaf_t'`)
			must(t, p, change)
			if err := s.Close(); err != nil {
				t.Fatal(err)
			}
			s = restartedWith(t, dir, "boot", twoShapes)
			if got := textOf(t, p, `SELECT sql FROM sqlite_schema WHERE name = 'liken_leaf_t'`); got != want {
				t.Errorf("the index is %q, want %q", got, want)
			}
			if s.HasNewSite() {
				t.Error("the copy has a new site")
			}
			if listed, running := listedAndRunning(t, s); len(listed) != 2 || !sameSums(listed, running) {
				t.Errorf("the table has %v, and the index %v", listed, running)
			}
		})
	}
}

// Only the versions lose a row, and the indexes still name it. The scrub reads the changes, and
// a comparison lists a leaf. Both say so, in a table with a rowid and in one without.
func TestARowThatOnlyTheIndexesHaveIsDamage(t *testing.T) {
	t.Parallel()
	oneGoroutine(t)
	for _, table := range []string{"t", "w"} {
		dir := t.TempDir()
		s := restartedWith(t, dir, "boot", twoShapes)
		p := program(t, dir)
		must(t, p, `INSERT INTO t VALUES ('one', 'x'), ('two', 'x'); INSERT INTO w VALUES (1, 'x'), (2, 'x')`)
		sealAll(t, s)
		leaf := uint16(count(t, p, `SELECT liken_leaf FROM liken_sync_`+table+` ORDER BY liken_seq LIMIT 1`))
		onlyInTheTable(t, p, table, `DELETE FROM liken_sync_`+table+` WHERE liken_leaf = `+fmt.Sprint(leaf))
		for name, read := range map[string]func(replica.Tx) error{
			"the changes": func(tx replica.Tx) error { return tx.Changes(0, func(replica.Change) bool { return true }) },
			"the leaf":    func(tx replica.Tx) error { return tx.Leaf(leaf, func(replica.Listed) bool { return true }) },
		} {
			if err := s.View(read); !errors.Is(err, ErrDamaged) {
				t.Errorf("%s: %s gives the error %v", table, name, err)
			}
		}
	}
}

func TestRepairLeavesTakesTheTable(t *testing.T) {
	t.Parallel()
	oneGoroutine(t)
	for _, table := range []string{"t", "w"} {
		for name, damage := range map[string]func(*testing.T, *sqlite3.Conn){
			"another checksum": func(t *testing.T, p *sqlite3.Conn) { onlyInTheIndex(t, p, table) },
			"a missing entry": func(t *testing.T, p *sqlite3.Conn) {
				must(t, p, `CREATE TEMP TABLE one AS SELECT * FROM liken_sync_`+table+` LIMIT 1; DELETE FROM liken_sync_`+table+` WHERE liken_seq = (SELECT liken_seq FROM one)`)
				onlyInTheTable(t, p, table, `INSERT INTO liken_sync_`+table+` SELECT * FROM one`)
			},
		} {
			t.Run(table+", "+name, func(t *testing.T) {
				dir := t.TempDir()
				s := restartedWith(t, dir, "boot", twoShapes)
				p := program(t, dir)
				must(t, p, `INSERT INTO t VALUES ('one', 'x'), ('two', 'x'); INSERT INTO w VALUES (1, 'x'), (2, 'x')`)
				sealAll(t, s)
				before, _ := listedAndRunning(t, s)
				damage(t, p)
				if _, running := listedAndRunning(t, s); sameSums(before, running) {
					t.Fatal("the index is right, so this tests nothing")
				}
				if err := s.Update(func(x replica.Tx) error { return x.(*tx).RepairLeaves() }); err != nil {
					t.Fatal(err)
				}
				if listed, running := listedAndRunning(t, s); !sameSums(before, listed) || !sameSums(before, running) {
					t.Errorf("the table has %v and the index %v, want %v", listed, running, before)
				}
			})
		}
	}
}

// Open makes no index again that is already right, also when the name of the table looks like
// a part of a statement.
func TestARightIndexStays(t *testing.T) {
	t.Parallel()
	oneGoroutine(t)
	const schema = `CREATE TABLE "x"" ON y" (k TEXT PRIMARY KEY NOT NULL, a TEXT);`
	dir := t.TempDir()
	if err := restartedWith(t, dir, "boot", schema).Close(); err != nil {
		t.Fatal(err)
	}
	p := program(t, dir)
	before := count(t, p, `PRAGMA schema_version`)
	restartedWith(t, dir, "boot", schema)
	if after := count(t, p, `PRAGMA schema_version`); after != before {
		t.Errorf("the second Open changed the schema: %d and then %d", before, after)
	}
}

// The index of the leaves leads to each row once, whatever the key is.
func TestALeafListsEachRowOnce(t *testing.T) {
	t.Parallel()
	oneGoroutine(t)
	for name, c := range map[string]struct{ schema, rows string }{
		"a key with the name of the row ID":       {`CREATE TABLE t (rowid TEXT NOT NULL, b TEXT NOT NULL, a TEXT, PRIMARY KEY (rowid, b));`, `(1, 1, 'x'), (1, 2, 'x'), (1, 3, 'x'), (2, 1, 'x')`},
		"a key with all names of the row ID":      {`CREATE TABLE t (rowid TEXT NOT NULL, oid TEXT NOT NULL, _rowid_ TEXT NOT NULL, PRIMARY KEY (rowid, oid, _rowid_));`, `(1, 1, 1), (1, 1, 2), (1, 2, 1), (1, 2, 2)`},
		"an integer key with text and a blob":     {`CREATE TABLE t (id INTEGER PRIMARY KEY NOT NULL, a TEXT) WITHOUT ROWID;`, `(1, 'x'), ('one', 'x'), (x'31', 'x'), (1.5, 'x')`},
		"a key of any type":                       {`CREATE TABLE t (k BLOB PRIMARY KEY NOT NULL, a TEXT);`, `(1, 'x'), ('1', 'x'), (x'31', 'x'), (x'', 'x')`},
		"a key of columns with the names s and i": {`CREATE TABLE t (i TEXT NOT NULL, s TEXT NOT NULL, a TEXT, PRIMARY KEY (i, s));`, `(1, 1, 'x'), (1, 2, 'x'), (1, 3, 'x'), (2, 1, 'x')`},
	} {
		t.Run(name, func(t *testing.T) {
			dir := t.TempDir()
			s := restartedWith(t, dir, "boot", c.schema)
			must(t, program(t, dir), `INSERT INTO t VALUES `+c.rows)
			sealAll(t, s)
			if n := len(changes(t, s, 0)); n != 4 {
				t.Errorf("the changes have %d rows, want 4", n)
			}
			listed, running := listedAndRunning(t, s)
			if n := count(t, program(t, dir), `SELECT count(*) FROM liken_sync_t WHERE liken_leaf IS NOT NULL`); n != 4 || !sameSums(listed, running) {
				t.Errorf("%d rows have a leaf, the table lists %v, and the index has %v", n, listed, running)
			}
		})
	}
}
