package store

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"runtime/debug"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/liken-sh/liken/sqlite-operator/replica"
)

func rest(t testing.TB, s *Store) {
	t.Helper()
	if err := s.Rest(); err != nil {
		t.Fatal(err)
	}
}

// A copy that rests has no connection, and SQLite deletes the log with the last
// one that closes. Root in a container may do that.
func TestAProgramThatClosesLastKeepsTheLog(t *testing.T) {
	t.Parallel()
	dir := t.TempDir()
	s := openStore(t, dir, small)
	log := filepath.Join(dir, FileName+"-wal")
	before, err := os.Stat(log)
	if err != nil {
		t.Fatal(err)
	}
	for i := 1; i <= 3; i++ {
		rest(t, s) // Without a watch, which would connect at the commit.
		c := program(t, dir)
		must(t, c, fmt.Sprintf(`INSERT INTO t VALUES ('%d', 'x')`, i))
		if err := c.Close(); err != nil {
			t.Fatal(err)
		}
		after, err := os.Stat(log)
		if err != nil || !os.SameFile(before, after) {
			t.Fatalf("the program replaced the log: %v", err)
		}
		if got := len(every(t, s)); got != i {
			t.Errorf("the copy has %d rows, want %d", got, i)
		}
	}
}

// The first connection of all empties the shared memory, because it could be
// from before a crash. The store has the file open, and reads it at any time.
func TestTheSharedMemoryStaysAsItIsDuringARest(t *testing.T) {
	t.Parallel()
	oneGoroutine(t)
	dir := t.TempDir()
	s := openStore(t, dir, small)
	rest(t, s)
	// SQLite does not use these bytes of the header.
	mark, at := []byte("mark"), int64(132)
	memory, err := os.OpenFile(filepath.Join(dir, FileName+"-shm"), os.O_RDWR, 0)
	if err != nil {
		t.Fatal(err)
	}
	defer memory.Close()
	if _, err := memory.WriteAt(mark, at); err != nil {
		t.Fatal(err)
	}
	must(t, program(t, dir), `INSERT INTO t VALUES ('one', 'x')`)
	got := make([]byte, len(mark))
	if _, err := memory.ReadAt(got, at); err != nil || string(got) != string(mark) {
		t.Errorf("the shared memory started again: %q, %v", got, err)
	}
}

// The watch needs no connection, and takes one when a program commits.
func TestAWatchGoesOnDuringARest(t *testing.T) {
	t.Parallel()
	dir := t.TempDir()
	s := openStore(t, dir, small)
	reports := watch(t, s)
	p := program(t, dir)
	for i := int64(1); i <= 3; i++ {
		rest(t, s)
		must(t, p, fmt.Sprintf(`INSERT INTO t VALUES ('%d', 'x')`, i))
		got := until(t, reports, fmt.Sprint("the commit ", i), func(c Commit) bool { return c.Seq >= i })
		if got.Rescan || got.Err != nil {
			t.Fatalf("got %+v", got)
		}
	}
}

// Everything works after a rest, in any order.
func TestEachOperationAfterARest(t *testing.T) {
	t.Parallel()
	operations := map[string]func(s *Store) error{
		"View":       func(s *Store) error { return s.View(func(tx replica.Tx) error { _, err := tx.State(); return err }) },
		"Update":     func(s *Store) error { return s.Update(func(tx replica.Tx) error { _, err := tx.State(); return err }) },
		"Checkpoint": func(s *Store) error { _, err := s.Checkpoint(0); return err },
		"EmptyLog": func(s *Store) error {
			_, err := s.EmptyLog(t.Context(), LogLimits{Wait: time.Second, MostWait: time.Second, MostSync: time.Minute})
			return err
		},
		"Check": func(s *Store) error { return s.Check() },
		"Sync":  func(s *Store) error { return s.Sync() },
		"Apply": func(s *Store) error {
			return s.Apply(t.Context(), readSchema(t, small+`; CREATE TABLE u (k TEXT NOT NULL PRIMARY KEY)`))
		},
		"Rest":      func(s *Store) error { return s.Rest() },
		"the watch": func(s *Store) error { c, _, _ := s.look(logEvent{}); return c.Err },
	}
	for first, one := range operations {
		for second, two := range operations {
			t.Run(first+", "+second, func(t *testing.T) {
				dir := t.TempDir()
				s := openStore(t, dir, small)
				must(t, program(t, dir), `INSERT INTO t VALUES ('one', 'x')`)
				for _, do := range []func(*Store) error{one, two} {
					rest(t, s)
					if err := do(s); err != nil {
						t.Fatal(err)
					}
				}
				if got := len(every(t, s)); got != 1 {
					t.Errorf("the copy has %d rows, want 1", got)
				}
			})
		}
	}
}

