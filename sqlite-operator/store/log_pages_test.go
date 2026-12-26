package store

import (
	"encoding/binary"
	"os"
	"testing"

	"github.com/ncruces/go-sqlite3"
)

// A row that a program changes every second costs each copy these pages of the
// log every second.
func TestAnEditOfOneRowWritesFewPages(t *testing.T) {
	oneGoroutine(t)
	defer func(old string) { pairSchema = old }(pairSchema)
	pairSchema = `CREATE TABLE t (k TEXT NOT NULL PRIMARY KEY, a TEXT NOT NULL DEFAULT '', at INTEGER NOT NULL DEFAULT 0, still TEXT NOT NULL DEFAULT '');
CREATE INDEX t_still ON t (still);
CREATE INDEX t_at ON t (at);`
	p := newPair(t, "a", "b", "c")
	// Each tree has more than one page, so none of them shares its root with another.
	p.exec("a", `WITH RECURSIVE n(i) AS (SELECT 1 UNION ALL SELECT i + 1 FROM n WHERE i < 500)
		INSERT INTO t SELECT printf('%05d', i), 'a', i, 'still ' || i FROM n`)
	for range 3 {
		p.round()
	}
	logged := func(name string) uint32 {
		log, err := os.Open(p.n[name].dir + "/" + FileName + "-shm")
		p.must(err)
		defer log.Close()
		var frames [4]byte
		_, err = log.ReadAt(frames[:], memoryLastAt)
		p.must(err)
		return binary.NativeEndian.Uint32(frames[:])
	}
	const edits = 20
	before := logged("b")
	for i := range edits {
		p.now += 1000
		for _, name := range p.names {
			if due := p.n[name].copy.Deadline(); due != 0 && due <= p.now {
				p.take(name)(p.n[name].copy.Tick(p.now))
			}
		}
		p.exec("a", `UPDATE t SET a = 'b', at = ? WHERE k = '00500'`, int64(1000+i))
		p.deliver()
	}
	// The table, the index of at, the versions, their two indexes, and liken_state.
	if got := logged("b") - before; got > 6*edits+edits/2 {
		t.Errorf("%d edits wrote %d pages to the log of the other copy, want about 6 for each", edits, got)
	}
	p.round()
	if wrong := p.settled(); wrong != "" {
		t.Error(wrong)
	}
}

// Each set of columns that changed has its own statement, and none of them can
// leave out a value or an entry of an index.
func TestAMergeWritesEachChangeOfAnIndexedColumn(t *testing.T) {
	oneGoroutine(t)
	defer func(old string) { pairSchema = old }(pairSchema)
	pairSchema = `CREATE TABLE t (k TEXT NOT NULL PRIMARY KEY, a TEXT NOT NULL DEFAULT '', b TEXT COLLATE NOCASE, c);
CREATE INDEX t_ab ON t (a, b);
CREATE INDEX t_c ON t (c) WHERE a <> '';
CREATE INDEX t_len ON t (length(b));`
	p := newPair(t, "a", "b", "c")
	p.exec("a", `INSERT INTO t VALUES ('1', 'x', 'y', 1)`)
	for _, set := range []string{
		`a = 'z'`, `b = 'Y'`, `b = 'why'`, `b = NULL`, `c = 1.0`, `c = '1'`, `c = x'31'`, `a = ''`, `a = 'z', c = 2`, `b = 'b', c = 3`, `a = 'a', b = 'B', c = NULL`,
	} {
		p.exec("a", `UPDATE t SET `+set+` WHERE k = '1'`)
		p.deliver()
		const row = `SELECT concat_ws(' ', quote(a), quote(b), quote(c), typeof(c)) FROM t`
		if a, b := p.text("a", row), p.text("b", row); a != b {
			t.Fatalf("after SET %s, the other copy has %s, want %s", set, b, a)
		}
		p.must(each(p.n["b"].program, func(r *sqlite3.Stmt) error {
			if got := r.ColumnText(0); got != "ok" {
				t.Errorf("after SET %s, the check of the other copy says %s", set, got)
			}
			return nil
		}, `PRAGMA integrity_check`))
	}
	p.round()
	if wrong := p.settled(); wrong != "" {
		t.Error(wrong)
	}
}
