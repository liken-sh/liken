package store

import (
	"bytes"
	"errors"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/liken-sh/liken/sqlite-operator/replica"
)

// misnameInIndex changes a key in the pages of an index, and nowhere else.
func misnameInIndex(t *testing.T, dir, index, from, to string) {
	t.Helper()
	path := filepath.Join(dir, FileName)
	file, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	changed := 0
	for _, number := range leaves(file, int64(count(t, program(t, dir), `SELECT rootpage FROM sqlite_schema WHERE name = '`+index+`'`))) {
		page := file[(number-1)*pageSize:][:pageSize]
		changed += bytes.Count(page, []byte(from))
		copy(page, bytes.ReplaceAll(page, []byte(from), []byte(to)))
	}
	if changed != 1 {
		t.Fatalf("the index has the key %d times", changed)
	}
	if err := os.WriteFile(path, file, 0o666); err != nil {
		t.Fatal(err)
	}
}

func rowIn(s *Store, key replica.Value) (c replica.Change, found bool, err error) {
	return c, found, s.Update(func(tx replica.Tx) (err error) {
		c, found, err = tx.Row(replica.Key{Table: "t", Values: []replica.Value{key}})
		return err
	})
}

// An index that names a row wrongly hides it. The row is whole, so the file is
// damaged, and nothing may take the place of the row. A row that is damaged itself
// is a doubtful one as before.
func TestAnIndexThatHidesARow(t *testing.T) {
	t.Parallel()
	oneGoroutine(t)
	const names, versions = "sqlite_autoindex_t_1", "sqlite_autoindex_liken_sync_t_1"
	for _, c := range []struct {
		name   string
		index  string
		sealed bool
		harm   func(*pair)
		// damaged is whether it is the file, and doubtful how many rows are.
		damaged  bool
		doubtful int
	}{
		{"the index of the table, a sealed row", names, true, func(p *pair) { misnameInIndex(p.t, p.n["a"].dir, names, "in-the-index", "in-the-indey") }, true, 0},
		{"the index of the table, a row with no checksum yet", names, false, func(p *pair) { misnameInIndex(p.t, p.n["a"].dir, names, "in-the-index", "in-the-indey") }, true, 0},
		{"the index of the versions", versions, true, func(p *pair) { misnameInIndex(p.t, p.n["a"].dir, versions, "in-the-index", "in-the-indey") }, true, 0},
		{"the contents of the row", "", true, func(p *pair) { p.damage("a", `UPDATE t SET a = 'z' WHERE k = 'in-the-index'`) }, false, 1},
		{"the row is gone", "", true, func(p *pair) { p.damage("a", `DELETE FROM t WHERE k = 'in-the-index'`) }, false, 1},
		{"a row without a version", "", true, func(p *pair) { p.damage("a", `INSERT INTO t VALUES ('loaded', 'w')`) }, false, 1},
	} {
		t.Run(c.name, func(t *testing.T) {
			p := newPair(t, "a")
			a := p.n["a"]
			must(t, a.program, `INSERT INTO t VALUES ('before', 'x'), ('in-the-index', 'y'), ('later', 'z')`)
			if c.sealed {
				sealAll(t, a.store)
			}
			if _, err := a.store.Checkpoint(0); err != nil {
				t.Fatal(err)
			}
			p.stop("a")
			if err := os.Remove(filepath.Join(a.dir, FileName+"-wal")); err != nil {
				t.Fatal(err)
			}
			if err := p.open("a", "boot"); err != nil {
				t.Fatal(err)
			}
			c.harm(p)
			must(t, a.program, `INSERT INTO t VALUES ('zz', 'x')`) // a commit empties the caches
			_, _, rowErr := rowIn(a.store, str("in-the-index"))
			changesErr := a.store.View(func(tx replica.Tx) error { return tx.Changes(0, func(replica.Change) bool { return true }) })
			if hidden := c.damaged && c.index == names; errors.Is(rowErr, ErrDamaged) != hidden || errors.Is(changesErr, ErrDamaged) != (hidden && !c.sealed) {
				t.Errorf("Row gave the error %v, and Changes %v", rowErr, changesErr)
			}
			var err error
			for range 2 {
				if err == nil {
					_, _, err = a.copy.Scrub(p.now, 1000)
				}
			}
			if errors.Is(err, ErrDamaged) != c.damaged || err != nil && !c.damaged {
				t.Errorf("the check gave the error %v", err)
			}
			var doubtful map[string]int64
			if err := a.store.View(func(tx replica.Tx) (err error) { doubtful, err = tx.Doubtful(); return err }); err != nil {
				t.Fatal(err)
			}
			if doubtful["t"] != int64(c.doubtful) {
				t.Errorf("%d rows are doubtful, want %d", doubtful["t"], c.doubtful)
			}
			if n := count(t, a.program, `SELECT count(*) FROM t NOT INDEXED WHERE a = 'y'`); c.damaged && n != 1 {
				t.Errorf("the table has the row %d times", n)
			}
			if n := count(t, a.program, `SELECT count(*) FROM liken_sync_t NOT INDEXED WHERE liken_dead`); c.damaged && n != 0 {
				t.Errorf("%d rows count as deleted", n)
			}
		})
	}
}

// A program can damage any number of rows, and each second read goes through the
// whole table.
func TestTheSecondReadsHaveALimit(t *testing.T) {
	t.Parallel()
	oneGoroutine(t)
	a := &again{since: time.Now()}
	reads := 0
	read := func() error { reads++; return ErrDamaged }
	if err := a.within(read); !errors.Is(err, ErrDamaged) || reads != 1 {
		t.Errorf("got the error %v after %d reads", err, reads)
	}
	a.spent = 1 << 62
	if err := a.within(read); err != nil || reads != 1 {
		t.Errorf("after the limit, got the error %v and %d reads", err, reads)
	}
	if err := (*again)(nil).within(read); err != nil || reads != 1 {
		t.Errorf("without a limit, got the error %v and %d reads", err, reads)
	}
}
