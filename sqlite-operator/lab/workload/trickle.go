package main

import (
	"bufio"
	"context"
	"database/sql"
	"errors"
	"fmt"
	"io"
	"net"
	"os"
	"strconv"
	"strings"
	"sync"
	"time"
)

// The longest time for the lock of SQLite and for an answer. A measurement of
// an import has to show a bad time, and not end with an error of this program.
const patience = 5 * time.Minute

func dialAgent(ctx context.Context) (net.Conn, error) {
	return new(net.Dialer).DialContext(ctx, "unix", socket)
}

// openPatient waits for a large transaction of another program. Every program
// that shares a database with an import needs such a busy_timeout.
func openPatient() (*sql.DB, error) {
	db, err := openDatabase(true)
	if err == nil {
		_, err = db.Exec(fmt.Sprintf("PRAGMA busy_timeout=%d", patience.Milliseconds()))
	}
	return db, err
}

// The agent allows 256 connections for each copy, and others need some of them.
const maxWaits = 200

type times struct {
	phase              string
	committed, leftOut int

	lock, sinceLock, sinceCommit, sinceStart []time.Duration
}

func (g *times) report(out io.Writer) error {
	err := errors.Join(
		summarize(out, g.phase+"\twait for the lock", g.lock),
		summarize(out, g.phase+"\tlock to durable", g.sinceLock),
		summarize(out, g.phase+"\tcommit to durable", g.sinceCommit),
		summarize(out, g.phase+"\tstart to durable", g.sinceStart))
	if err == nil && g.leftOut > 0 {
		_, err = fmt.Fprintf(out, "%s\tedits left out because %d others waited\t%d\n", g.phase, maxWaits, g.leftOut)
	}
	if missing := g.committed - len(g.sinceStart); err == nil && missing != 0 {
		_, err = fmt.Fprintf(out, "%s\tedits without an answer\t%d\n", g.phase, missing)
	}
	return err
}

// The lines that trickle writes. A line stands for something that happened, so
// a measurement that ends early still has all its numbers until then.
const (
	phaseLine   = "phase\t%s\n"
	leftOutLine = "left out\t%s\n"
	commitLine  = "commit\t%s\n"
	durableLine = "durable\t%s\t%d\t%d\t%d\t%d\n" // nanoseconds
)

// reportTrickle summarizes the lines of trickle for each phase.
func reportTrickle(in io.Reader, out io.Writer) error {
	var (
		order  []*times
		groups = map[string]*times{}
	)
	sc := bufio.NewScanner(in)
	for sc.Scan() {
		f := strings.Split(sc.Text(), "\t")
		if len(f) < 2 {
			return fmt.Errorf("unknown line %q", sc.Text())
		}
		g := groups[f[1]]
		if f[0] == "phase" && g == nil {
			g = &times{phase: f[1]}
			groups[f[1]] = g
			order = append(order, g)
			continue
		}
		switch {
		case g == nil:
			return fmt.Errorf("a line before its phase: %q", sc.Text())
		case f[0] == "left out":
			g.leftOut++
		case f[0] == "commit":
			g.committed++
		case f[0] == "durable" && len(f) == 6:
			for i, all := range []*[]time.Duration{&g.lock, &g.sinceLock, &g.sinceCommit, &g.sinceStart} {
				n, err := strconv.ParseInt(f[2+i], 10, 64)
				if err != nil {
					return err
				}
				*all = append(*all, time.Duration(n))
			}
		default:
			return fmt.Errorf("unknown line %q", sc.Text())
		}
	}
	for _, g := range order {
		if err := g.report(out); err != nil {
			return err
		}
	}
	return sc.Err()
}

