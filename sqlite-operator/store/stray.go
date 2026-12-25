package store

import (
	"fmt"
	"maps"
	"slices"

	"github.com/ncruces/go-sqlite3"

	"github.com/liken-sh/liken/sqlite-operator/replica"
)

// Strays pages through the keys of every table in the order of the names. A
// trigger writes the version in the transaction of the row, so a snapshot
// never has a row of a program that is still without one.
func (tx *tx) Strays(after replica.Key, limit int, f func(replica.Row) bool) (last replica.Key, whole bool, err error) {
	last = after
	var strays []replica.Key
	for _, name := range slices.Sorted(maps.Keys(tx.tables)) {
		if name < after.Table {
			continue
		}
		t := tx.tables[name]
		sql, values := t.firstKeys, []replica.Value(nil)
		if name == after.Table && len(after.Values) == len(t.Key) {
			sql, values = t.nextKeys, after.Values
		}
		read := 0
		if err := tx.eachValues(func(row *sqlite3.Stmt) error {
			read++
			last = replica.Key{Table: name, Values: make([]replica.Value, len(t.Key))}
			for i := range t.Key {
				last.Values[i] = columnValue(row, 1+i)
			}
			if row.ColumnBool(0) {
				strays = append(strays, last)
			}
			return nil
		}, sql, append(slices.Clone(values), replica.Value{Type: replica.Integer, Integer: int64(limit)})); err != nil {
			return last, false, fmt.Errorf("looking for the rows of table %q with no version: %w", name, err)
		}
		if limit -= read; limit <= 0 {
			return last, false, tx.eachStray(strays, f)
		}
	}
	return last, true, tx.eachStray(strays, f)
}

// Stray finds a row only when it has no version.
func (tx *tx) Stray(key replica.Key) (found replica.Row, ok bool, err error) {
	t := tx.tables[key.Table]
	if t == nil || len(key.Values) != len(t.Key) {
		return replica.Row{}, false, nil
	}
	if _, versioned, err := tx.Row(key); versioned || err != nil {
		return replica.Row{}, false, err
	}
	err = tx.eachStray([]replica.Key{canonicalKey(key)}, func(r replica.Row) bool {
		found, ok = r, true
		return false
	})
	return found, ok, err
}

func (tx *tx) eachStray(keys []replica.Key, f func(replica.Row) bool) error {
	for _, key := range keys {
		t := tx.tables[key.Table]
		r, found := replica.Row{Key: canonicalKey(key)}, false
		if err := tx.eachValues(func(row *sqlite3.Stmt) error {
			r.Version.Columns, found = t.contents(row, 1), true
			return nil
		}, t.readStray, key.Values); err != nil {
			return fmt.Errorf("reading a row of table %q with no version: %w", key.Table, err)
		}
		if found && tx.write {
			if err := tx.lookAtStray(t, key); err != nil {
				return err
			}
		}
		if found && !f(r) {
			return nil
		}
	}
	return nil
}
