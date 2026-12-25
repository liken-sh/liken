package store

import (
	"context"
	"errors"
	"fmt"
	"math"
	"sync/atomic"
	"time"

	"github.com/ncruces/go-sqlite3"
)

const (
	// mostUnderLock is how many pages EmptyLog moves at most while the programs wait. A
	// program that keeps a read transaction open soon holds back more than that.
	mostUnderLock = 8000
	// mostForLocks is how long it waits for the programs that write.
	mostForLocks = 2 * time.Second
	// mostForCheckpoints is how long it waits for the checkpoints of others. With the defaults
	// of SQLite, a program makes one after almost each commit while the log is long, and on a
	// slow disk one of them can take many seconds.
	mostForCheckpoints = 30 * time.Second
	// shortTurn is how long the programs have between two waits for a log that is far too long.
	// A program that waits for the lock tries again after 100 ms at most.
	shortTurn = 200 * time.Millisecond
)

// LogLimits say when EmptyLog has work, and how long the programs can wait for it.
type LogLimits struct {
	// Size is how many bytes the log can have.
	Size int64
	// Wait is how long a commit waits at most, for a log of up to Large bytes. For a larger
	// one, the wait for the readers grows with the log to MostWait, at twice as many bytes.
	Large          int64
	Wait, MostWait time.Duration
	// MostSync is how long a commit waits at most for the readers and the disk together. A
	// commit waits for a disk that is so slow only when the log has more than Large bytes,
	// because the programs are faster than the disk then, and it would fill up.
	MostSync time.Duration
	// Held gets how long the store had the write lock, each time and at once, because one call
	// of EmptyLog can take long. It runs beside the caller.
	Held func(time.Duration)
	// Slow gets the size of the log when the disk is so slow that the programs have to wait more
	// than once, one time in each call. It runs beside the caller too.
	Slow func(size int64)
	// Share is how many times as long as a wait the programs have without one after it, while
	// the log has less.
	Share int
}

func (l LogLimits) wait(size int64) time.Duration {
	over := float64(size-l.Large) / float64(max(1, l.Large))
	return l.Wait + time.Duration(min(max(over, 0), 1)*float64(l.MostWait-l.Wait))
}

// Emptied is what EmptyLog did.
type Emptied struct {
	// Size is how many bytes the log had at most, as far as EmptyLog saw.
	Size int64
	// Held is how long the store had the write lock at once.
	Held time.Duration
	// Done is whether the log is short now. Otherwise a reader was there for too long, a
	// program keeps a read transaction open, or the disk is slower than the programs.
	Done bool
	// Pause is how long to wait before the next call, so that the programs get their share.
	Pause time.Duration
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
		if !errors.Is(err, ctx.Err()) {
			err = errors.Join(ctx.Err(), err) // An error of the disk comes only once.
		}
		return e, damage(err)
	}
	if err != nil {
		return Emptied{Size: e.Size, Held: e.Held}, fmt.Errorf("emptying the log: %w", damage(err))
	}
	return e, nil
}

func (s *Store) emptyLog(ctx context.Context, limits LogLimits, e *Emptied) error {
	syncFiles, closeFiles, err := s.files.again()
	if err != nil {
		return err
	}
	t := &emptying{s: s, limits: limits, e: e, syncFiles: syncFiles}
	if t.lock, err = connect(ctx, s.files, s.busyLimit, ``); err != nil {
		return errors.Join(err, closeFiles())
	}
	if t.move, err = connect(ctx, s.files, s.busyLimit, ``); err != nil {
		return errors.Join(err, t.lock.close(), closeFiles())
	}
	t.lock.waits = s.emptyWaits
	defer func() { s.emptyWaits = t.lock.waits }()
	err = t.lock.guard(func() error { return t.run(ctx) })
	if errors.Is(err, errHeld) {
		e.Pause, err = time.Duration(limits.Share)*e.Held, nil
	}
	if t.work != nil {
		<-t.work.done
		if !errors.Is(t.work.err, errHeld) && !errors.Is(err, t.work.err) {
			err = errors.Join(err, t.work.err)
		}
	}
	return errors.Join(err, t.lock.close(), t.move.close(), closeFiles())
}

// errHeld ends a try that cannot succeed now.
var errHeld = errors.New("a reader or another checkpoint holds the log")

// emptying is one call of EmptyLog.
type emptying struct {
	s      *Store
	limits LogLimits
	e      *Emptied
	// lock is the connection that has the write lock, and move is the one that does the slow
	// work, so the lock can go back meanwhile.
	lock, move *conn
	syncFiles  func() error
	work       *moving // the last one, and it can still run
	slow       bool    // whether Slow was called
}

