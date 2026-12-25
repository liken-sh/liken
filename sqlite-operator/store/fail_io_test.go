package store

import (
	"errors"
	"flag"
	"fmt"
	"testing"

	"github.com/ncruces/go-sqlite3"
	"golang.org/x/sys/unix"
)

var refillStep = flag.Int("refill.every", 10, "let only every n-th read, write, and sync of a refill fail")

// opened is openStore for a test that closes it.
func opened(t *testing.T, dir string) *Store {
	t.Helper()
	s, err := Open(t.Context(), Options{Dir: dir, Schema: readSchema(t, small), BootID: testBoot})
	if err != nil {
		t.Fatal(err)
	}
	return s
}

// The disk fails at one step of a refill, once or from then on. The file then has the
// old contents or the new ones, and the next refill ends the work.
func TestRefillOnADiskThatFails(t *testing.T) {
	oneGoroutine(t)
	prepare := func(t *testing.T, at, size int64) (dir string, holder *sqlite3.Conn) {
		dir = t.TempDir()
		s := opened(t, dir)
		holder = program(t, dir)
		must(t, holder, `WITH RECURSIVE n(i) AS (SELECT 1 UNION ALL SELECT i + 1 FROM n WHERE i < 300) INSERT INTO t SELECT i, hex(randomblob(50)) FROM n`)
		if _, err := s.Checkpoint(0); err != nil {
			t.Fatal(err)
		}
		if err := s.Close(); err != nil {
			t.Fatal(err)
		}
		breakFile(t, dir, at, size)
		return dir, holder
	}
	newCopy := func(t *testing.T) *Store {
		dir := t.TempDir()
		s := openStore(t, dir, small)
		must(t, program(t, dir), `INSERT INTO t VALUES ('new', 'y')`)
		return s
	}
	for _, c := range []struct {
		name     string
		at, size int64
	}{{"the first page is broken", 0, pageSize}, {"later pages are broken", 5 * pageSize, 10 * pageSize}} {
		t.Run(c.name, func(t *testing.T) {
			// run fails the step with the number at of the files in dir.
			run := func(dir string, at int, stays bool, f func() error) (steps int, err error) {
				end := FailIO(func(_, path string, _ int64) bool {
					if path != dir+"/"+FileName && path != dir+"/"+FileName+"-wal" {
						return false
					}
					steps++
					return steps == at || stays && at > 0 && steps > at
				})
				defer end()
				err = f()
				return steps, err
			}
			dir, _ := prepare(t, c.at, c.size)
			steps, err := run(dir, 0, false, func() error { return Refill(t.Context(), dir, "boot", newCopy(t), nil) })
			if err != nil {
				t.Fatal(err)
			}
			states := map[string]int{}
			for at := 1; at <= steps; at += *refillStep {
				for _, stays := range []bool{false, true} {
					what := fmt.Sprintf("step %d of %d, stays %t", at, steps, stays)
					dir, holder := prepare(t, c.at, c.size)
					_, failed := run(dir, at, stays, func() error { return Refill(t.Context(), dir, "boot", newCopy(t), nil) })
					if failed != nil && errors.Is(failed, ErrDamaged) {
						t.Errorf("%s: a failure of the disk counts as damage: %v", what, failed)
					}
					s, err := Open(t.Context(), Options{Dir: dir, BootID: "boot", Schema: readSchema(t, small)})
					state := "the old contents"
					if err == nil {
						state = fmt.Sprintf("%d rows, new site %t", len(changes(t, s, 0)), s.HasNewSite())
						if err := errors.Join(s.Check(), s.Close()); err != nil {
							t.Errorf("%s: %v", what, err)
						}
					} else if !errors.Is(err, ErrDamaged) {
						t.Errorf("%s: %v", what, err)
					}
					states[state]++
					if failed == nil && state != "1 rows, new site false" {
						t.Errorf("%s: Refill gave no error, and the file has %s", what, state)
					}
					if err := Refill(t.Context(), dir, "boot", newCopy(t), nil); err != nil {
						t.Fatalf("%s: the next refill: %v", what, err)
					}
					if n := count(t, holder, `SELECT count(*) FROM t WHERE k = 'new'`); n != 1 {
						t.Errorf("%s: the program sees %d new rows", what, n)
					}
				}
			}
			t.Logf("%d steps: %v", steps, states)
			for state := range states {
				if state != "the old contents" && state != "1 rows, new site false" {
					t.Errorf("a file has %s", state)
				}
			}
		})
	}
}

func TestEachKindOfStepCanFail(t *testing.T) {
	oneGoroutine(t)
	dir := t.TempDir()
	for _, op := range []string{"read", "write", "sync"} {
		if err := opened(t, dir).Close(); err != nil {
			t.Fatal(err)
		}
		end := FailIO(func(o, _ string, _ int64) bool { return o == op })
		s, err := Open(t.Context(), Options{Dir: dir, BootID: "another " + op})
		if s != nil {
			s.Close()
		}
		if aside := setAside(t.Context(), dir, t.TempDir()); !errors.Is(aside, unix.EIO) {
			t.Errorf("SetAside with each %s failing gave the error %v", op, aside)
		}
		end()
		if err == nil || errors.Is(err, ErrDamaged) || !errors.Is(err, sqlite3.IOERR) && !errors.Is(err, unix.EIO) {
			t.Errorf("Open with each %s failing gave the error %v", op, err)
		}
	}
}
