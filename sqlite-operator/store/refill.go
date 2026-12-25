package store

import (
	"context"
	"errors"
	"fmt"
	"math/rand/v2"
	"time"

	"github.com/ncruces/go-sqlite3"
)

// Refill replaces the contents of the file in dir with those of another
// copy, in one transaction. The file stays the same file, so a program that
// has it open reads the new contents next. A renamed file would leave that
// program on the old one, whose commits nobody else sees.
//
// from is a complete copy in another directory, filled from the peers. It
// gets a new site and the boot and the inode of the refilled file, so
// Refill uses it up: close it and delete it. No Store may be open on dir.
//
// aside is the result of SetAside or Examine. After SetAside, the commits of programs
// since then go to the kept copy first, in the transaction of the refill, so none is
// lost. After Examine, such a commit ends the refill with ErrChangedSince, and nothing
// changes. Refill closes aside, also after an error. Without aside, those commits are
// lost with the file.
func Refill(ctx context.Context, dir, boot string, from *Store, aside *Aside) (err error) {
	defer func() {
		if err != nil {
			err = fmt.Errorf("refilling the copy in %s: %w", dir, damage(err))
		}
	}()
	if aside == nil {
		if aside, err = hold(ctx, dir); err != nil {
			return err
		}
	}
	defer func() { err = errors.Join(err, aside.Close()) }()
	inode, err := aside.files.inode()
	if err != nil {
		return err
	}
	from.writing.Lock()
	defer from.writing.Unlock()
	if err := from.writer.guard(func() error {
		return from.inUpdate(func(tx *tx) error { return installSite(tx, boot, inode, 0) })
	}); err != nil {
		return err
	}
	to, err := connectToBroken(ctx, aside.files)
	if err != nil {
		return err
	}
	defer func() { err = errors.Join(err, to.close()) }()
	if err := to.guard(func() error { return to.refill(from.files.name(), aside) }); err != nil {
		return err
	}
	// The logs that an Open kept are in the copy of the files too, or nobody needs them.
	return errors.Join(aside.files.sync(), removeLater(dir))
}

func (b *brokenConn) refill(from string, aside *Aside) error {
	restore := func() error {
		b.beforeWrite, b.stopped = aside.follow, nil
		if err := b.lockToWrite(contextOf(b.c), defaultBusyLimit); err != nil {
			return err
		}
		if err := errors.Join(b.c.Restore("main", from), b.stopped); err != nil {
			return errors.Join(err, b.unlock())
		}
		return nil
	}
	err := restore()
	if errors.Is(err, sqlite3.CORRUPT) || errors.Is(err, sqlite3.NOTADB) || errors.Is(err, sqlite3.READONLY) {
		// SQLite cannot start a transaction on a file whose first page is broken,
		// unless it takes the file for an empty one.
		if err = b.withReset(restore); err == nil {
			// The number of the schema began again, and a program could know another
			// schema by the same number.
			err = b.c.Exec(fmt.Sprintf(`PRAGMA schema_version = %d`, 1<<20+rand.Int32N(1<<30)))
		}
	}
	if err != nil {
		return err
	}
	b.mends = false // From here on, a page that the disk does not give is an error.
	if err := errors.Join(b.c.Exec(`PRAGMA journal_mode = WAL`), quickCheck(b.conn), aside.unlock()); err != nil {
		return err
	}
	return b.emptyLog()
}

func (b *brokenConn) withReset(f func() error) error {
	if _, err := b.c.Config(sqlite3.DBCONFIG_RESET_DATABASE, true); err != nil {
		return err
	}
	err := f()
	_, off := b.c.Config(sqlite3.DBCONFIG_RESET_DATABASE, false)
	return errors.Join(err, off)
}

// emptyLog moves the new contents into the database, and cuts the log. An old frame
// of a damaged log would hide everything after it from whoever opens the file after
// a power cut. A bad block in the log would fail the commits that come to it.
//
// A program that reads can keep the log in use. It then stays, and the next
// checkpoints of the store do the work.
func (b *brokenConn) emptyLog() error {
	if err := b.c.BusyTimeout(logTimeout); err != nil {
		return err
	}
	_, _, err := b.c.WALCheckpoint("main", sqlite3.CHECKPOINT_TRUNCATE)
	if errors.Is(err, sqlite3.BUSY) {
		return nil
	}
	return err
}

// logTimeout is short, because a program that writes waits as long.
const logTimeout = 200 * time.Millisecond
