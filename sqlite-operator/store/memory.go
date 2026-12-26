package store

import (
	"context"
	"errors"
	"fmt"

	"github.com/ncruces/go-sqlite3"
)

// ErrMemory means that SQLite could not get the memory for a statement. A
// damaged index can make it ask for too much, and so can a machine that has too
// little. The store then checks the whole file, and programs can write
// meanwhile. When the check finds damage, the error is also ErrDamaged. In every
// other case nobody proved any damage. Close the store, and open it again after
// a pause.
var ErrMemory = errors.New("SQLite ran out of memory")

// errRanOut is the error of a guard. Store.prove replaces it.
var errRanOut = fmt.Errorf("%w, and its connection is closed", ErrMemory)

// maxCheckMemory limits the check of a file. SQLite needs a bit for each page
// and its cache.
const maxCheckMemory = 64 << 20

// ranOut takes the result of recover. The driver panics when SQLite returns
// SQLITE_NOMEM, and gives no error value to compare with.
func ranOut(panicked any) bool {
	if panicked == nil {
		return false
	}
	if err, ok := panicked.(error); ok && err.Error() == "sqlite3: out of memory" {
		return true
	}
	panic(panicked)
}

// guard runs f, which uses the connection. When SQLite has no memory, nobody
// knows the state of the driver, so the connection is closed, and every later
// guard returns the same error. What f does must not depend on a defer that
// uses the connection, because that would run before the recover.
func (c *conn) guard(f func() error) (err error) {
	if c.failed != nil {
		return c.failed
	}
	defer func() {
		if ranOut(recover()) {
			c.close() // Nobody uses it again. It must not keep a lock.
			c.failed = errRanOut
			err = c.failed
		}
	}()
	if c.c == nil {
		if c.c, err = c.open(); err != nil {
			return err
		}
	}
	return f()
}

// prove looks for damage in the file when a guard ended a connection, or when a
// statement had no end. The caller
// must hold no lock of the store, because the check of a large file takes
// long. It runs once, because the store has to be opened again in any case.
func (s *Store) prove(err error) error {
	cause := ErrMemory
	switch {
	case errors.Is(err, errRanOut):
	case errors.Is(err, errEndless) && !errors.Is(err, ErrDamaged):
		cause = err
	default:
		return err
	}
	s.proof.Do(func() { s.proven = checkFile(s.ctx, s.files, maxCheckMemory) })
	switch {
	case errors.Is(s.proven, ErrDamaged):
		return fmt.Errorf("%w: %w", cause, s.proven)
	case s.proven != nil:
		return fmt.Errorf("%w, and it is not known whether the file is damaged, because the check did not end: %w", cause, s.proven)
	}
	return fmt.Errorf("%w, and a check found no damage in the file", cause)
}

// checkFile reads the whole file with a connection of its own that can use
// little memory.
func checkFile(ctx context.Context, f files, memory int64) (err error) {
	defer func() {
		if ranOut(recover()) {
			err = ErrMemory
		}
	}()
	opened, err := sqlite3.OpenContext(sqlite3.WithMaxMemory(ctx, memory), f.name()+"&mode=rw")
	if err != nil {
		return damage(err)
	}
	c := &conn{c: opened}
	err = keepFiles(opened)
	interruptWith(ctx, opened, func() int64 { return f.blocks() * mostEntries })
	// A merge can make a row that a CHECK refuses. That is no damage.
	err = errors.Join(err, waitForLocks(opened, busyTimeout), damage(script(opened, `PRAGMA ignore_check_constraints = ON; PRAGMA cache_size = -2000`)))
	if err == nil {
		err = quickCheck(c)
	}
	return errors.Join(err, c.end())
}
