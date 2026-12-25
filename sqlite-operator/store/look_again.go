package store

import (
	"errors"
	"fmt"
	"time"

	"github.com/ncruces/go-sqlite3"

	"github.com/liken-sh/liken/sqlite-operator/replica"
)

// A damaged index can hide a row, or give another one for its key. The row itself
// is whole then, and a repair of the row would replace good contents. So before a
// row counts as damaged, deleted without its trigger, or without a version, the
// store reads it a second time without that index. When the two differ, the file is
// damaged and not the row.
//
// A row that programs and the index of the counter agree about costs nothing. The
// second read goes through the whole table when its key has an index of its own.

// isUnlike is whether the table has the row and the version says it is deleted, or
// the other way round. The row comes from readRow or changes.
func (t *table) isUnlike(row *sqlite3.Stmt, c replica.Change) bool {
	return row.ColumnBool(row.ColumnCount()-1) != c.Version.Dead
}

func (tx *tx) lookAgain(t *table, first replica.Change) error {
	return tx.conn.again.within(func() error {
		found, same := 0, false
		if err := tx.eachValues(func(row *sqlite3.Stmt) error {
			second := t.change(row)
			found++
			same = second.Seq == first.Seq && second.Sum == first.Sum && second.Row.Sum() == first.Row.Sum()
			return nil
		}, t.readAgain, first.Key.Values); err != nil {
			return err
		}
		if found != 1 || !same {
			return fmt.Errorf("%w: an index gives another row of table %q than the table has", ErrDamaged, t.Name)
		}
		return nil
	})
}

// lookAtStray is for a row that has no version. An index of the versions can hide
// one, and an index of the table can have a key that no row has.
func (tx *tx) lookAtStray(t *table, key replica.Key) error {
	return tx.conn.again.within(func() error {
		versions, rows := 0, 0
		if err := errors.Join(
			tx.eachValues(func(*sqlite3.Stmt) error { versions++; return nil }, t.hasVersion, key.Values),
			tx.eachValues(func(*sqlite3.Stmt) error { rows++; return nil }, t.hasRow, key.Values),
		); err != nil {
			return err
		}
		if versions != 0 || rows != 1 {
			return fmt.Errorf("%w: an index of table %q has a row that the table does not have, or hides its version", ErrDamaged, t.Name)
		}
		return nil
	})
}

// again limits the time of the second reads, because a program can damage any
// number of rows. They take a second, and a tenth of the time since the store
// opened. After that, the rows count as they are.
type again struct {
	since time.Time
	spent time.Duration
}

func (a *again) within(read func() error) error {
	if a == nil || a.spent > time.Second+time.Since(a.since)/10 {
		return nil
	}
	began := time.Now()
	defer func() { a.spent += time.Since(began) }()
	return read()
}