// trickle commits one row at each tick, and waits for exactly that edit. The
// next edit does not wait for the answer, because a slow answer would then
// hide itself: there would be fewer edits in the slow time. Each name from
// phases starts a new group of samples, and the end of phases ends the program.
// Each number is a line of its own as soon as it is there.
//
// Only one program can write to a copy at a time, so an import in one transaction
// shows in "wait for the lock". "lock to durable" is what the edit costs from
// there.
func trickle(ctx context.Context, out io.Writer, db *sql.DB, dial func(context.Context) (net.Conn, error), every time.Duration, phases <-chan string) error {
	ctx, cancel := context.WithCancelCause(ctx)
	defer cancel(nil)
	var (
		mu      sync.Mutex
		waits   sync.WaitGroup
		phase   string
		waiting int
		prefix  = fmt.Sprintf("trickle-%x", makeID())
	)
	say := func(format string, args ...any) {
		if _, err := fmt.Fprintf(out, format, args...); err != nil {
			cancel(err)
		}
	}
	ticks := time.NewTicker(every)
	defer ticks.Stop()
	for i := 0; ctx.Err() == nil; {
		select {
		case <-ctx.Done():
			continue
		case name, open := <-phases:
			if !open {
				waits.Wait()
				return context.Cause(ctx)
			}
			phase = name
			mu.Lock()
			say(phaseLine, phase)
			mu.Unlock()
			continue
		case <-ticks.C:
		}
		if phase == "" {
			continue
		}
		mu.Lock()
		full := waiting == maxWaits
		if full {
			say(leftOutLine, phase)
		} else {
			waiting++
		}
		mu.Unlock()
		if full {
			continue
		}
		c, err := dial(ctx)
		if err != nil {
			return err
		}
		start := time.Now()
		e, err := edit(ctx, db, fmt.Sprintf("%s-%d", prefix, i), "a value", func(entry) error { return nil })
		if err != nil {
			c.Close()
			return err
		}
		i++
		committed, phase := time.Now(), phase
		mu.Lock()
		say(commitLine, phase)
		mu.Unlock()
		waits.Go(func() {
			defer c.Close()
			if _, err := waitReply(c, e, patience); err != nil {
				cancel(fmt.Errorf("%s: edit %d: %w", phase, e.Row.N, err))
				return
			}
			mu.Lock()
			defer mu.Unlock()
			waiting--
			say(durableLine, phase, e.locked.Sub(start), time.Since(e.locked), time.Since(committed), time.Since(start))
		})
	}
	return context.Cause(ctx)
}

// importRows adds rows of 100 bytes, some in each transaction. After every wait
// rows, and at the end, it waits until they are durable before it goes on. The
// line has the rows, the transactions, the seconds to the last commit with the
// waits before it, and the seconds from there to the last answer.
func importRows(ctx context.Context, out io.Writer, db *sql.DB, dial func(context.Context) (net.Conn, error), rows, each, wait int) error {
	c, err := dial(ctx)
	if err != nil {
		return err
	}
	defer c.Close()
	var (
		prefix       = newImport()
		start        = time.Now()
		committed    time.Time
		transactions int
	)
	for first := 0; first < rows; first += wait {
		some, n, err := importRange(ctx, db, prefix, first, min(first+wait, rows), each)
		if err != nil {
			return err
		}
		committed = time.Now()
		transactions += n
		if _, err = waitReply(c, some, patience); err != nil {
			return err
		}
	}
	_, err = fmt.Fprintf(out, "%d\t%d\t%.3f\t%.3f\n", rows, transactions, committed.Sub(start).Seconds(), time.Since(committed).Seconds())
	return err
}

// importPlain adds the same rows to an ordinary SQLite database, which shows
// what the disk and SQLite need alone. Nothing is durable elsewhere, so the last
// column is empty.
func importPlain(ctx context.Context, out io.Writer, dir string, rows, each int) error {
	db, err := openPlain(dir)
	if err != nil {
		return err
	}
	defer db.Close()
	// importSome reads the counter of a copy.
	if _, err = db.ExecContext(ctx, "CREATE TABLE liken_state(site INTEGER, seq INTEGER); INSERT INTO liken_state VALUES(0,0)"); err != nil {
		return err
	}
	start := time.Now()
	_, transactions, err := importRange(ctx, db, newImport(), 0, rows, each)
	if err != nil {
		return err
	}
	_, err = fmt.Fprintf(out, "%d\t%d\t%.3f\t-\n", rows, transactions, time.Since(start).Seconds())
	return err
}

func newImport() string { return fmt.Sprintf("%s%x", importPrefix, makeID()) }

