package store

import (
	"bytes"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"math"
	"strings"
	"unicode/utf8"

	"github.com/ncruces/go-sqlite3"

	"github.com/liken-sh/liken/sqlite-operator/replica"
)

// AddLost stores the encoding of the row, because the copy might not have
// its table, and beside it the parts that a person or a program reads with
// SQL.
func (tx *tx) AddLost(r replica.LostRecord) error {
	if !tx.write {
		return errReadOnly
	}
	beside, err := tx.besideLost(r)
	if err != nil {
		return err
	}
	sum := r.Row.Sum()
	values := append([]any{sum[:], r.Row.Append(nil), r.Day, r.Reason}, beside...)
	if err := tx.conn.exec(addLost, values...); err != nil {
		return fmt.Errorf("recording a lost edit of table %q: %w", r.Row.Key.Table, err)
	}
	return nil
}

// addLost keeps the reason of a record that is there, unless it is damaged:
// two nodes can have noticed one loss in two ways. The day of a record that was
// damaged does not count, because the logic does not know that record.
const addLost = `INSERT INTO liken_lost(sum, row, day, reason, table_name, key, dead, contents, at, site, n)
	VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?)
	ON CONFLICT(sum) DO UPDATE SET day = CASE WHEN row = excluded.row THEN min(day, excluded.day) ELSE excluded.day END,
		reason = CASE WHEN reason IN (` + reasons + `) THEN reason ELSE excluded.reason END,
		row = excluded.row, table_name = excluded.table_name, key = excluded.key, dead = excluded.dead,
		contents = excluded.contents, at = excluded.at, site = excluded.site, n = excluded.n
	WHERE excluded.day < day OR reason NOT IN (` + reasons + `)
		OR (row, table_name, key, dead, contents, at, site, n) IS NOT
			(excluded.row, excluded.table_name, excluded.key, excluded.dead, excluded.contents, excluded.at, excluded.site, excluded.n)`

const reasons = "'" + replica.LostToLaterEdit + "', '" + replica.LostDamaged + "', '" + replica.LostSameStamp + "'"

// hasLost is whether liken_lost has an edit with this checksum.
func hasLost(t replica.Tx, sum replica.Sum) (found bool, err error) {
	return found, t.(*tx).conn.each(func(*sqlite3.Stmt) error { found = true; return nil }, `SELECT 1 FROM liken_lost WHERE sum = ?`, sum[:])
}

// besideLost is what a person or a program reads in a record: table_name, key,
// dead, contents, at, site, and n.
func (tx *tx) besideLost(r replica.LostRecord) ([]any, error) {
	key, err := tx.keyText(r.Row.Key, tx.tables[r.Row.Key.Table])
	if err != nil {
		return nil, fmt.Errorf("writing the key of a lost edit of table %q: %w", r.Row.Key.Table, err)
	}
	contents := map[string]any{}
	for _, c := range r.Row.Version.Columns {
		contents[c.Name] = readable(c.Value)
	}
	contentsJSON, err := json.Marshal(contents)
	if err != nil {
		return nil, err
	}
	v, dead := r.Row.Version, int64(0)
	if v.Dead {
		dead = 1
	}
	return []any{r.Row.Key.Table, key, dead, string(contentsJSON), v.At, v.Site, v.N}, nil
}

// keyText is the key as json_array() of SQLite writes it, because a program
// finds a record with key = json_array(id). Go escapes other characters. A
// value that json_array() cannot hold is the object that readable gives. The
// table is nil when the copy does not have it.
func (tx *tx) keyText(key replica.Key, t *table) (text string, err error) {
	key = canonicalKey(key)
	parts := make([]string, len(key.Values))
	for i, v := range key.Values {
		parts[i] = "?"
		switch {
		case v.Type == replica.Blob, v.Type == replica.Text && !utf8.Valid(v.Bytes):
			object, err := json.Marshal(readable(v))
			if err != nil {
				return "", err
			}
			parts[i], key.Values[i] = "json(?)", replica.Value{Type: replica.Text, Bytes: object}
		case v.Type == replica.Integer && t != nil && i < len(t.Key) && t.Key[i].affinity == "REAL":
			// The column has 1.0, and the key has the integer 1.
			key.Values[i] = replica.Value{Type: replica.Real, Real: float64(v.Integer)}
		}
	}
	return text, tx.eachValues(func(row *sqlite3.Stmt) error {
		text = row.ColumnText(0)
		return nil
	}, "SELECT json_array("+strings.Join(parts, ", ")+")", key.Values)
}

// readable gives the JSON form of a value. JSON has no blob, no infinity,
// and no text that is not UTF-8, so those are an object with their type.
func readable(v replica.Value) any {
	switch v.Type {
	case replica.Integer:
		return v.Integer
	case replica.Real:
		if math.IsInf(v.Real, 0) {
			return map[string]string{"real": fmt.Sprint(v.Real)}
		}
		return v.Real
	case replica.Text:
		if !utf8.Valid(v.Bytes) {
			return map[string]string{"text": hex.EncodeToString(v.Bytes)}
		}
		return string(v.Bytes)
	case replica.Blob:
		return map[string]string{"blob": hex.EncodeToString(v.Bytes)}
	}
	return nil
}