// moving is one piece of the slow work: it moves the pages of the log into the database, and
// syncs both. SQLite makes the same syncs itself, because the connection has
// synchronous=NORMAL. So a page is on the disk before a program can write over its place in
// the log, and the programs can commit, start the log again and make checkpoints meanwhile.
type moving struct {
	done chan struct{}
	// left is how many pages it could not move, because of a reader, and upto is how many are
	// in the database.
	left, upto int
	// moved is allMoved between the move and the sync.
	moved string
	// locked is whether it waited for the readers under the write lock.
	locked bool
	took   time.Duration
	err    error
	// blocked is whether it waits for the checkpoint of another, which can be a copy of the
	// whole file. To stop the programs does not help then.
	blocked atomic.Bool
}

// start waits until a time for the readers. The time is zero when the programs do not wait.
func (t *emptying) start(ctx context.Context, until time.Time) {
	w := &moving{done: make(chan struct{}), locked: !until.IsZero()}
	t.work = w
	go func() {
		defer close(w.done)
		start := time.Now()
		w.err = t.move.guard(func() error { return w.run(ctx, t, until) })
		w.took = time.Since(start)
	}()
}

func (w *moving) run(ctx context.Context, t *emptying, until time.Time) (err error) {
	for before := math.MaxInt; ; before = w.left {
		if err = w.move(ctx, t.move); err != nil {
			return err
		}
		// What a program wrote during one move is not in left. What a reader holds does not
		// get less.
		if w.left <= mostUnderLock || w.left >= before {
			break
		}
	}
	for w.left > 0 && time.Now().Before(until) {
		time.Sleep(time.Millisecond)
		if err = w.move(ctx, t.move); err != nil {
			return err
		}
	}
	if w.left > 0 && w.locked || w.left > mostUnderLock {
		return nil
	}
	// SQLite syncs the database only when it moves a page itself. A program with
	// synchronous=OFF can have moved the last ones, and the log is still the only place on
	// the disk that has them.
	w.moved = t.s.files.allMoved()
	return t.syncFiles()
}

// move moves what no reader holds into the database.
func (w *moving) move(ctx context.Context, c *conn) error {
	for giveUp := time.Now().Add(mostForCheckpoints); ; time.Sleep(time.Millisecond) {
		free, err := c.isFree(checkpointLock)
		if err != nil {
			return err
		}
		w.blocked.Store(!free)
		if free {
			log, moved, err := c.c.WALCheckpoint("main", sqlite3.CHECKPOINT_PASSIVE)
			if !errors.Is(err, sqlite3.BUSY) {
				w.left, w.upto = log-moved, moved
				return err
			}
		}
		if err := ctx.Err(); err != nil {
			return err
		}
		if !time.Now().Before(giveUp) {
			return errHeld
		}
	}
}

func (w *moving) over() bool {
	select {
	case <-w.done:
		return true
	default:
		return false
	}
}

// nothingSince is whether every page was in the database before the last sync began, and
// nobody committed or moved a page since. Then the disk has everything after that sync.
func (t *emptying) nothingSince() bool {
	return t.work.over() && t.work.moved != "" && t.work.moved == t.s.files.allMoved()
}

// run ends when the log is short, or when a reader stays. It does most of the work before any
// program waits.
//
// On a disk that is slower than the programs, each piece of the work would leave more behind
// than the last one. So over Large bytes, the programs do not get the time of a whole piece.
// They have only a short turn between two waits, and the work goes on meanwhile.
func (t *emptying) run(ctx context.Context) error {
	for {
		size, err := t.s.files.logSize()
		if err != nil {
			return err
		}
		if t.work == nil || t.work.over() {
			t.start(ctx, time.Time{})
		}
		if size <= t.limits.Large {
			t.turn(ctx, t.limits.Large, math.MaxInt64, t.work.done)
		} else if t.e.Held == 0 { // Otherwise they had their turn.
			t.turn(ctx, math.MaxInt64, shortTurn, t.work.done)
		}
		if err := t.failed(ctx); err != nil {
			return err
		}
		// Up to Large bytes, the programs do not wait for a reader that holds so much. For a
		// larger log they do, because beside reads that overlap there is always one. But one
		// reader that was there for a whole wait will stay for the next one too.
		if t.work.over() && t.work.left > mostUnderLock && (size <= t.limits.Large || t.work.upto+1 == t.s.heldAt) {
			return errHeld
		}
		if t.work.blocked.Load() {
			t.turn(ctx, math.MaxInt64, shortTurn, t.work.done)
			continue
		}
		end, held, err := t.wait(ctx)
		t.e.Held = max(t.e.Held, held)
		if err != nil {
			return err
		}
		switch end {
		case logEmptied:
			t.e.Done, t.s.heldAt = true, 0
			return nil
		case readerStayed:
			t.e.Pause, t.s.heldAt = time.Duration(t.limits.Share)*held, t.work.upto+1
			return nil
		case diskTooSlow:
			if !t.slow && t.limits.Slow != nil {
				t.limits.Slow(t.e.Size)
			}
			t.slow = true
			t.turn(ctx, t.limits.Large, max(shortTurn, time.Duration(t.limits.Share)*held), nil)
		case tooMuchLeft:
			if t.work.over() && t.work.err == nil {
				t.turn(ctx, t.limits.Large, t.work.took, nil) // The programs need the disk too.
			}
		}
		// The kernel tells an error of the disk once, so it must not wait.
		if err := t.failed(ctx); err != nil {
			return err
		}
	}
}