// importRange gives the edits to wait for. They start at the counter that the
// first transaction read when it had the lock, so an edit of another program
// before it does not count as one of them.
func importRange(ctx context.Context, db *sql.DB, prefix string, first, end, each int) (all entry, transactions int, err error) {
	for ; first < end; first += each {
		from, err := importSome(ctx, db, &all, prefix, first, min(first+each, end))
		if err != nil {
			return all, transactions, err
		}
		if transactions == 0 {
			all.From = from
		}
		transactions++
	}
	return all, transactions, nil
}

func importSome(ctx context.Context, db *sql.DB, e *entry, prefix string, first, end int) (from int64, err error) {
	tx, err := db.BeginTx(ctx, nil)
	if err != nil {
		return 0, err
	}
	defer tx.Rollback()
	if err = tx.QueryRowContext(ctx, "SELECT seq FROM liken_state").Scan(&from); err != nil {
		return 0, err
	}
	insert, err := tx.PrepareContext(ctx, "INSERT INTO edits(id,value) VALUES(?,?)")
	if err != nil {
		return 0, err
	}
	defer insert.Close()
	for i := first; i < end; i++ {
		if _, err = insert.ExecContext(ctx, importKey(prefix, i), importValue); err != nil {
			return 0, err
		}
	}
	if err = tx.QueryRowContext(ctx, "SELECT site,seq FROM liken_state").Scan(&e.Row.Site, &e.Row.N); err != nil {
		return 0, err
	}
	return from, tx.Commit()
}

func runTrickle(every time.Duration) error {
	db, err := openPatient()
	if err != nil {
		return err
	}
	defer db.Close()
	l, err := net.Listen("unix", tellSocket)
	if err != nil {
		return err
	}
	defer l.Close()
	return trickle(context.Background(), os.Stdout, db, dialAgent, every, told(l))
}

func runImport(rows, each, wait int, whenTold bool) error {
	db, err := openPatient()
	if err != nil {
		return err
	}
	defer db.Close()
	if whenTold {
		l, err := net.Listen("unix", tellSocket)
		if err != nil {
			return err
		}
		defer l.Close()
		if name := <-told(l); name == "" {
			return errors.New("told to end before the import")
		}
	}
	return importRows(context.Background(), os.Stdout, db, dialAgent, rows, each, wait)
}

// behindLock commits a row in one program, and another program then takes the
// lock of SQLite at once and holds its transaction open. The samples are the
// times from the commit of the first one to its durable answer.
func behindLock(ctx context.Context, out io.Writer, first, other *sql.DB, dial func(context.Context) (net.Conn, error), hold time.Duration, samples int) error {
	prefix := fmt.Sprintf("held-%x", makeID())
	return report(out, fmt.Sprintf("another program holds a transaction for %v\tcommit to durable", hold), samples, func(i int) (time.Duration, error) {
		c, err := dial(ctx)
		if err != nil {
			return 0, err
		}
		defer c.Close()
		e, err := edit(ctx, first, fmt.Sprintf("%s-%d", prefix, i), "a value", func(entry) error { return nil })
		if err != nil {
			return 0, err
		}
		committed := time.Now()
		held := make(chan error, 1)
		go func() { held <- holdTransaction(ctx, other, fmt.Sprintf("%s-other-%d", prefix, i), hold) }()
		_, err = waitReply(c, e, patience)
		took := time.Since(committed)
		return took, errors.Join(err, <-held)
	})
}

func holdTransaction(ctx context.Context, db *sql.DB, key string, hold time.Duration) error {
	tx, err := db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	if _, err = tx.ExecContext(ctx, "INSERT INTO edits(id,value) VALUES(?,?)", key, "a value"); err != nil {
		return err
	}
	time.Sleep(hold)
	return tx.Commit()
}

func runBehindLock(hold time.Duration, samples int) error {
	first, err := openPatient()
	if err != nil {
		return err
	}
	defer first.Close()
	other, err := openPatient()
	if err != nil {
		return err
	}
	defer other.Close()
	return behindLock(context.Background(), os.Stdout, first, other, dialAgent, hold, samples)
}
