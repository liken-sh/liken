package store

import (
	"context"
	"errors"
	"fmt"
	"math"
	"math/rand/v2"
	"time"

	"github.com/ncruces/go-sqlite3"
)

// A damaged page can send a scan of SQLite back to entries that it already
// read. The scan then ends after years, or never, and SQLite does not notice.
// So each statement can do only as much work as the whole file needs.

// errEndless is no proof of damage. Store.prove looks for it.
var errEndless = errors.New("a statement read more entries than the file can have, so it goes in a circle")

const (
	// freeWork is what a statement can do before the size of the file counts.
	freeWork = 10_000
	// mostEntries is how many entries a block of a file has at most. Smaller pages have
	// fewer together, because each has a header.
	mostEntries = (blockSize - 8) / 6
	// freeLoad and loadShare are for the list of the tables. SQLite loads it
	// before the first statement, and parses each entry, which takes much longer
	// than to read one. An entry there has at least 30 bytes and needs 7
	// instructions, so a page of them is less than one unit of work.
	freeLoad  = 100
	loadShare = 200
)

// bounded is the context that interrupts a connection. The driver asks it for an
// error in each step of a statement, and after each 1,000 instructions of SQLite
// within one. That is one unit of work.
type bounded struct {
	context.Context
	// most is how much work the present file needs at most.
	most func() int64
	work
}

type work struct {
	left  int64
	share int64 // the part of most that the statement gets
	asked bool  // left has the result of most
	spent bool
}

// idle is for the work outside a statement of run, such as a new index.
var idle = work{left: math.MaxInt64, asked: true}

func interruptWith(ctx context.Context, c *sqlite3.Conn, most func() int64) {
	c.SetInterrupt(&bounded{Context: ctx, most: most, work: idle})
}

func (b *bounded) Err() error {
	if err := b.Context.Err(); err != nil {
		return err
	}
	if b.left--; b.left > 0 {
		return nil
	}
	if !b.asked {
		b.asked, b.left = true, b.most()/b.share
		return nil
	}
	b.spent = true
	return errEndless
}

// waitForLocks lets a statement wait for the lock of another connection. The
// driver asks the context for an error before each try. That is no work, so the
// statement gets it back.
func waitForLocks(c *sqlite3.Conn, limit time.Duration) error {
	var began time.Time
	return c.BusyHandler(func(ctx context.Context, count int) bool {
		if b, ok := ctx.(*bounded); ok {
			b.left++
		}
		if count == 0 {
			began = time.Now()
		}
		if time.Since(began) >= limit {
			return false
		}
		time.Sleep(rand.N(2 * time.Millisecond))
		return true
	})
}

// contextOf is the context without the count of the work, for what is not SQLite's.
func contextOf(c *sqlite3.Conn) context.Context {
	if b, ok := c.GetInterrupt().(*bounded); ok {
		return b.Context
	}
	return c.GetInterrupt()
}

// begin gives the next statement its own work. The statement can run inside
// another one, so end gets the result.
func begin(c *sqlite3.Conn) (outer work) { return beginWith(c, work{left: freeWork, share: 1}) }

func beginWith(c *sqlite3.Conn, w work) (outer work) {
	if b, ok := c.GetInterrupt().(*bounded); ok {
		outer, b.work = b.work, w
	}
	return outer
}

// loading runs f, which can load the list of the tables. A list with more entries
// than the file has room for is damage.
func loading(c *sqlite3.Conn, f func() error) error {
	outer := beginWith(c, work{left: freeLoad, share: loadShare})
	err := end(c, outer, f())
	if errors.Is(err, errEndless) {
		return fmt.Errorf("%w: loading the list of the tables: %w", ErrDamaged, err)
	}
	return err
}

// end returns the error of the statement, and says so when it had no end.
func end(c *sqlite3.Conn, outer work, err error) error {
	b, ok := c.GetInterrupt().(*bounded)
	if !ok {
		return err
	}
	spent := b.spent
	b.work = outer
	if spent && err != nil && !errors.Is(err, errEndless) {
		return fmt.Errorf("%w: %w", errEndless, err)
	}
	return err
}
