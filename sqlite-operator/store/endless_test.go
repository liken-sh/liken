package store

import (
	"context"
	"encoding/binary"
	"errors"
	"os"
	"path/filepath"
	"slices"
	"testing"
	"time"

	"github.com/liken-sh/liken/sqlite-operator/replica"
)

// Two random wrecks of the same seed must be the same file, or a seed that fails
// says nothing.
func TestAWreckComesFromItsSeed(t *testing.T) {
	t.Parallel()
	oneGoroutine(t)
	a, b := newWreckOf(t, 5, oldRows), newWreckOf(t, 5, oldRows)
	if contents(t, a.dir)[FileName] != contents(t, b.dir)[FileName] {
		t.Error("the same seed made two different files")
	}
}

// Two pages have whole rows, and rows whose IDs are garbage. SQLite finds damage
// when the salvage reads such a row. A scan of the same connection then went on
// at an earlier row, and found the same garbage again.
func TestSalvageEndsNextToADamagedRowID(t *testing.T) {
	t.Parallel()
	w := newWreck(t)
	pages := w.pages["liken_sync_t"]
	breakFile(t, w.dir, (pages[14]-1)*testPage+293, 1615)
	breakFile(t, w.dir, (pages[78]-1)*testPage+1584, 1959)
	ctx, cancel := context.WithTimeout(t.Context(), 20*time.Second)
	defer cancel()
	found, err := Salvage(ctx, w.dir, openStore(t, t.TempDir(), salvageSchema))
	if err != nil || found.Stopped || found.Rows < 2*oldRows-100 {
		t.Errorf("got %+v and the error %v", found, err)
	}
}

// fold makes every entry of six levels of a tree point at one page of the next
// level. A scan of the few pages then finds billions of entries.
func (w *wreck) fold(t *testing.T, name string, root int64) {
	t.Helper()
	path := filepath.Join(w.dir, FileName)
	file, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	page := func(number int64) []byte { return file[(number-1)*testPage:][:testPage] }
	// The pages between the first and the last one can come from any tree.
	others := w.pages["w"]
	levels := slices.Concat([]int64{root}, others[len(others)-5:], w.pages[name][:1])
	for i, number := range levels[:len(levels)-1] {
		if name == "sqlite_schema" {
			interior(page(number), number, uint32(levels[i+1]))
			continue
		}
		p := page(number)
		copy(p, page(root))
		binary.BigEndian.PutUint32(p[8:], uint32(levels[i+1]))
		for cell := range int(binary.BigEndian.Uint16(p[3:])) {
			binary.BigEndian.PutUint32(p[binary.BigEndian.Uint16(p[12+2*cell:]):], uint32(levels[i+1]))
		}
	}
	if err := os.WriteFile(path, file, 0o600); err != nil {
		t.Fatal(err)
	}
}

// interior makes a page of a table with many entries for one child. The first page
// of a file keeps the header of the file.
func interior(p []byte, number int64, child uint32) {
	const entries, size = min(200, testPage/10), 5
	at := 0
	if number == 1 {
		at = 100
	}
	clear(p[at:])
	p[at] = 5
	binary.BigEndian.PutUint16(p[at+3:], entries)
	binary.BigEndian.PutUint16(p[at+5:], testPage-entries*size)
	binary.BigEndian.PutUint32(p[at+8:], child)
	for i := range entries {
		cell := testPage - (i+1)*size
		binary.BigEndian.PutUint16(p[at+12+2*i:], uint16(cell))
		binary.BigEndian.PutUint32(p[cell:], child)
		p[cell+4] = 100 // the row ID
	}
}

