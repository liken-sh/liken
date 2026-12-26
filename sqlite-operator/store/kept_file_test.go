package store

import (
	"errors"
	"flag"
	"fmt"
	"maps"
	"math/rand/v2"
	"path/filepath"
	"strings"
	"testing"

	"github.com/ncruces/go-sqlite3"
	"golang.org/x/sys/unix"

	"github.com/liken-sh/liken/sqlite-operator/replica"
)

// failReadsIn lets reads of the files in dir fail. No test that uses it runs in
// parallel with another one.
func failReadsIn(t *testing.T, dir string, fail func(name string, block int64) bool) (end func()) {
	t.Helper()
	end = FailIO(func(op, path string, at int64) bool {
		return op == "read" && filepath.Dir(path) == dir && fail(filepath.Base(path), at/blockSize)
	})
	t.Cleanup(end)
	return end
}

func wantPartlyRead(t *testing.T, found Salvaged, err error) {
	t.Helper()
	if !errors.Is(err, ErrPartlyRead) || !errors.Is(err, sqlite3.IOERR) || !errors.Is(err, unix.EIO) || errors.Is(err, ErrDamaged) || len(found.Problems) == 0 {
		t.Errorf("got the error %v and the problems %q", err, found.Problems)
	}
}

// brokenWreck also has damaged pages. A damaged page is a problem and no error.
func brokenWreck(t *testing.T) *wreck {
	w := copyOfWreck(t, 500)
	w.flip(t, "t", 1)
	w.flip(t, "liken_sync_w", 1)
	return w
}

func lostIn(t *testing.T, s *Store) (all []string) {
	t.Helper()
	if err := s.View(func(tx replica.Tx) error {
		_, _, err := tx.CheckLost(nil, 1000, func(r replica.CheckedRecord) { all = append(all, fmt.Sprintf("%x, marker %t", r.Sum[:4], r.Marker)) })
		return err
	}); err != nil {
		t.Fatal(err)
	}
	return all
}

// The disk fails during the first salvage. Programs then edit rows that are back,
// and the second salvage brings the rest. It changes nothing that is there.
func TestSalvageAgainAfterTheDiskFailed(t *testing.T) {
	oneGoroutine(t)
	for _, c := range []struct {
		name string
		fail func(string, int64) bool
	}{
		{"every read after the first 20 pages", func(_ string, block int64) bool { return block >= 20 }},
		{"half of the pages", func(_ string, block int64) bool { return block%2 == 1 }},
		{"a page here and there", func(_ string, block int64) bool { return block%16 == 7 }},
		{"every read", func(string, int64) bool { return true }},
	} {
		t.Run(c.name, func(t *testing.T) {
			w := brokenWreck(t)
			healthy := openStore(t, t.TempDir(), salvageSchema)
			want, err := Salvage(t.Context(), w.dir, healthy)
			if err != nil || len(want.Problems) == 0 {
				t.Fatalf("a healthy disk gave %+v and the error %v", want, err)
			}
			dir := t.TempDir()
			into := openStore(t, dir, salvageSchema)
			end := failReadsIn(t, w.dir, c.fail)
			first, err := Salvage(t.Context(), w.dir, into)
			wantPartlyRead(t, first, err)
			end()
			t.Logf("%d of %d rows came back first", first.Rows, want.Rows)
			if first.Rows >= want.Rows {
				t.Fatal("nothing was missing, so this tests nothing")
			}
			p := program(t, dir)
			must(t, p, `UPDATE t SET x = 'edited' WHERE k IN (SELECT k FROM t ORDER BY k LIMIT 5); DELETE FROM w WHERE a IN (SELECT a FROM w ORDER BY a LIMIT 5)`)
			edited := editsOf(t, into, w)
			second, err := Salvage(t.Context(), w.dir, into)
			if err != nil || second.Rows != want.Rows {
				t.Fatalf("got %+v and the error %v", second, err)
			}
			all := every(t, healthy)
			maps.Copy(all, edited)
			got := every(t, into)
			if len(got) != len(all) {
				t.Errorf("%d rows are back, want %d", len(got), len(all))
			}
			for key, row := range all {
				if got[key].Sum() != row.Sum() {
					t.Fatalf("got %+v, want %+v", got[key], row)
				}
			}
			if got, want := lostIn(t, into), lostIn(t, healthy); fmt.Sprint(got) != fmt.Sprint(want) {
				t.Errorf("the lost records are %v, want %v", got, want)
			}
			seq := counterOf(t, into)
			if _, err := Salvage(t.Context(), w.dir, into); err != nil || counterOf(t, into) != seq {
				t.Errorf("a third salvage moved the counter from %d to %d, and the error is %v", seq, counterOf(t, into), err)
			}
		})
	}
}

