package main

import (
	"context"
	"errors"
	"maps"
	"math"
	"sync/atomic"
	"time"

	"github.com/ncruces/go-sqlite3"

	"github.com/liken-sh/liken/sqlite-operator/store"
)

// The scrub reads the rows and their checksums. It does not see an index
// that lacks a row, and a program that uses the index would miss that row.
// So the agent checks each table with its indexes about once a day. The
// check reads on a connection of its own, while the copy goes on. Only one
// runs on a node at a time.

// The results of a check, for the metric.
const (
	checkPassed  = "Passed"
	checkDamaged = "Damaged"
	checkLog     = "LogTooLarge"
	checkClosed  = "CopyClosed"
	checkFailed  = "Failed"
)

// defaultCheckLog is 32 MiB. A check of a million rows takes some seconds,
// and SQLite keeps every page that a program writes meanwhile in the log.
const defaultCheckLog = 8192

var (
	errLogTooLarge = errors.New("the log grew too much while the check read")
	errCopyClosed  = errors.New("the copy closed")
)

type indexCheck struct {
	stop    context.CancelCauseFunc
	reading atomic.Bool
	done    chan indexResult
}

type indexResult struct {
	table  string // empty when the check did not begin
	tables int
	times  int // how many checks of the table began since one reached its end
	err    error
}

// nextCheck gives the time of the next check. A new copy has an hour to fill
// before the first one. The time is on disk, so it does not begin again with
// each start of the agent. A time that is more than a day ahead comes from a
// clock that was wrong.
func (l *live) nextCheck(now time.Time) {
	period := l.d.agent.cfg.Pace.CheckIndexes
	if l.d.CheckAt.IsZero() || l.d.CheckAt.After(now.Add(period)) {
		l.d.checksAt(now.Add(period / 24))
	}
	l.checkAt = l.d.CheckAt
}

// checksAt sets the time of the next check.
func (d *database) checksAt(at time.Time) {
	d.CheckAt = at.UTC()
	d.saveUpkeep()
}

func (l *live) startCheck(now time.Time) {
	a := l.d.agent
	if a.space.full() {
		// The log has no room to grow.
		l.d.checksAt(now.Add(a.cfg.Pace.CheckIndexes / 24))
		l.checkAt = l.d.CheckAt
		return
	}
	l.checkAt = time.Time{}
	ctx, stop := context.WithCancelCause(l.d.ctx)
	c := &indexCheck{stop: stop, done: make(chan indexResult, 1)}
	l.check, l.gate.checking = c, true
	last := maps.Clone(l.d.Checked)
	go func() {
		defer stop(nil)
		select {
		case a.checking <- struct{}{}:
			defer func() { <-a.checking }()
		case <-ctx.Done():
			c.done <- indexResult{err: context.Cause(ctx)}
			return
		}
		times := 0
		r := checkOldest(sqlite3.WithMaxMemory(ctx, checkMemory), l.d.dir(), last, func(table string) (err error) {
			if times, err = a.state.beginCheck(l.d.uid, table); err != nil {
				return err
			}
			c.reading.Store(true)
			a.cfg.checking(ctx)
			return nil
		})
		r.times = times
		if r.err != nil && ctx.Err() != nil && !errors.Is(r.err, store.ErrDamaged) {
			r.err = context.Cause(ctx)
		}
		c.done <- r
	}()
}

// watchCheck runs in each turn, and a commit of a program causes one.
func (l *live) watchCheck() error {
	if l.check == nil {
		return nil
	}
	select {
	case r := <-l.check.done:
		return l.checked(r)
	default:
	}
	if !l.check.reading.Load() {
		return nil
	}
	// This number is over every limit, so nothing moves out of the log. The
	// store answers with math.MaxInt32 when it cannot tell the size.
	log, err := l.gate.Checkpoint(math.MaxInt)
	if err == nil && log.Pages > l.d.agent.cfg.CheckLog && log.Pages != math.MaxInt32 {
		l.check.stop(errLogTooLarge)
	}
	return err
}