// failed is the error of the last work, when that is over, or of the context.
func (t *emptying) failed(ctx context.Context) error {
	if t.work.over() && t.work.err != nil {
		return t.work.err
	}
	return ctx.Err()
}

// wait has the write lock, so the programs wait.
func (t *emptying) wait(ctx context.Context) (end emptyEnd, held time.Duration, err error) {
	if err := t.lock.lockToWrite(ctx, mostForLocks); errors.Is(err, ErrBusy) {
		return 0, 0, errors.Join(errHeld, ctx.Err())
	} else if err != nil {
		return 0, 0, err
	}
	start := time.Now()
	size, err := t.s.files.logSize()
	t.e.Size = max(t.e.Size, size)
	if err == nil {
		end, err = t.locked(ctx, size)
	}
	err = errors.Join(err, t.lock.unlock())
	held = time.Since(start)
	if t.limits.Held != nil {
		t.limits.Held(held)
	}
	return end, held, err
}

// turn ends with done, after limit, or when the log has more than most bytes, but not before
// shortTurn or done.
//
// Nothing tells a program that a file grew, except inotify, and a machine has few of those. So
// this looks again and again, but only while a slow sync runs or after one.
func (t *emptying) turn(ctx context.Context, most int64, limit time.Duration, done <-chan struct{}) {
	ends, look := time.NewTimer(limit), time.NewTicker(shortTurn)
	defer ends.Stop()
	defer look.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-done:
			return
		case <-ends.C:
			return
		case <-look.C:
			if size, err := t.s.files.logSize(); err != nil || size > most {
				return
			}
		}
	}
}

// emptyEnd says how the time with the write lock ended.
type emptyEnd int

const (
	logEmptied emptyEnd = iota
	tooMuchLeft
	readerStayed
	diskTooSlow
)

// locked needs the write lock. Each slow step is a part of the work, so the timer ends the wait
// for all of them.
func (t *emptying) locked(ctx context.Context, size int64) (emptyEnd, error) {
	wait, began := t.limits.wait(size), time.Now()
	timer := time.NewTimer(t.limits.MostSync)
	defer timer.Stop()
	if size <= t.limits.Large && !t.nothingSince() {
		// The last work is a forecast for the next one, which has only what the programs wrote
		// meanwhile.
		pages := t.s.files.pending()
		if !t.work.over() || t.work.took > wait || pages > mostUnderLock && pages != pendingUnsure {
			return tooMuchLeft, nil
		}
	}
	for until := time.Now().Add(wait); ; t.start(ctx, until) {
		select {
		case <-t.work.done:
		case <-ctx.Done():
			return 0, ctx.Err()
		case <-timer.C:
			return diskTooSlow, nil
		}
		if err := t.work.err; err != nil {
			return 0, err
		}
		if t.nothingSince() {
			break
		}
		if t.work.locked && t.work.left > 0 {
			return readerStayed, nil
		}
	}
	// New readers need only the database. One that began under the lock, before the last page
	// was there, uses the log, so it gets as much time as the old ones had.
	if err := waitForLocks(t.lock.c, max(t.limits.Wait, min(wait, t.limits.MostSync-time.Since(began)))); err != nil {
		return 0, err
	}
	_, _, err := t.lock.c.WALCheckpoint("main", sqlite3.CHECKPOINT_TRUNCATE)
	if errors.Is(err, sqlite3.BUSY) {
		return readerStayed, nil
	}
	return logEmptied, err
}