// editsOf are the rows with a version that the damaged file never had.
func editsOf(t *testing.T, s *Store, w *wreck) map[string]replica.Row {
	rows := every(t, s)
	maps.DeleteFunc(rows, func(key string, row replica.Row) bool { return row.Version.Site == w.site })
	return rows
}

var failOnce = flag.Int("fails.once", 8, "how many times a single read of a damaged file fails")

// A read that fails once is the hardest to notice: the next one is good. When
// Salvage gives no error, it has read everything.
func TestAReadThatFailsOnce(t *testing.T) {
	oneGoroutine(t)
	w := brokenWreck(t)
	healthy := openStore(t, t.TempDir(), salvageSchema)
	reads := 0
	end := failReadsIn(t, w.dir, func(string, int64) bool { reads++; return false })
	if _, err := Salvage(t.Context(), w.dir, healthy); err != nil {
		t.Fatal(err)
	}
	end()
	all, r := every(t, healthy), rand.New(rand.NewPCG(1, 1))
	for range *failOnce {
		at, read := r.IntN(reads)+1, 0
		failReadsIn(t, w.dir, func(string, int64) bool { read++; return read == at })
		into := openStore(t, t.TempDir(), salvageSchema)
		found, err := Salvage(t.Context(), w.dir, into)
		wantPartlyRead(t, found, err)
		for key, row := range every(t, into) {
			if row.Sum() != all[key].Sum() {
				t.Fatalf("after a failure of read %d, got %+v, want %+v", at, row, all[key])
			}
		}
	}
}

// The disk never gives one block of the kept file. Each salvage brings the same
// rows, those around the block, and says that it did not read everything.
func TestSalvageAroundABlockThatNeverComes(t *testing.T) {
	oneGoroutine(t)
	dir := t.TempDir()
	s := openStore(t, dir, small)
	p := program(t, dir)
	insert := func(from, to int) {
		t.Helper()
		must(t, p, fmt.Sprintf(`WITH RECURSIVE n(i) AS (SELECT %d UNION ALL SELECT i + 1 FROM n WHERE i < %d) INSERT INTO t SELECT 'key' || i, hex(randomblob(100)) FROM n`, from, to))
		sealAll(t, s)
	}
	insert(1, 500)
	if _, err := s.Checkpoint(0); err != nil {
		t.Fatal(err)
	}
	insert(501, 750)
	insert(751, 1000)
	aside := t.TempDir()
	if err := setAside(t.Context(), dir, aside); err != nil {
		t.Fatal(err)
	}
	log := int64(len(contents(t, aside)[FileName+"-wal"])) / blockSize
	for _, c := range []struct {
		name, file string
		block      int64
		least      int
	}{
		{"the first block of the database", FileName, 0, 900},
		{"a block in its middle", FileName, 20, 900},
		{"the first block of the log", FileName + "-wal", 0, 500},
		{"a block after the middle of the log", FileName + "-wal", log * 3 / 4, 750},
		{"the last block of the log", FileName + "-wal", log - 1, 750},
	} {
		t.Run(c.name, func(t *testing.T) {
			failReadsIn(t, aside, func(name string, block int64) bool { return name == c.file && block == c.block })
			into := openStore(t, t.TempDir(), small)
			first, err := Salvage(t.Context(), aside, into)
			wantPartlyRead(t, first, err)
			seq := counterOf(t, into)
			second, err := Salvage(t.Context(), aside, into)
			wantPartlyRead(t, second, err)
			t.Logf("%d rows", first.Rows)
			if first.Rows < c.least || second.Rows != first.Rows || counterOf(t, into) != seq {
				t.Errorf("got %d rows and then %d, want %d or more, and the counter went from %d to %d", first.Rows, second.Rows, c.least, seq, counterOf(t, into))
			}
		})
	}
}