// Nothing that reads such a file may run for ever, and no check calls it healthy.
func TestEveryReadOfAFoldedTreeEnds(t *testing.T) {
	t.Parallel()
	for _, name := range []string{"sqlite_schema", "t", "w", "liken_sync_t", "liken_sync_w", "liken_seq_t", "liken_leaf_t", "sqlite_autoindex_liken_sync_t_1"} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			w := copyOfWreck(t, *wreckRows)
			w.fold(t, name, w.roots[name])
			dir := filepath.Join(t.TempDir(), "in use")
			if err := os.CopyFS(dir, os.DirFS(w.dir)); err != nil {
				t.Fatal(err)
			}
			ctx, cancel := context.WithTimeout(t.Context(), 4*time.Minute) // seconds, but 15 times as long with -race
			defer cancel()

			if err := checkFile(ctx, prepared(t, w.dir), maxCheckMemory); !errors.Is(err, ErrDamaged) {
				t.Errorf("the check of the file: %v, want %v", err, ErrDamaged)
			}
			if found, err := Salvage(ctx, w.dir, openStore(t, t.TempDir(), salvageSchema)); err != nil || found.Stopped || found.Rows > len(w.rows) {
				t.Errorf("Salvage: %+v and the error %v", found, err)
			}
			s, err := Open(ctx, Options{Dir: dir, BootID: testBoot})
			if err != nil {
				if !errors.Is(err, ErrDamaged) {
					t.Errorf("Open: %v", err)
				}
				return
			}
			defer s.Close()
			reads := map[string]func(replica.Tx) error{
				"Changes": func(tx replica.Tx) error { return tx.Changes(0, func(replica.Change) bool { return true }) },
				"Sums":    func(tx replica.Tx) error { return tx.Sums(func(uint16, replica.Sum) {}) },
				"Leaf":    func(tx replica.Tx) error { return tx.Leaf(7, func(replica.Listed) bool { return true }) },
				"Strays": func(tx replica.Tx) error {
					_, _, err := tx.Strays(replica.Key{}, 1000, func(replica.Row) bool { return true })
					return err
				},
			}
			for read, f := range reads {
				if err := s.View(f); err != nil && !errors.Is(err, ErrDamaged) {
					t.Errorf("%s: %v", read, err)
				}
			}
			if err := s.Check(); !errors.Is(err, ErrDamaged) {
				t.Errorf("Check: %v, want %v", err, ErrDamaged)
			}
			if err := ctx.Err(); err != nil {
				t.Error("only the time limit ended a read")
			}
		})
	}
}

// The end of the context also ends a statement that returns no row.
func TestTheEndOfTheContextEndsALongStatement(t *testing.T) {
	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	s, err := Open(ctx, Options{Dir: t.TempDir(), Schema: readSchema(t, small), BootID: testBoot})
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	time.AfterFunc(50*time.Millisecond, cancel)
	began := time.Now()
	err = s.View(func(replica.Tx) error {
		return s.reader.c.Exec(`WITH n(i) AS (SELECT 1 UNION ALL SELECT i + 1 FROM n) SELECT count(*) FROM n`)
	})
	if took := time.Since(began); err == nil || took > 5*time.Second {
		t.Errorf("the statement ended after %v with the error %v", took, err)
	}
}

// A statement that no healthy file needs ends by itself, and the file, which is
// healthy, is not called damaged.
func TestAStatementWithoutAnEndIsNoDamage(t *testing.T) {
	t.Parallel()
	oneGoroutine(t)
	s := openStore(t, t.TempDir(), small)
	err := s.View(func(tx replica.Tx) error {
		return s.reader.exec(`WITH n(i) AS (SELECT 1 UNION ALL SELECT i + 1 FROM n) SELECT count(*) FROM n`)
	})
	if !errors.Is(err, errEndless) || errors.Is(err, ErrDamaged) {
		t.Errorf("got the error %v, want only %v", err, errEndless)
	}
	if err := s.View(func(tx replica.Tx) error { _, err := tx.State(); return err }); err != nil {
		t.Errorf("the next read: %v", err)
	}
}

// A wait for the lock of another connection is no work, however long it takes. It
// must not make a healthy file look damaged.
func TestAWaitIsNoWork(t *testing.T) {
	t.Parallel()
	dir := t.TempDir()
	s := openStore(t, dir, small)
	p := program(t, dir)
	must(t, p, `BEGIN IMMEDIATE`)
	released := make(chan error)
	time.AfterFunc(1500*time.Millisecond, func() { released <- p.Exec(`COMMIT`) })
	if err := script(s.writer.c, `BEGIN IMMEDIATE; ROLLBACK`); err != nil {
		t.Errorf("after the wait: %v", err)
	}
	if err := <-released; err != nil {
		t.Fatal(err)
	}
}
