package store

import (
	"crypto/rand"
	"encoding/binary"
	"errors"
	"fmt"
	"os"
	"strings"

	"github.com/ncruces/go-sqlite3"
)

// BootID is the ID that the kernel makes at each boot.
func BootID() (string, error) {
	id, err := os.ReadFile("/proc/sys/kernel/random/boot_id")
	return strings.TrimSpace(string(id)), err
}

// NewSite makes the random positive number that names a copy during one
// boot.
func NewSite() int64 {
	for {
		var b [8]byte
		rand.Read(b[:]) // It never returns an error.
		if site := int64(binary.BigEndian.Uint64(b[:]) >> 1); site != 0 {
			return site
		}
	}
}

// checkFormat reads what the file is before anything changes it.
func checkFormat(c *conn) error {
	var tables, ours int
	err := each(c.c, func(row *sqlite3.Stmt) error {
		tables, ours = row.ColumnInt(0), row.ColumnInt(1)
		return nil
	}, `SELECT count(*), count(*) FILTER (WHERE name = 'liken_copy') FROM sqlite_schema WHERE type = 'table'`)
	if err != nil {
		return err
	}
	if tables == 0 {
		return nil
	}
	if ours == 0 {
		return fmt.Errorf("%w: it has %d tables and no liken_copy, so sqlite-operator did not make it: move it out of the directory", ErrFormat, tables)
	}
	found := int64(-1)
	err = each(c.c, func(row *sqlite3.Stmt) error {
		found = row.ColumnInt64(0)
		return nil
	}, `SELECT format FROM liken_copy`)
	if err != nil {
		return err
	}
	if found != format {
		return fmt.Errorf("%w: it has the format %d and this version writes %d: run the version of sqlite-operator that made it", ErrFormat, found, format)
	}
	return checkState(c)
}

// checkState finds a file from before the first release. Those builds used the
// number of the first format with other columns.
func checkState(c *conn) error {
	columns, last := 0, false
	if err := each(c.c, func(row *sqlite3.Stmt) error {
		columns++
		last = last || row.ColumnText(0) == "whole"
		return nil
	}, `SELECT name FROM pragma_table_info('liken_state')`); err != nil {
		return err
	}
	const refill = "move it out of the directory, and the copy fills again from the other nodes"
	switch {
	case columns == 0:
		return fmt.Errorf("%w: it has no table liken_state, which only a program can have dropped: %s", ErrFormat, refill)
	case !last:
		return fmt.Errorf("%w: a development build from before the first release made it: %s", ErrFormat, refill)
	}
	return nil
}

func hasCopy(c *conn) (has bool, err error) {
	return has, each(c.c, func(*sqlite3.Stmt) error {
		has = true
		return nil
	}, `SELECT 1 FROM sqlite_schema WHERE name = 'liken_copy'`)
}

// isFresh reports whether the file could be older than the last version
// that this copy sent: after a boot, because a disk can lose writes, in a
// file with another inode, because it is a restored one, and when the
// counter is lower than the one that the agent recorded, because somebody
// restored the contents into the same file. A site that is not positive is
// damaged, and no edit can have it.
func isFresh(c *conn, boot string, inode, recorded int64) (fresh bool, first firstOpen, err error) {
	if boot == "" {
		return false, first, errors.New("the boot ID is empty, so a file that went back in time cannot be found: read it with BootID")
	}
	has, err := hasCopy(c)
	if err != nil || !has {
		return true, firstOpen{known: true, recorded: recorded, restarted: true}, err
	}
	fresh = true
	err = each(c.c, func(row *sqlite3.Stmt) error {
		first = firstOpen{known: true, found: row.ColumnInt64(2), sealed: row.ColumnInt64(4), recorded: recorded, restarted: row.ColumnText(0) != boot}
		fresh = first.restarted || row.ColumnInt64(1) != inode || first.found < recorded || row.ColumnInt64(3) <= 0
		return nil
	}, `SELECT boot, inode, seq, site, sealed_through FROM liken_copy, liken_state`)
	return fresh, first, err
}

// installSite also ends State.Whole when the file is an older one. In a later
// commit, a crash before it would leave an older file that says it is whole, and
// after a few edits of programs, its counter would no longer show that.
func installSite(tx *tx, boot string, inode, recorded int64) error {
	state, err := tx.State()
	if err != nil {
		return err
	}
	if state.Site != 0 {
		// SetState keeps the site. When a fault changed it while no agent ran,
		// programs wrote with it, and those edits are local too.
		if err := tx.SetState(state); err != nil {
			return err
		}
	}
	same := false
	if err := each(tx.conn.c, func(row *sqlite3.Stmt) error { same = row.ColumnInt64(0) == inode; return nil }, `SELECT inode FROM liken_copy`); err != nil {
		return err
	}
	state.Site, state.Whole = NewSite(), state.Whole && same && state.Seq >= recorded
	if err := tx.SetState(state); err != nil {
		return err
	}
	return do(tx.conn.c, `UPDATE liken_copy SET boot = ?, inode = ?`, boot, inode)
}
