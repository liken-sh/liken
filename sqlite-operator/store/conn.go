package store

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"time"

	"github.com/ncruces/go-sqlite3"
)

// conn is a connection of the agent, with its prepared statements. Only one
// goroutine can use it at a time.
type conn struct {
	c      *sqlite3.Conn // nil during a rest
	open   func() (*sqlite3.Conn, error)
	stmts  map[string]*sqlite3.Stmt
	failed error // SQLite ran out of memory, and c is closed
	again  *again
	waits  lockWaits
}

// connect opens the file, and opens it again after each rest. more is a script
// for this connection.
func connect(ctx context.Context, f files, busy time.Duration, more string) (*conn, error) {
	made := &conn{again: &again{since: time.Now()}, stmts: map[string]*sqlite3.Stmt{}, open: func() (*sqlite3.Conn, error) {
		c, err := sqlite3.OpenFlags(f.name(), sqlite3.OPEN_READWRITE|sqlite3.OPEN_URI)
		if err != nil {
			return nil, fmt.Errorf("connecting to %s: %w", f.path(), errors.Join(err, f.inPlace()))
		}
		done := false
		defer func() {
			if !done { // also when the driver panics
				(&conn{c: c}).end()
			}
		}()
		if err := errors.Join(configure(ctx, c, f, busy), script(c, more), f.inPlace()); err != nil {
			return nil, fmt.Errorf("setting up the connection to %s: %w", f.path(), err)
		}
		done = true
		return c, nil
	}}
	return made, made.guard(func() error { return nil })
}

// keepFiles is for a connection that did not read the file yet. When the last
// connection closes, SQLite moves the log into the database and deletes it. A log with
// a damaged frame then loses the edits after that frame. What SQLite reads before the
// frame can be older than the database, and would replace newer pages. An error or a
// panic can close a connection at any time, so nothing comes before this. The first
// setting also keeps the log today, but only the second one promises it.
func keepFiles(c *sqlite3.Conn) error {
	_, checkpoint := c.Config(sqlite3.DBCONFIG_NO_CKPT_ON_CLOSE, true)
	_, log := c.FileControl("main", sqlite3.FCNTL_PERSIST_WAL, true)
	return errors.Join(checkpoint, log)
}

func configure(ctx context.Context, c *sqlite3.Conn, f files, busy time.Duration) error {
	if err := keepFiles(c); err != nil {
		return err
	}
	interruptWith(ctx, c, func() int64 { return f.blocks() * mostEntries })
	for _, set := range []struct {
		option sqlite3.DBConfig
		on     bool
	}{
		// A merged row already has its version, and it was valid where
		// somebody wrote it.
		{sqlite3.DBCONFIG_ENABLE_TRIGGER, false},
		{sqlite3.DBCONFIG_ENABLE_FKEY, false},
		// Programs can write the file, so what it defines is not trusted.
		{sqlite3.DBCONFIG_TRUSTED_SCHEMA, false},
		{sqlite3.DBCONFIG_DEFENSIVE, true},
	} {
		if _, err := c.Config(set.option, set.on); err != nil {
			return err
		}
	}
	if err := waitForLocks(c, min(busy, busyTimeout)); err != nil {
		return err
	}
	// NORMAL does not sync a commit. The agent syncs before it sends.
	return script(c, `PRAGMA ignore_check_constraints = ON;
		PRAGMA cell_size_check = ON;
		PRAGMA synchronous = NORMAL;
		PRAGMA wal_autocheckpoint = 0`)
}

// each runs a statement that stays prepared. row must not run the same
// statement again.
func (c *conn) each(row func(*sqlite3.Stmt) error, sql string, args ...any) error {
	stmt, err := c.prepare(sql)
	if err != nil {
		return err
	}
	return run(stmt, row, args...)
}

func (c *conn) exec(sql string, args ...any) error { return c.each(nil, sql, args...) }

func (c *conn) prepare(sql string) (*sqlite3.Stmt, error) {
	if stmt := c.stmts[sql]; stmt != nil {
		return stmt, nil
	}
	stmt, err := prepare(c.c, sql, sqlite3.PREPARE_PERSISTENT)
	if err != nil {
		return nil, fmt.Errorf("preparing %q: %w", shorten(sql), err)
	}
	c.stmts[sql] = stmt
	return stmt, nil
}

// forget closes the statements, whose text depends on the schema.
func (c *conn) forget() {
	for sql, stmt := range c.stmts {
		stmt.Close()
		delete(c.stmts, sql)
	}
}

// rollback ends a transaction. SQLite ended it already after some errors,
// such as a full disk.
func (c *conn) rollback() error {
	if c.c.GetAutocommit() {
		return nil
	}
	// The end of the context must not stop a rollback.
	defer c.c.SetInterrupt(c.c.SetInterrupt(context.Background()))
	return c.c.Exec(`ROLLBACK`)
}

func (c *conn) close() error {
	if c == nil || c.failed != nil {
		return nil
	}
	c.failed = errClosed
	if c.c == nil {
		return nil // during a rest
	}
	return c.end()
}

var errClosed = errors.New("the copy is closed")

// rest closes the connection until the next guard. SQLite gives no memory back
// before that.
func (c *conn) rest() error {
	if c.failed != nil || c.c == nil {
		return nil
	}
	err := c.end()
	c.c = nil
	return err
}

// end closes the connection with every statement of it, because SQLite keeps the
// connection, and its locks, while one is left.
func (c *conn) end() (err error) {
	defer func() {
		if ranOut(recover()) {
			err = fmt.Errorf("closing the connection: %w", ErrMemory)
		}
	}()
	for _, stmt := range slices.Collect(c.c.Stmts()) {
		finalize(stmt)
	}
	clear(c.stmts)
	return c.c.Close()
}

// finalize ends a statement whose last step ran out of memory too. SQLite ends
// it, and then repeats that error.
func finalize(stmt *sqlite3.Stmt) {
	defer func() { ranOut(recover()) }()
	stmt.Close()
}
