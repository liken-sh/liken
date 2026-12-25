package store

import (
	"encoding/binary"
	"errors"
	"fmt"
	"slices"

	"github.com/ncruces/go-sqlite3"

	"github.com/liken-sh/liken/sqlite-operator/replica"
)

// maxHalves bounds the memory for the versions whose rows did not come back. Each
// takes about 200 bytes.
const maxHalves = 1 << 18

// half is the place of a version whose row did not come back.
type half struct {
	leaf int64 // the page that has it, or 0 for the tree of the versions
	at   []replica.Value
	next *half // another version of the same key
}

// halves finds the rows that no index leads to. A row and its version are in two
// tables, and an entry with a wrong key hides each from the other. So it lists the
// versions of the keys that are missing, and then finds their rows, in one scan of
// each table. The leaves that no tree reaches are read in the same way. The leaf 0
// is the whole tree.
func (s *salvage) halves(t *salvageTable, versionLeaves, rowLeaves []int64, put func(versions, rows int64)) error {
	if t.listVersions == nil || t.listRows == nil {
		return nil // A column hides each name of the row ID.
	}
	defer func() { s.loose = false }()
	missing, count := map[[16]byte]*half{}, 0
	whole := []int64{0}
	if s.regains {
		whole = nil // Both halves of a later edit are on later pages.
	}
	for _, leaf := range slices.Concat(whole, versionLeaves) {
		put(leaf, 0)
		if err := s.list(t, *t.listVersions, leaf > 0, func(key replica.Key, at []replica.Value) error {
			id := keyID(key)
			// With a broken log, a version that came back can hide a later one.
			if count == maxHalves || leaf == 0 && s.known[id]&cameBack != 0 && !s.failed.log {
				return nil
			}
			count++
			missing[id] = &half{leaf, at, missing[id]}
			// A deleted row is whole without the other half.
			s.loose = true
			return s.pair(t, missing[id], nil)
		}); err != nil {
			return err
		}
	}
	if count == maxHalves {
		s.problem("reading table "+quote(t.Name), fmt.Errorf("only %d of its versions were compared with their rows without an index", maxHalves))
	}
	for _, leaf := range slices.Concat(whole, rowLeaves) {
		put(0, leaf)
		if err := s.list(t, *t.listRows, leaf > 0, func(key replica.Key, at []replica.Value) error {
			first := missing[keyID(key)]
			if first == nil && s.regains && s.ofTable {
				return s.takeStray(t, key, at)
			}
			for h := first; h != nil; h = h.next {
				if h.leaf > 0 || leaf > 0 {
					put(h.leaf, leaf)
				}
				s.loose = h.leaf > 0 || leaf > 0
				if err := s.pair(t, h, at); err != nil {
					return err
				}
			}
			return nil
		}); err != nil {
			return err
		}
	}
	put(0, 0)
	return nil
}

// list gives each key of a table, with what finds its row again.
func (s *salvage) list(t *salvageTable, way salvageWay, loose bool, f func(replica.Key, []replica.Value) error) error {
	way.visit = func(at *sqlite3.Stmt) error {
		key := replica.Key{Table: t.Name, Values: make([]replica.Value, len(t.Key))}
		for i := range t.Key {
			key.Values[i] = canonicalKeyValue(columnValue(at, 2+i))
		}
		if way.numbered {
			return f(key, []replica.Value{{Type: replica.Integer, Integer: at.ColumnInt64(1)}})
		}
		return f(key, key.Values)
	}
	s.loose = loose
	return s.scan(t, way)
}

// takeStray is for a row on a later page whose version is on none. The indexes can have
// found that version. Otherwise only the contents are known.
func (s *salvage) takeStray(t *salvageTable, key replica.Key, at []replica.Value) error {
	if s.isTaken(key) {
		return nil
	}
	errors.Join((&tx{conn: s.from.reads}).eachValues(func(row *sqlite3.Stmt) error {
		id := keyID(key)
		c := replica.Change{Row: replica.Row{Key: key}, Seq: int64(binary.BigEndian.Uint32(id[:])>>1) + 1}
		c.Version.Columns = t.contents(row, 0)
		s.keepUnproven(c)
		return nil
	}, t.readStray, at))
	return nil
}

// pair reads a version with its row, or alone when row is nil.
func (s *salvage) pair(t *salvageTable, version *half, row []replica.Value) (err error) {
	sql := t.readVersion
	if row != nil {
		sql = t.readPair
	}
	// A damaged page has a problem of its own in the scan of its table.
	errors.Join((&tx{conn: s.from.reads}).eachValues(func(at *sqlite3.Stmt) error {
		change := t.change(at)
		if (row != nil || change.Version.Dead) && s.wholeOrUnproven(t, change, at) {
			err = s.keep(change)
		}
		return nil
	}, sql, append(append([]replica.Value{}, version.at...), row...)))
	return err
}