func (tx *tx) Lost(day int64, f func(replica.LostRecord) bool) error {
	var all []replica.LostRecord
	err := tx.conn.each(func(row *sqlite3.Stmt) error {
		if r, whole := lostRecord(row); whole {
			all = append(all, r)
		}
		return nil
	}, lostRecords+` WHERE day = ? ORDER BY sum`, day)
	if err != nil {
		return fmt.Errorf("reading the lost edits of day %d: %w", day, err)
	}
	for _, r := range all {
		if !f(r) {
			return nil
		}
	}
	return nil
}

const lostRecords = `SELECT sum, row, day, reason, table_name, key, dead, contents, at, site, n FROM liken_lost`

// lostRecord reads a record, and reports whether it is whole. The checksum
// says nothing about the day and the reason. A reason that does not exist
// reads as the usual one.
func lostRecord(row *sqlite3.Stmt) (replica.LostRecord, bool) {
	r := replica.LostRecord{Day: row.ColumnInt64(2), Reason: row.ColumnText(3)}
	decoded, rest, err := replica.DecodeRow(row.ColumnRawBlob(1))
	if err != nil || len(rest) > 0 || decoded.Sum() != sumColumn(row, 0) || !decoded.Version.Possible() {
		return r, false
	}
	r.Row = decoded
	if !r.Possible() {
		r.Reason = replica.LostToLaterEdit
	}
	return r, true
}

// readsAs reports whether a program reads what the record says. The text of a
// REAL key can be from before the copy had the table.
func (tx *tx) readsAs(row *sqlite3.Stmt, r replica.LostRecord) (bool, error) {
	beside, err := tx.besideLost(r)
	if err != nil {
		return false, err
	}
	same := row.ColumnText(3) == r.Reason
	for i, want := range beside {
		switch want := want.(type) {
		case string:
			if row.ColumnType(4+i) == sqlite3.TEXT && row.ColumnText(4+i) == want {
				continue
			}
			const key = 1
			if i != key || row.ColumnType(4+i) != sqlite3.TEXT {
				return false, nil
			}
			older, err := tx.keyText(r.Row.Key, nil)
			if err != nil {
				return false, err
			}
			same = same && row.ColumnText(4+i) == older
		case int64:
			same = same && row.ColumnType(4+i) == sqlite3.INTEGER && row.ColumnInt64(4+i) == want
		}
	}
	return same, nil
}

func (tx *tx) CheckLost(after []byte, limit int, f func(replica.CheckedRecord)) (last []byte, whole bool, err error) {
	sql, args := lostRecords+` ORDER BY sum LIMIT ?`, []any{int64(limit)}
	if len(after) > 0 {
		sql, args = lostRecords+` WHERE sum > ? ORDER BY sum LIMIT ?`, []any{after, int64(limit)}
	}
	read := 0
	last = after
	if err := tx.conn.each(func(row *sqlite3.Stmt) (err error) {
		read++
		before := last
		last = nil // SQLite sorts every other type before the blobs
		if row.ColumnType(0) == sqlite3.BLOB {
			last = bytes.Clone(row.ColumnRawBlob(0))
		}
		if bytes.Compare(last, before) < 0 {
			return fmt.Errorf("%w: the lost edits are not in the order of their checksums", ErrDamaged)
		}
		if m, ok := markerColumn(row); ok {
			f(replica.CheckedRecord{Sum: m.Sum, Day: m.Day, Table: m.Table, Marker: true, Through: m.Through})
			return nil
		}
		r := replica.CheckedRecord{Sum: sumColumn(row, 0), Day: row.ColumnInt64(2), Table: row.ColumnText(4)}
		r.Record, r.Whole = lostRecord(row)
		same := false
		if r.Whole {
			if same, err = tx.readsAs(row, r.Record); err != nil {
				return err
			}
		}
		r.Damaged = !same
		f(r)
		return nil
	}, sql, args...); err != nil {
		return nil, false, fmt.Errorf("checking the lost edits: %w", err)
	}
	return last, read < limit, nil
}

func (tx *tx) DropDamagedLost(sum replica.Sum) error {
	if !tx.write {
		return errReadOnly
	}
	if sum == (replica.Sum{}) {
		// What sumColumn gives for each checksum of another length.
		if err := tx.conn.exec(`DELETE FROM liken_lost WHERE typeof(sum) <> 'blob' OR length(sum) <> ?`, int64(len(sum))); err != nil {
			return err
		}
	}
	return tx.conn.exec(`DELETE FROM liken_lost WHERE sum = ?`, sum[:])
}

func (tx *tx) LostDays() (days []int64, err error) {
	return days, tx.conn.each(func(row *sqlite3.Stmt) error {
		days = append(days, row.ColumnInt64(0))
		return nil
	}, `SELECT DISTINCT day FROM liken_lost ORDER BY day`)
}

func (tx *tx) DropLost(day int64) error {
	if !tx.write {
		return errReadOnly
	}
	return tx.conn.exec(`DELETE FROM liken_lost WHERE day < ?`, day)
}