// The last frame of the log fails once. When that is the read of SQLite, or of the
// one that looks where the log ends, the tables can have pages of several commits,
// and only the row with a checksum comes back. After any other read, SQLite still
// gets the whole log, and all three do. Two would be the rows of a shorter log.
func TestALogThatFailsOnce(t *testing.T) {
	oneGoroutine(t)
	dir, aside := t.TempDir(), t.TempDir()
	s := openStore(t, dir, small)
	p := program(t, dir)
	must(t, p, `INSERT INTO t VALUES ('sealed', 'x')`)
	sealAll(t, s)
	must(t, p, `PRAGMA wal_checkpoint(TRUNCATE)`) // or the log ends with an earlier one
	must(t, p, `INSERT INTO t VALUES ('two', 'x')`)
	must(t, p, `INSERT INTO t VALUES ('three', 'x')`)
	if err := setAside(t.Context(), dir, aside); err != nil {
		t.Fatal(err)
	}
	last := int64(len(contents(t, aside)[FileName+"-wal"])-1) / blockSize
	rows := map[int]int{}
	for at := 1; ; at++ {
		reads := 0
		end := failReadsIn(t, aside, func(name string, block int64) bool {
			if name != FileName+"-wal" || block != last {
				return false
			}
			reads++
			return reads == at
		})
		found, err := Salvage(t.Context(), aside, openStore(t, t.TempDir(), small))
		end()
		if reads < at {
			break
		}
		wantPartlyRead(t, found, err)
		rows[found.Rows]++
	}
	t.Logf("%v", rows)
	if rows[1] < 2 || rows[2] > 0 {
		t.Errorf("Salvage gave these numbers of rows, each so many times: %v", rows)
	}
}

// SetAside went around a block. The disk is then no longer the problem, and the
// file has all that it will ever have.
func TestABlockThatSetAsideDidNotGet(t *testing.T) {
	oneGoroutine(t)
	w := copyOfWreck(t, 1000)
	// A block with nothing but this index, because small pages share their block.
	pages, bad := map[int64]int{}, int64(0)
	for _, page := range w.pages["liken_leaf_t"] {
		block := (page - 1) * testPage / blockSize
		if pages[block]++; pages[block] == blockSize/testPage {
			bad = block
		}
	}
	aside := t.TempDir()
	end := failReadsIn(t, w.dir, func(_ string, block int64) bool { return block == bad })
	if a, err := SetAside(t.Context(), w.dir, aside); err != nil || a.Unreadable != (Unreadable{Database: blockSize}) || a.Close() != nil {
		t.Fatalf("got %+v and the error %v", a, err)
	}
	end()
	found, err := Salvage(t.Context(), aside, openStore(t, t.TempDir(), salvageSchema))
	if err != nil || found.Rows != len(w.rows) || found.Unreadable != (Unreadable{Database: blockSize}) || !strings.Contains(strings.Join(found.Problems, "\n"), "did not give 4096 bytes") {
		t.Errorf("got %+v and the error %v", found, err)
	}
}

// Without the whole log, the database still has what a checkpoint moved. The caller
// can tell that from a copy that never had a log.
func TestSetAsideWithoutTheLog(t *testing.T) {
	oneGoroutine(t)
	dir, aside := t.TempDir(), t.TempDir()
	s := openStore(t, dir, small)
	p := program(t, dir)
	must(t, p, `INSERT INTO t VALUES ('one', 'x')`)
	sealAll(t, s)
	if _, err := s.Checkpoint(0); err != nil {
		t.Fatal(err)
	}
	must(t, p, `INSERT INTO t VALUES ('two', 'x')`)
	end := failReadsIn(t, dir, func(name string, _ int64) bool { return name == FileName+"-wal" })
	log := int64(len(contents(t, dir)[FileName+"-wal"]))
	want := Unreadable{Log: log}
	if a, err := SetAside(t.Context(), dir, aside); err != nil || a.Unreadable != want || a.Close() != nil {
		t.Fatalf("got %+v and the error %v, want %+v", a, err, want)
	}
	end()
	found, err := Salvage(t.Context(), aside, openStore(t, t.TempDir(), small))
	if err != nil || found.Rows != 1 || found.Unreadable != want || len(found.Problems) == 0 {
		t.Errorf("got %+v and the error %v", found, err)
	}
}
