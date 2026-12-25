package store

import (
	"bytes"
	"crypto/sha256"
	"encoding/binary"
	"fmt"

	"github.com/ncruces/go-sqlite3"

	"github.com/liken-sh/liken/sqlite-operator/replica"
)

// A LostMarker is a row of liken_lost with the reason LostUnreadable. A person
// reads the table and the day. The key is an empty array, which no program looks
// for, and the time is the day on which the damage was found. The column row has
// the whole marker, after a checksum of it.

// MarkLost replaces what is stored under the checksum. The zero one stands for
// each stored checksum of another length, as in DropDamagedLost.
func (tx *tx) MarkLost(m replica.LostMarker) error {
	if !tx.write {
		return errReadOnly
	}
	if err := tx.DropDamagedLost(m.Sum); err != nil {
		return err
	}
	values := append([]any{m.Sum[:], encodeMarker(m), m.Day, replica.LostUnreadable}, besideMarker(m)...)
	if err := tx.conn.exec(`INSERT INTO liken_lost(sum, row, day, reason, table_name, key, dead, contents, at, site, n)
		VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?)`, values...); err != nil {
		return fmt.Errorf("marking an unreadable lost edit of table %q: %w", m.Table, err)
	}
	return nil
}

// besideMarker has the columns of besideLost.
func besideMarker(m replica.LostMarker) []any {
	const day = 24 * 60 * 60 * 1000
	return []any{m.Table, "[]", int64(0), "{}", m.Day * day, int64(0), int64(0)}
}

const markerChecksum = 16 // bytes

func encodeMarker(m replica.LostMarker) []byte {
	b := append(make([]byte, markerChecksum, 64), m.Sum[:]...)
	b = binary.BigEndian.AppendUint64(b, uint64(m.Day))
	b = binary.BigEndian.AppendUint64(b, uint64(m.Through))
	b = append(b, m.Table...)
	sum := sha256.Sum256(b[markerChecksum:])
	copy(b, sum[:markerChecksum])
	return b
}

func decodeMarker(b []byte) (m replica.LostMarker, ok bool) {
	const fixed = markerChecksum + len(m.Sum) + 8 + 8
	if len(b) < fixed {
		return m, false
	}
	copy(m.Sum[:], b[markerChecksum:])
	m.Day = int64(binary.BigEndian.Uint64(b[fixed-16:]))
	m.Through = int64(binary.BigEndian.Uint64(b[fixed-8:]))
	m.Table = string(b[fixed:])
	return m, bytes.Equal(b, encodeMarker(m))
}

// markerColumn reads the marker of a row of lostRecords. A row whose other
// columns say something else is damaged, as a record is.
func markerColumn(row *sqlite3.Stmt) (m replica.LostMarker, ok bool) {
	m, ok = decodeMarker(row.ColumnRawBlob(1))
	return m, ok && row.ColumnType(0) == sqlite3.BLOB && bytes.Equal(row.ColumnRawBlob(0), m.Sum[:]) &&
		sameValues(row, 2, append([]any{m.Day, replica.LostUnreadable}, besideMarker(m)...))
}

func sameValues(row *sqlite3.Stmt, first int, want []any) bool {
	for i, want := range want {
		same := false
		switch want := want.(type) {
		case string:
			same = row.ColumnType(first+i) == sqlite3.TEXT && row.ColumnText(first+i) == want
		case int64:
			same = row.ColumnType(first+i) == sqlite3.INTEGER && row.ColumnInt64(first+i) == want
		}
		if !same {
			return false
		}
	}
	return true
}

// salvagedMarkers are the losses that a damaged file knows of and cannot name.
// The change counter of that file means nothing in the new one, whose site no
// program has asked about yet, so Through is 0.
type salvagedMarkers map[replica.Sum]replica.LostMarker

func (s salvagedMarkers) add(row *sqlite3.Stmt, today int64) {
	m, ok := decodeMarker(row.ColumnRawBlob(1))
	if !ok {
		m = replica.LostMarker{Sum: sumColumn(row, 0), Table: row.ColumnText(4), Day: today}
	}
	m.Through = 0
	if _, known := s[m.Sum]; !known {
		s[m.Sum] = m
	}
}

// write comes after the merge of the whole records, because one of them can have
// the same checksum.
func (s salvagedMarkers) write(into *Store) error {
	if len(s) == 0 {
		return nil
	}
	return into.Update(func(t replica.Tx) error {
		tx := t.(*tx)
		for sum, m := range s {
			here := false
			if err := tx.conn.each(func(*sqlite3.Stmt) error { here = true; return nil }, `SELECT 1 FROM liken_lost WHERE sum = ?`, sum[:]); err != nil {
				return err
			}
			if here {
				continue
			}
			if err := tx.MarkLost(m); err != nil {
				return err
			}
		}
		return nil
	})
}
