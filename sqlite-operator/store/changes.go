package store

import (
	"fmt"

	"github.com/ncruces/go-sqlite3"

	"github.com/liken-sh/liken/sqlite-operator/replica"
)

// A cursor reads a few rows first and doubles that up to pageRows. A caller
// that stops early then reads few rows of the tables that it takes none from.
const (
	firstRows = 4
	pageRows  = 256
	pageBytes = 1 << 20
)

// cursor reads the changes of one table in pages, so no statement is open
// while the caller works, and the caller can write.
type cursor struct {
	table *table
	after int64
	page  []replica.Change
	// unlike are the rows of the page for lookAgain.
	unlike []replica.Change
	done   bool
	rows   int64 // of the next page
}

// Changes merges the tables in the order of the counter. It ends at the
// counter of its start, so it does not visit what f writes.
func (tx *tx) Changes(after int64, f func(replica.Change) bool) error {
	state, err := tx.State()
	if err != nil {
		return err
	}
	var cursors []*cursor
	for _, t := range tx.tables {
		cursors = append(cursors, &cursor{table: t, after: after, rows: firstRows})
	}
	for {
		var next *cursor
		for _, c := range cursors {
			if err := c.fill(tx, state.Seq); err != nil {
				return fmt.Errorf("reading the changes of table %q: %w", c.table.Name, err)
			}
			if len(c.page) > 0 && (next == nil || c.page[0].Seq < next.page[0].Seq) {
				next = c
			}
		}
		if next == nil {
			return tx.checkEdits() // The caller now thinks that it has every edit.
		}
		change := next.page[0]
		next.page = next.page[1:]
		if !f(change) {
			return nil
		}
	}
}

func (c *cursor) fill(tx *tx, through int64) error {
	if len(c.page) > 0 || c.done {
		return nil
	}
	stmt, err := tx.conn.prepare(c.table.changes)
	if err != nil {
		return err
	}
	outer := begin(tx.conn.c)
	err = c.read(stmt, through)
	stmt.Reset() // It repeats the error of the last step.
	if err := end(tx.conn.c, outer, err); err != nil {
		return err
	}
	for _, change := range c.unlike {
		if err := tx.lookAgain(c.table, change); err != nil {
			return err
		}
	}
	c.unlike = nil
	return nil
}

func (c *cursor) read(stmt *sqlite3.Stmt, through int64) error {
	for i, n := range []int64{c.after, through, c.rows} {
		if err := stmt.BindInt64(i+1, n); err != nil {
			return err
		}
	}
	size := 0
	for size < pageBytes && stmt.Step() {
		if isGone(stmt, 1) {
			return fmt.Errorf("%w: the index of the counter of table %q has a row that the versions lack", ErrDamaged, c.table.Name)
		}
		change := c.table.change(stmt)
		if !change.Sealed && c.table.isUnlike(stmt, change) {
			c.unlike = append(c.unlike, change)
		}
		if change.Seq < c.after {
			return fmt.Errorf("%w: the index of the counter of table %q has %d after %d", ErrDamaged, c.table.Name, change.Seq, c.after)
		}
		c.page = append(c.page, change)
		c.after = change.Seq
		size += rowSize(change)
	}
	if err := stmt.Err(); err != nil {
		return err
	}
	c.done = int64(len(c.page)) < c.rows && size < pageBytes
	c.rows = min(2*c.rows, pageRows)
	return nil
}

func rowSize(c replica.Change) (size int) {
	for _, v := range c.Key.Values {
		size += len(v.Bytes)
	}
	for _, column := range c.Version.Columns {
		size += len(column.Value.Bytes)
	}
	return size
}

// isGone is whether an index names a row that its table does not have. at is the column with
// the time of the version, which is never null in a row.
func isGone(row *sqlite3.Stmt, at int) bool { return row.ColumnType(at) == sqlite3.NULL }