// A file that a program replaced during a rest is another database, although it
// has the right name.
func TestAFileReplacedDuringARest(t *testing.T) {
	t.Parallel()
	oneGoroutine(t)
	for _, suffix := range []string{"", "-wal", "-shm"} {
		t.Run(FileName+suffix, func(t *testing.T) {
			dir := t.TempDir()
			s := openStore(t, dir, small)
			rest(t, s)
			name := filepath.Join(dir, FileName+suffix)
			data, err := os.ReadFile(name)
			if err := errors.Join(err, os.Remove(name), os.WriteFile(name, data, 0o666)); err != nil {
				t.Fatal(err)
			}
			if _, err := s.state(); !errors.Is(err, ErrReplaced) {
				t.Errorf("got the error %v, want ErrReplaced", err)
			}
		})
	}
}

// rssAnon is the memory of this process that no file is behind.
func rssAnon(t testing.TB) int {
	t.Helper()
	data, err := os.ReadFile("/proc/self/status")
	if err != nil {
		t.Fatal(err)
	}
	for line := range strings.Lines(string(data)) {
		if rest, ok := strings.CutPrefix(line, "RssAnon:"); ok {
			n, err := strconv.Atoi(strings.Fields(rest)[0])
			if err != nil {
				t.Fatal(err)
			}
			return n
		}
	}
	t.Fatal("no RssAnon")
	return 0
}

// A node can have many copies that nobody uses. A connection has at least 1 MiB
// of its own, and SQLite never gives any of it back before its end.
func TestARestingCopyIsSmall(t *testing.T) {
	oneGoroutine(t)
	const copies = 20
	var stores []*Store
	first := rssAnon(t)
	for range copies {
		dir := t.TempDir()
		s := openStore(t, dir, small)
		p := program(t, dir)
		must(t, p, `WITH RECURSIVE n(i) AS (SELECT 1 UNION ALL SELECT i + 1 FROM n WHERE i < 5000) INSERT INTO t SELECT hex(randomblob(16)), 'x' FROM n`)
		if err := p.Close(); err != nil { // Its memory is not the store's.
			t.Fatal(err)
		}
		sealAll(t, s)
		stores = append(stores, s)
	}
	open := rssAnon(t)
	for _, s := range stores {
		rest(t, s)
	}
	resting := rssAnon(t)
	debug.FreeOSMemory()
	t.Logf("KiB for each copy: open %d, in a rest %d, and %d after a garbage collection", (open-first)/copies, (resting-first)/copies, (rssAnon(t)-first)/copies)
	least := 2048
	if testPage < DefaultPageSize {
		least = 1024 // Each page that a connection keeps is smaller.
	}
	if saved := (open - resting) / copies; saved < least {
		t.Errorf("a rest saves %d KiB, want the %d of two connections", saved, least)
	}
}

// A call that comes too late must not open the copy again, because nobody
// would close it.
func TestNothingOpensAClosedStoreAgain(t *testing.T) {
	t.Parallel()
	for name, before := range map[string]func(*Store) error{
		"after a rest": (*Store).Rest,
		"in use":       func(*Store) error { return nil },
	} {
		t.Run(name, func(t *testing.T) {
			dir := t.TempDir()
			s := openToClose(t, dir, small)
			if err := errors.Join(before(s), s.Close()); err != nil {
				t.Fatal(err)
			}
			for name, call := range map[string]func() error{
				"View":      func() error { return s.View(func(replica.Tx) error { return nil }) },
				"Update":    func() error { return s.Update(func(replica.Tx) error { return nil }) },
				"the watch": func() error { c, _, _ := s.look(logEvent{}); return c.Err },
			} {
				if err := call(); !errors.Is(err, errClosed) {
					t.Errorf("%s: got the error %v, want %v", name, err, errClosed)
				}
			}
			if err := s.Rest(); err != nil {
				t.Error(err)
			}
			if locks := locksOn(t, filepath.Join(dir, FileName)); len(locks) > 0 {
				t.Errorf("the closed store has the locks %q", locks)
			}
		})
	}
}

func BenchmarkViewAfterARest(b *testing.B) {
	s, err := Open(b.Context(), Options{Dir: b.TempDir(), Schema: readSchema(b, small), BootID: testBoot})
	if err != nil {
		b.Fatal(err)
	}
	defer s.Close()
	for b.Loop() {
		if err := s.Rest(); err != nil {
			b.Fatal(err)
		}
		if err := s.View(func(tx replica.Tx) error { _, err := tx.State(); return err }); err != nil {
			b.Fatal(err)
		}
	}
}
