package store

import (
	"testing"

	"github.com/ncruces/go-sqlite3"

	"github.com/liken-sh/liken/sqlite-operator/replica"
)

// One new integer key fits on four pages. The program writes its table,
// the counter, the shadow and the sequence index. It has no leaf yet.
func TestFirstInsertWritesFourPages(t *testing.T) {
	t.Parallel()
	oneGoroutine(t)
	dir := t.TempDir()
	openStore(t, dir, `CREATE TABLE t(k INTEGER NOT NULL PRIMARY KEY) WITHOUT ROWID`)
	c := program(t, dir)
	must(t, c, "PRAGMA wal_checkpoint(TRUNCATE)")
	must(t, c, "INSERT INTO t VALUES (1)")
	pages, _, err := c.WALCheckpoint("main", sqlite3.CHECKPOINT_PASSIVE)
	if err != nil || pages != 4 {
		t.Fatalf("the first insert wrote %d pages, want 4, checkpoint error %v", pages, err)
	}
}

// A change after a high counter and a leaf with one member should not
// walk or sort the other rows, including rows that have no checksum yet.
func TestLookingUpOneChangeAndOneLeaf(t *testing.T) {
	t.Parallel()
	oneGoroutine(t)
	for _, schema := range []string{small, `CREATE TABLE t(k INTEGER NOT NULL PRIMARY KEY, a TEXT) WITHOUT ROWID`} {
		t.Run(schema, func(t *testing.T) {
			dir := t.TempDir()
			s := openStore(t, dir, schema)
			c := program(t, dir)
			must(t, c, "INSERT INTO t VALUES (1,'first')")
			sealAll(t, s)
			first := changes(t, s, 0)[0]
			must(t, c, `WITH RECURSIVE n(i) AS (SELECT 2 UNION ALL SELECT i+1 FROM n WHERE i<500)
 INSERT INTO t SELECT i, 'later' FROM n;
 UPDATE t SET a='new' WHERE k=1`)
			got := changes(t, s, 500)
			if len(got) != 1 || got[0].Seq != 501 || got[0].Sum != first.Sum || got[0].Sealed {
				t.Fatalf("changes after 500 are %+v, want the edit with the previous checksum", got)
			}
			var listed []replica.Listed
			err := s.View(func(tx replica.Tx) error {
				return tx.Leaf(first.Key.Leaf(), func(row replica.Listed) bool { listed = append(listed, row); return true })
			})
			if err != nil || len(listed) != 1 || listed[0].Sealed || listed[0].Sum != first.Sum {
				t.Fatalf("leaf after the edit has %+v and error %v, want only the previous checksum", listed, err)
			}
			for _, q := range []string{s.tables["t"].changes, s.tables["t"].leaf} {
				stmt := s.reader.stmts[q]
				if stmt.Status(sqlite3.STMTSTATUS_FULLSCAN_STEP, false) > 0 || stmt.Status(sqlite3.STMTSTATUS_SORT, false) > 0 {
					t.Errorf("a scan or sort for %s", q)
				}
			}
		})
	}
}