func (l *live) checkDone() <-chan indexResult {
	if l.check == nil {
		return nil
	}
	return l.check.done
}

// checked takes the result. Damage ends the loop of the copy, as it does
// when a read finds it, and the next open repairs the file.
func (l *live) checked(r indexResult) error {
	if l.record(r) == checkDamaged {
		return r.err
	}
	// The check held up the log. Without this, a long log would stop the next
	// check at once.
	l.gate.checkpointAt = 1
	return l.gate.checkpoint()
}

// record counts the result and sets the time of the next check.
func (l *live) record(r indexResult) (result string) {
	l.check, l.gate.checking = nil, false
	result = checkPassed
	switch {
	case r.err == nil:
	case errors.Is(r.err, store.ErrDamaged):
		result = checkDamaged
	case errors.Is(r.err, errLogTooLarge):
		result = checkLog
	case errors.Is(r.err, errCopyClosed), l.d.ctx.Err() != nil:
		result = checkClosed
	default:
		result = checkFailed
	}
	l.d.agent.metrics.checked(l.d, result)
	l.d.noteDiskError(r.err)
	if result == checkDamaged {
		// Before the check counts as done, because the next one of this table is a
		// day away.
		l.d.found(r.err, r.table)
	}
	if r.err != nil && result != checkClosed {
		l.d.log.Warn("A check of the indexes did not pass", "result", result, "table", r.table, "error", r.err)
	}
	if result != checkFailed {
		l.d.agent.state.endCheck(l.d.uid)
	}
	now, period := time.Now(), l.d.agent.cfg.Pace.CheckIndexes
	switch {
	case result == checkClosed:
		// It stays due, for the next time that the copy opens.
	case result == checkFailed && r.table != "" && r.times < mostCutChecks:
		l.d.checksAt(now.Add(l.d.agent.cfg.Pace.CheckAgain))
	case r.table == "":
		l.d.checksAt(now.Add(period / 24))
	default:
		if result == checkFailed {
			l.d.agent.state.endCheck(l.d.uid)
			l.d.notChecked(r.table, r.err)
		}
		for table, at := range l.d.Checked {
			if at.After(now) {
				delete(l.d.Checked, table) // The clock was wrong then.
			}
		}
		l.d.Checked[r.table] = now.UTC()
		l.d.checksAt(now.Add(period / time.Duration(r.tables)))
	}
	l.checkAt = l.d.CheckAt
	return result
}

// endCheck waits for the check, because its connection has the files open.
func (l *live) endCheck() {
	if l.check == nil {
		return
	}
	l.check.stop(errCopyClosed)
	l.record(<-l.check.done) // The next open repairs what it found.
}

// checkOldest checks the table whose last check is the longest ago. ready
// runs when the read transaction has begun, and an error of it ends the check.
func checkOldest(ctx context.Context, dir string, last map[string]time.Time, ready func(table string) error) (r indexResult) {
	r.err = readAlone(ctx, dir, func(c *sqlite3.Conn) error {
		if err := c.Exec(`BEGIN`); err != nil {
			return err
		}
		if err := texts(c, `SELECT name FROM sqlite_schema WHERE type = 'table' AND name NOT LIKE 'sqlite\_%' ESCAPE '\' ORDER BY name`, func(table string) bool {
			if r.tables++; r.table == "" || last[table].Before(last[r.table]) {
				r.table = table
			}
			return true
		}); err != nil {
			return err
		}
		if r.table == "" {
			return nil
		}
		if err := ready(r.table); err != nil {
			return err
		}
		return findings(c, `PRAGMA integrity_check(`+sqlite3.Quote(r.table)+`)`)
	})
	if errors.Is(r.err, store.ErrMemory) {
		// A damaged index can make SQLite ask for too much. A check without the
		// indexes needs less, and it finds a page that is broken.
		if found := checkFile(ctx, dir, "PRAGMA quick_check(1)"); errors.Is(found, store.ErrDamaged) {
			r.err = found
		}
	}
	return r
}
