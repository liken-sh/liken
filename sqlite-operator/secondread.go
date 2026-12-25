package main

import (
	"context"
	"errors"
	"fmt"
	"os"
	"time"

	"github.com/ncruces/go-sqlite3"

	"github.com/liken-sh/liken/sqlite-operator/store"
)

// A refill is the most expensive thing that the agent does: the programs see an
// empty copy, and every row comes over the network again. One report of damage is
// no proof. The disk can give a wrong page once, and a program can break the
// shared memory of the log. So a second read on a new connection has to find
// damage too. It reads the whole file, or the table whose check found the damage.
//
// The report is on the disk before anything else, and stays until the second read
// denies it or the file was emptied.

// found remembers a report of damage for the next open. The first one of a repair
// stays, because the later ones are about the same file.
func (d *database) found(cause error, table string) {
	if d.Finding == (finding{}) {
		d.Finding = finding{Text: firstLetters(cause.Error(), 500), Table: table}
		d.saveUpkeep()
	}
}

// forget ends a finding.
func (d *database) forget() {
	if d.Finding != (finding{}) {
		d.Finding = finding{}
		d.saveUpkeep()
	}
}

// doubtFor is how long the agent remembers that a second read found nothing.
// When SQLite reports damage again in that time, the agent believes it, because
// a check of the file can miss some damage.
const doubtFor = time.Hour

// checkMemory limits what one check can use. SQLite needs a bit for each page
// of the file, and the largest rows that programs write are a few MiB.
const checkMemory = 64 << 20

// sure reports whether the file is damaged. An error says that nobody knows,
// because ctx ended or the second read failed for another reason than damage.
func (d *database) sure(ctx context.Context) (bool, error) {
	if !d.doubted.IsZero() && time.Since(d.doubted) < doubtFor {
		return true, nil
	}
	check := `PRAGMA integrity_check(1)`
	if d.Finding.Table != "" && !d.Finding.Emptying {
		check = `PRAGMA integrity_check(` + sqlite3.Quote(d.Finding.Table) + `)`
	}
	second := checkFile(sqlite3.WithMaxMemory(ctx, checkMemory), d.dir(), check)
	if err := ctx.Err(); err != nil {
		return false, err
	}
	// Without its log, a file cannot be read alone, and the store said that it is
	// no database.
	if errors.Is(second, store.ErrDamaged) || errors.Is(second, os.ErrNotExist) {
		return true, nil
	}
	cause := d.Finding.err()
	if errors.Is(second, sqlite3.IOERR) {
		// A disk that never gives a block would keep the copy closed without end.
		// The repair keeps the rest.
		if d.keeping.over(d.agent.cfg.Pace.KeepDamaged) {
			return true, nil
		}
		d.keeping.begin()
	}
	if second != nil {
		return false, fmt.Errorf("reading the file again after a report of damage (%w): %w", cause, second)
	}
	if d.Finding.Emptying {
		return false, nil // The file is the new one, and the repair ended after that.
	}
	d.doubted = time.Now()
	d.warn("DamageNotConfirmed", "The file looked damaged, and a second read found nothing wrong. The copy keeps the file. When the agent finds damage again within an hour, it repairs the file. Check the disk of the node: "+cause.Error())
	return false, nil
}

// checkFile runs a check of SQLite on a connection of its own.
func checkFile(ctx context.Context, dir, check string) error {
	return readAlone(ctx, dir, func(c *sqlite3.Conn) error { return findings(c, check) })
}

// findings runs a check and returns the first thing that it found. One is
// enough for the decision, and the rest of a file that is badly damaged can take
// a check hours.
func findings(c *sqlite3.Conn, check string) (found error) {
	err := texts(c, check, func(text string) bool {
		found = store.Finding(text)
		return found == nil
	})
	return errors.Join(found, err)
}

// lockWait is how long a read waits for a connection that changes the file as a whole.
// Without it, SQLite gives an error at once.
const lockWait = 5 * time.Second

// readAlone runs f on a connection of its own, which refuses to write. ctx has the
// limit of its memory. A lock that stays is store.ErrBusy, because it says nothing about
// the file or the disk.
func readAlone(ctx context.Context, dir string, f func(*sqlite3.Conn) error) (err error) {
	defer func() {
		if errors.Is(err, sqlite3.BUSY) {
			err = errors.Join(store.ErrBusy, err)
		}
	}()
	var c *sqlite3.Conn
	if err := withMemory(func() (err error) {
		c, err = store.OpenToRead(ctx, dir)
		return err
	}); err != nil {
		return fmt.Errorf("opening the file to check it: %w", damagedFile(err))
	}
	err = withMemory(func() error {
		if err := c.BusyTimeout(lockWait); err != nil {
			return err
		}
		// The small cache leaves the memory to the programs.
		if err := c.Exec(`PRAGMA cache_size = -2000`); err != nil {
			return err
		}
		return f(c)
	})
	return errors.Join(damagedFile(err), closeAlone(c))
}

// closeAlone also ends the statements that f left when the memory ran out. An
// open one would keep its lock, and the log could never become shorter.
func closeAlone(c *sqlite3.Conn) error {
	for stmt := range c.Stmts() {
		withMemory(stmt.Close) // It repeats the error of the statement.
	}
	return withMemory(c.Close)
}

// withMemory gives store.ErrMemory when SQLite gets no memory. The driver panics
// then, with a value that it does not export.
func withMemory(f func() error) (err error) {
	defer func() {
		if p := recover(); p != nil {
			if text, ok := p.(error); !ok || text.Error() != "sqlite3: out of memory" {
				panic(p)
			}
			err = store.ErrMemory
		}
	}()
	return f()
}

// texts gives the first column of each row to the function, until that returns
// false.
func texts(c *sqlite3.Conn, sql string, row func(string) bool) error {
	stmt, _, err := c.Prepare(sql)
	if err != nil {
		return err
	}
	for stmt.Step() && row(stmt.ColumnText(0)) {
	}
	return errors.Join(stmt.Err(), stmt.Close())
}

func damagedFile(err error) error {
	if errors.Is(err, store.ErrDamaged) {
		return err
	}
	if errors.Is(err, sqlite3.CORRUPT) || errors.Is(err, sqlite3.NOTADB) {
		return fmt.Errorf("%w: %w", store.ErrDamaged, err)
	}
	return err
}
