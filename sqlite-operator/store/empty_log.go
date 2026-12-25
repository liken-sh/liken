package store

import (
	"context"
	"errors"
	"fmt"
	"math"
	"time"

	"github.com/ncruces/go-sqlite3"
)

const (
	// mostUnderLock is how many pages EmptyLog moves at most while the programs wait. A
	// program that keeps a read transaction open soon holds back more than that.
	mostUnderLock = 8000
	// mostRoundsToEmpty is how often it syncs to get there. A program writes during the
	// sync of one round, and the next one has only that to do.
	mostRoundsToEmpty = 5
	// mostForLocks is how long it waits for the programs that write or make a checkpoint.
	// With the defaults of SQLite, a program does that after almost each commit while the log
	// is long. No program waits meanwhile.
	mostForLocks = 2 * time.Second
)

// LogLimits say when EmptyLog has work, and how long the programs can wait for it.
type LogLimits struct {
	// Size is how many bytes the log can have.
	Size int64
	// Wait is how long a commit waits at most, for a log of up to Large bytes. For a larger
	// one, it grows with the log to MostWait, at twice as many bytes.
	Large          int64
	Wait, MostWait time.Duration
}

func (l LogLimits) wait(size int64) time.Duration {
	over := float64(size-l.Large) / float64(max(1, l.Large))
	return l.Wait + time.Duration(min(max(over, 0), 1)*float64(l.MostWait-l.Wait))
}

// Emptied is what EmptyLog did.
type Emptied struct {
	// Size is how many bytes the log had.
	Size int64
	// Held is how long the store had the write lock.
	Held time.Duration
	// Done is whether the log is short now. Otherwise a reader was there for too long, a
	// program keeps a read transaction open, or the disk is slower than the programs.
	Done bool
}

// LogSize is how many bytes the file of the log has.
func (s *Store) LogSize() (int64, error) { return s.files.logSize() }

// EmptyLog empties a log that is too long. SQLite starts the log again from its front only
// when every page of it is in the database and no reader uses it. Beside programs that
// read all the time, that moment never comes by itself, so the log would grow without a
// limit.
//
// EmptyLog keeps the write lock until that moment. New readers then need only the
// database, and the old ones end soon. It has a connection of its own, so View and Update
// go on meanwhile. An Update waits for the lock as the programs do. Close waits for
// EmptyLog, so end ctx before it.
func (s *Store) EmptyLog(ctx context.Context, limits LogLimits) (e Emptied, err error) {
	s.emptying.Lock()
	defer s.emptying.Unlock()
	if e.Size, err = s.files.logSize(); err == nil && e.Size <= limits.Size {
		return Emptied{Size: e.Size, Done: true}, nil
	}
	if err == nil {
		err = s.emptyLog(ctx, limits, &e)
	}
	if ctx.Err() != nil {
		return e, ctx.Err()
	}
	if err != nil {
		return Emptied{Size: e.Size, Held: e.Held}, fmt.Errorf("emptying the log: %w", damage(err))
	}
	return e, nil
}

func (s *Store) emptyLog(ctx context.Context, limits LogLimits, e *Emptied) error {
	c, err := connect(ctx, s.files, s.busyLimit, ``)
	if err != nil {
		return err
	}
	c.waits = s.emptyWaits
	defer func() { s.emptyWaits = c.waits }()
	err = c.guard(func() error {
		giveUp := time.Now().Add(mostForLocks)
		for round := range mostRoundsToEmpty {
			took, err := s.shortenLog(ctx, c, giveUp)
			if err != nil {
				return err
			}
			size, err := s.files.logSize()
			if err != nil {
				return err
			}
			// The last sync is a forecast of the one under the lock.
			wait, last := limits.wait(size), round == mostRoundsToEmpty-1
			if took > wait || took > wait/2 && !last {
				continue
			}
			if err := c.lockToWrite(ctx, max(tryLimit, time.Until(giveUp))); errors.Is(err, ErrBusy) {
				return ctx.Err()
			} else if err != nil {
				return err
			}
			start := time.Now()
			if left := s.files.pending(); left <= mostUnderLock || left == pendingUnsure || size > limits.Large {
				e.Done, err = s.emptyLocked(ctx, c, wait)
				err = errors.Join(err, c.unlock())
				e.Held = time.Since(start)
				return err
			}
			if err := c.unlock(); err != nil {
				return err
			}
		}
		return nil
	})
	if errors.Is(err, errHeld) {
		err = nil
	}
	return errors.Join(err, c.close())
}

// errHeld ends a try that cannot succeed now.
var errHeld = errors.New("a reader or another checkpoint holds the log")

// shortenLog does most of the work, and the slow syncs, before any program waits. It
// returns how long the sync took.
func (s *Store) shortenLog(ctx context.Context, c *conn, giveUp time.Time) (took time.Duration, err error) {
	for before := math.MaxInt; ; {
		left, err := c.moveLog()
		if err == nil && left <= mostUnderLock {
			break
		}
		// What a program wrote during one move is less than that move had. What a reader
		// holds does not get less.
		if err == nil && left >= before || !time.Now().Before(giveUp) {
			return 0, errHeld
		}
		if err == nil {
			before = left
		} else if !errors.Is(err, sqlite3.BUSY) {
			return 0, err
		}
		if err := ctx.Err(); err != nil {
			return 0, err
		}
		time.Sleep(time.Millisecond)
	}
	start := time.Now()
	if err := s.Sync(); err != nil {
		return 0, err
	}
	return time.Since(start), ctx.Err()
}

// emptyLocked needs the write lock.
func (s *Store) emptyLocked(ctx context.Context, c *conn, wait time.Duration) (done bool, err error) {
	end := time.Now().Add(wait)
	for {
		left, err := c.moveLog()
		if err != nil && !errors.Is(err, sqlite3.BUSY) {
			return false, err
		}
		if err == nil && left == 0 {
			break
		}
		if ctx.Err() != nil || !time.Now().Before(end) {
			return false, ctx.Err()
		}
		time.Sleep(time.Millisecond)
	}
	// SQLite syncs the database only when it moves a page itself. A program with
	// synchronous=OFF can have moved the last ones, and the log is still the only place on
	// the disk that has them. Now nobody can move another one.
	if err := s.Sync(); err != nil {
		return false, err
	}
	if err := waitForLocks(c.c, max(0, time.Until(end))); err != nil {
		return false, err
	}
	_, _, err = c.c.WALCheckpoint("main", sqlite3.CHECKPOINT_TRUNCATE)
	if errors.Is(err, sqlite3.BUSY) {
		return false, nil // A reader still uses the log.
	}
	return err == nil, err
}

// moveLog moves what no reader holds into the database, and says how many pages are left.
// BUSY is the error while another connection does it.
func (c *conn) moveLog() (left int, err error) {
	log, moved, err := c.c.WALCheckpoint("main", sqlite3.CHECKPOINT_PASSIVE)
	return log - moved, err
}
