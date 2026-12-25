package main

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"io"
	"net"
	"os"
	"path/filepath"
	"slices"
	"time"
)

// bench measures the replicated copy in /data against an ordinary SQLite
// database in another directory, which has to be on the same file system.
// Each line has the name, the number of samples, and the median, the 99th
// percentile, and the maximum in milliseconds.
func bench(out io.Writer, plainDir string, samples int) error {
	ctx := context.Background()
	plain, err := openPlain(plainDir)
	if err != nil {
		return err
	}
	defer plain.Close()
	copied, err := openDatabase(true)
	if err != nil {
		return err
	}
	defer copied.Close()

	if err = report(out, "sync of 4 KiB", samples, syncs(plainDir)); err != nil {
		return err
	}
	prefix := fmt.Sprintf("bench-%x", makeID())
	// The plain database runs before and after the copy, so that a change of
	// the disk during the run shows.
	for _, c := range []struct {
		name, prefix string
		db           *sql.DB
	}{
		{"plain, first", prefix + "-1", plain},
		{"copy", prefix + "-2", copied},
		{"plain, second", prefix + "-3", plain},
	} {
		if err = report(out, c.name+": insert", samples, insert(ctx, c.db, c.prefix)); err != nil {
			return err
		}
		if err = report(out, c.name+": update", samples, update(ctx, c.db, c.prefix)); err != nil {
			return err
		}
		if err = report(out, c.name+": point read", samples*10, read(ctx, c.db, c.prefix, samples)); err != nil {
			return err
		}
	}
	conn, err := net.Dial("unix", socket)
	if err != nil {
		return err
	}
	defer conn.Close()
	return report(out, "commit to durable", samples, durable(ctx, copied, conn, prefix+"-4"))
}

// openPlain makes a new SQLite database with the table of the lab, and without
// triggers and an agent.
func openPlain(dir string) (*sql.DB, error) {
	path := filepath.Join(dir, "plain.sqlite")
	for _, name := range []string{path, path + "-wal", path + "-shm"} {
		if err := os.Remove(name); err != nil && !errors.Is(err, os.ErrNotExist) {
			return nil, err
		}
	}
	db, err := sql.Open("sqlite", "file:"+path+"?_pragma=journal_mode(WAL)&_pragma=synchronous(FULL)&_txlock=immediate")
	if err != nil {
		return nil, err
	}
	db.SetMaxOpenConns(1)
	if _, err = db.Exec("CREATE TABLE edits (id TEXT NOT NULL PRIMARY KEY, value TEXT NOT NULL)"); err != nil {
		return nil, errors.Join(err, db.Close())
	}
	return db, nil
}

type measurement func(i int) (time.Duration, error)

func report(out io.Writer, name string, samples int, one measurement) error {
	took := make([]time.Duration, samples)
	for i := range took {
		var err error
		if took[i], err = one(i); err != nil {
			return fmt.Errorf("%s: %w", name, err)
		}
	}
	return summarize(out, name, took)
}

func summarize(out io.Writer, name string, took []time.Duration) error {
	if len(took) == 0 {
		_, err := fmt.Fprintf(out, "%s\t0\n", name)
		return err
	}
	slices.Sort(took)
	at := func(q float64) float64 { return took[int(q*float64(len(took)-1))].Seconds() * 1000 }
	_, err := fmt.Fprintf(out, "%s\t%d\t%.3f\t%.3f\t%.3f\n", name, len(took), at(0.5), at(0.99), at(1))
	return err
}

func syncs(dir string) measurement {
	block := make([]byte, 4096)
	return func(int) (time.Duration, error) {
		f, err := os.OpenFile(filepath.Join(dir, "sync"), os.O_CREATE|os.O_WRONLY|os.O_APPEND, 0600)
		if err != nil {
			return 0, err
		}
		defer f.Close()
		start := time.Now()
		if _, err = f.Write(block); err != nil {
			return 0, err
		}
		err = f.Sync()
		return time.Since(start), err
	}
}

func statement(ctx context.Context, db *sql.DB, query string, args ...any) (time.Duration, error) {
	start := time.Now()
	_, err := db.ExecContext(ctx, query, args...)
	return time.Since(start), err
}

func insert(ctx context.Context, db *sql.DB, prefix string) measurement {
	return func(i int) (time.Duration, error) {
		return statement(ctx, db, "INSERT INTO edits(id,value) VALUES(?,?)", fmt.Sprintf("%s-%d", prefix, i), "first value of the row")
	}
}

func update(ctx context.Context, db *sql.DB, prefix string) measurement {
	return func(i int) (time.Duration, error) {
		return statement(ctx, db, "UPDATE edits SET value=? WHERE id=?", "second value of the row", fmt.Sprintf("%s-%d", prefix, i))
	}
}

func read(ctx context.Context, db *sql.DB, prefix string, rows int) measurement {
	return func(i int) (time.Duration, error) {
		var value string
		start := time.Now()
		err := db.QueryRowContext(ctx, "SELECT value FROM edits WHERE id=?", fmt.Sprintf("%s-%d", prefix, i*7919%rows)).Scan(&value)
		return time.Since(start), err
	}
}

// durable measures from the return of the commit to the answer of the agent,
// with a pause between the edits, as a program has that a person uses.
func durable(ctx context.Context, db *sql.DB, conn net.Conn, prefix string) measurement {
	return func(i int) (time.Duration, error) {
		time.Sleep(50 * time.Millisecond)
		e, err := edit(ctx, db, fmt.Sprintf("%s-%d", prefix, i), "a value", func(entry) error { return nil })
		if err != nil {
			return 0, err
		}
		start := time.Now()
		_, err = waitReply(conn, e, 8*time.Second)
		return time.Since(start), err
	}
}
