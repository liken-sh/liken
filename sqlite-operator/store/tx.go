package store

import (
	"errors"
	"fmt"
	"math"
	"strconv"
	"strings"

	"github.com/ncruces/go-sqlite3"

	"github.com/liken-sh/liken/sqlite-operator/replica"
)

// tx is one transaction of a connection.
type tx struct {
	conn   *conn
	tables map[string]*table
	write  bool
}

var _ replica.Tx = (*tx)(nil)

var errReadOnly = errors.New("a View cannot write: use Update")

func (tx *tx) State() (state replica.State, err error) {
	found := false
	err = tx.conn.each(func(row *sqlite3.Stmt) error {
		found = true
		state = replica.State{
			Site: row.ColumnInt64(0), Seq: row.ColumnInt64(1),
			SealedThrough: row.ColumnInt64(2), HeldThrough: row.ColumnInt64(3),
			Whole: row.ColumnBool(5),
		}
		if stamps := row.ColumnInt64(4); stamps != state.Seq {
			return fmt.Errorf("%w: the change counter is %d after %d edits", errContradiction, state.Seq, stamps)
		}
		return nil
	}, `SELECT site, seq, sealed_through, held_through, stamps, whole FROM liken_state`)
	if err == nil && !found {
		err = errNoState
	}
	return state, err
}

func (tx *tx) SetState(state replica.State) error {
	if !tx.write {
		return errReadOnly
	}
	if err := tx.moveSealed(state.SealedThrough); err != nil {
		return err
	}
	// Changes recognizes the edits of an earlier site by this table.
	if err := tx.conn.exec(`INSERT OR IGNORE INTO liken_sites VALUES (?)`, state.Site); err != nil {
		return err
	}
	return tx.conn.exec(`UPDATE liken_state SET site = ?, sealed_through = ?, held_through = ?, whole = ?`,
		state.Site, state.SealedThrough, state.HeldThrough, state.Whole)
}

// Own reads the sites that SetState keeps. Nothing deletes one.
func (tx *tx) Own(site int64) (own bool, err error) {
	return own, tx.conn.each(func(*sqlite3.Stmt) error {
		own = true
		return nil
	}, `SELECT 1 FROM liken_sites WHERE site = ?`, site)
}

func (tx *tx) Row(key replica.Key) (change replica.Change, found bool, err error) {
	t := tx.tables[key.Table]
	if t == nil || len(key.Values) != len(t.Key) {
		return replica.Change{}, false, nil
	}
	unlike := false
	err = tx.eachValues(func(row *sqlite3.Stmt) error {
		change, found = t.change(row), true
		unlike = t.isUnlike(row, change)
		return nil
	}, t.readRow, canonicalKey(key).Values)
	// The logic reads a row in an Update before it takes it for a damaged one.
	if err == nil && tx.write && (unlike || change.Sealed && change.Sum != change.Row.Sum()) {
		err = tx.lookAgain(t, change)
	}
	if err != nil {
		return replica.Change{}, false, fmt.Errorf("reading a row of table %q: %w", key.Table, err)
	}
	return change, found, nil
}

// eachValues runs a statement whose parameters are values of SQLite.
func (tx *tx) eachValues(row func(*sqlite3.Stmt) error, sql string, values []replica.Value) error {
	stmt, err := tx.conn.prepare(sql)
	if err != nil {
		return err
	}
	for i, v := range values {
		if err := bindValue(stmt, i+1, v); err != nil {
			return err
		}
	}
	return run(stmt, row)
}

// change reads a row of the statements readRow and changes.
func (t *table) change(row *sqlite3.Stmt) replica.Change {
	c := replica.Change{
		Seq:    row.ColumnInt64(0),
		Sum:    sumColumn(row, 6),
		Sealed: row.ColumnBool(7),
		Local:  row.ColumnBool(8),
	}
	c.Version = replica.Version{
		Stamp: replica.Stamp{At: row.ColumnInt64(1), Site: row.ColumnInt64(2), N: row.ColumnInt64(3)},
		From:  row.ColumnInt64(4),
		Past:  parsePast(row.ColumnText(5)),
		// The table decides, and not the shadow row. When the two disagree,
		// something wrote with the triggers disabled, and the checksum shows
		// it.
		Dead: row.ColumnBool(10),
	}
	at := 11
	c.Key = replica.Key{Table: t.Name, Values: make([]replica.Value, len(t.Key))}
	for i := range t.Key {
		c.Key.Values[i] = canonicalKeyValue(columnValue(row, at+i))
	}
	leaf, inTree := leafColumn(row, 9)
	if !inTree {
		// The row is in no leaf, so it must not look as if it were in its own.
		leaf = ^c.Key.Leaf()
	}
	c.Leaf = leaf
	if c.Version.Dead {
		return c
	}
	c.Version.Columns = t.contents(row, at+len(t.Key))
	return c
}

// contents reads the columns that are not their defaults. The first one of
// Columns is at a place in the row.
func (t *table) contents(row *sqlite3.Stmt, at int) (columns []replica.Column) {
	for _, i := range t.sorted {
		column := &t.Columns[i]
		v := column.read(row, at+i)
		if column.Default == nil || !v.Equal(*column.Default) {
			columns = append(columns, replica.Column{Name: column.Name, Value: v})
		}
	}
	return columns
}

// leafColumn reports false for a number that no leaf has.
func leafColumn(row *sqlite3.Stmt, at int) (leaf uint16, ok bool) {
	number := row.ColumnInt64(at)
	return uint16(number & math.MaxUint16), number >= 0 && number <= math.MaxUint16
}

// sumColumn gives zeros for null and for a blob of another length. They
// match no row, so a sealed row with them is damaged.
func sumColumn(row *sqlite3.Stmt, at int) (sum replica.Sum) {
	if blob := row.ColumnRawBlob(at); len(blob) == len(sum) {
		copy(sum[:], blob)
	}
	return sum
}

// parsePast reads the runs of a shadow row. A damaged text gives another
// history than the one that was sealed, so the checksum finds it.
func parsePast(text string) (past []replica.Run) {
	for part := range strings.SplitSeq(strings.TrimSuffix(text, ";"), ";") {
		fields := strings.Split(part, " ")
		if len(fields) != 3 {
			return past
		}
		var numbers [3]int64
		for i, field := range fields {
			n, err := strconv.ParseInt(field, 10, 64)
			if err != nil {
				return past
			}
			numbers[i] = n
		}
		past = append(past, replica.Run{Site: numbers[0], From: numbers[1], Through: numbers[2]})
	}
	return past
}

func pastText(past []replica.Run) string {
	var b strings.Builder
	for _, r := range past {
		fmt.Fprintf(&b, "%d %d %d;", r.Site, r.From, r.Through)
	}
	return b.String()
}

// Knows reports whether the copy can hold the row: it has the table and
// every column, and the row has every value that the table needs.
func (tx *tx) Knows(row replica.Row) bool {
	t := tx.tables[row.Key.Table]
	if t == nil || len(row.Key.Values) != len(t.Key) {
		return false
	}
	for _, v := range row.Key.Values {
		if v.Type == replica.Null {
			return false
		}
	}
	if row.Version.Dead {
		return true
	}
	values, known := t.values(row.Version.Columns)
	if !known {
		return false
	}
	for i, c := range t.Columns {
		if values[i] == nil || c.NotNull && values[i].Type == replica.Null {
			return false
		}
	}
	return true
}

// values gives the value of each of Columns, in their order, with the
// defaults of those that the version leaves out.
func (t *table) values(columns []replica.Column) (values []*replica.Value, known bool) {
	values = make([]*replica.Value, len(t.Columns))
	for i := range t.Columns {
		values[i] = t.Columns[i].Default
	}
	places := map[string]int{}
	for i, c := range t.Columns {
		places[c.Name] = i
	}
	for i := range columns {
		at, ok := places[columns[i].Name]
		if !ok {
			return nil, false
		}
		values[at] = &columns[i].Value
	}
	return values, true
}

func (tx *tx) Put(row replica.Row) error {
	if !tx.write {
		return errReadOnly
	}
	if !tx.Knows(row) {
		return fmt.Errorf("writing a row of table %q: this copy does not have the table or a column of it", row.Key.Table)
	}
	t := tx.tables[row.Key.Table]
	row.Key = canonicalKey(row.Key)
	if err := tx.put(t, row); err != nil {
		return fmt.Errorf("writing a row of table %q: %w", t.Name, err)
	}
	return nil
}

func (tx *tx) put(t *table, row replica.Row) error {
	if row.Version.Dead {
		row.Version.Columns = nil
		if err := tx.eachValues(nil, t.delete, row.Key.Values); err != nil {
			return err
		}
	} else {
		values, _ := t.values(row.Version.Columns)
		all := append([]replica.Value{}, row.Key.Values...)
		row.Version.Columns = nil
		for _, v := range values {
			all = append(all, *v)
		}
		for _, i := range t.sorted {
			if d := t.Columns[i].Default; d == nil || !values[i].Equal(*d) {
				row.Version.Columns = append(row.Version.Columns, replica.Column{Name: t.Columns[i].Name, Value: *values[i]})
			}
		}
		write, err := tx.writeChanged(t, row.Key.Values, values)
		if err != nil {
			return err
		}
		if err := tx.eachValues(nil, write, all); err != nil {
			return err
		}
	}
	var seq int64
	err := tx.conn.each(func(row *sqlite3.Stmt) error {
		seq = row.ColumnInt64(0)
		return nil
	}, `UPDATE liken_state SET seq = seq + 1, stamps = stamps + 1 RETURNING seq`)
	if err != nil {
		return err
	}
	integer := func(i int64) replica.Value { return replica.Value{Type: replica.Integer, Integer: i} }
	dead := int64(0)
	if row.Version.Dead {
		dead = 1
	}
	v, sum := row.Version, row.Sum()
	return tx.eachValues(nil, t.writeShadow, append(append([]replica.Value{}, row.Key.Values...),
		integer(seq), integer(v.At), integer(v.Site), integer(v.N), integer(v.From),
		replica.Value{Type: replica.Text, Bytes: []byte(pastText(v.Past))}, integer(dead),
		replica.Value{Type: replica.Blob, Bytes: sum[:]}, integer(int64(row.Key.Leaf()))))
}

// Seal refuses a row that changed after the caller read it, because the
// checksum belongs to the version with the counter seq.
func (tx *tx) Seal(key replica.Key, seq int64, sum replica.Sum) error {
	if !tx.write {
		return errReadOnly
	}
	t := tx.tables[key.Table]
	if t == nil || len(key.Values) != len(t.Key) {
		return fmt.Errorf("sealing a row of table %q: this copy does not have the table", key.Table)
	}
	key = canonicalKey(key)
	values := append([]replica.Value{
		{Type: replica.Blob, Bytes: sum[:]},
		{Type: replica.Integer, Integer: int64(key.Leaf())},
	}, key.Values...)
	values = append(values, replica.Value{Type: replica.Integer, Integer: seq})
	// The writer belongs to this transaction. Its change count checks
	// the counter without building a RETURNING result for every row.
	err := tx.eachValues(nil, t.seal, values)
	if err == nil && tx.conn.c.Changes() != 1 {
		err = fmt.Errorf("the row has no version with the counter %d: read it again in the same Update", seq)
	}
	if err != nil {
		return fmt.Errorf("sealing a row of table %q: %w", key.Table, err)
	}
	return nil
}

func (tx *tx) Sums(f func(uint16, replica.Sum)) error {
	for _, t := range tx.tables {
		err := tx.conn.each(func(row *sqlite3.Stmt) error {
			// Leaf does not list a row with a damaged number either.
			if leaf, ok := leafColumn(row, 0); ok {
				f(leaf, sumColumn(row, 1))
			}
			return nil
		}, t.sums)
		if err != nil {
			return fmt.Errorf("reading the checksums of table %q: %w", t.Name, err)
		}
	}
	return nil
}

func (tx *tx) Doubtful() (map[string]int64, error) {
	counts := map[string]int64{}
	for _, t := range tx.tables {
		if err := tx.conn.each(func(row *sqlite3.Stmt) error {
			if n := row.ColumnInt64(0); n > 0 {
				counts[t.Name] = n
			}
			return nil
		}, t.doubtful); err != nil {
			return nil, fmt.Errorf("counting the doubtful rows of table %q: %w", t.Name, err)
		}
	}
	return counts, nil
}

func (tx *tx) DoubtfulRows(limit int, f func(replica.Key) bool) error {
	var all []replica.Key
	for _, t := range tx.tables {
		if limit <= len(all) {
			break
		}
		if err := tx.conn.each(func(row *sqlite3.Stmt) error {
			key := replica.Key{Table: t.Name, Values: make([]replica.Value, len(t.Key))}
			for i := range t.Key {
				key.Values[i] = canonicalKeyValue(columnValue(row, i))
			}
			all = append(all, key)
			return nil
		}, t.doubtfulKeys, int64(limit-len(all))); err != nil {
			return fmt.Errorf("reading the doubtful rows of table %q: %w", t.Name, err)
		}
	}
	for _, key := range all {
		if !f(key) {
			break
		}
	}
	return nil
}

// LeafSums gives the checksums of a leaf from the index alone. A damaged index can have others
// than the table, so what a comparison lists or sends comes from Leaf.
func (tx *tx) LeafSums(leaf uint16, f func(replica.Sum)) error {
	for _, t := range tx.tables {
		if err := tx.conn.each(func(row *sqlite3.Stmt) error { f(sumColumn(row, 0)); return nil }, t.leafSums, int64(leaf)); err != nil {
			return fmt.Errorf("reading the checksums of a leaf of table %q: %w", t.Name, err)
		}
	}
	return nil
}

// RepairLeaves makes the indexes of LeafSums again from the tables. One leaf alone cannot be
// repaired, because SQLite ends the change of a row whose old entry is missing.
func (tx *tx) RepairLeaves() error {
	for _, t := range tx.tables {
		if err := tx.conn.exec("REINDEX " + quote("liken_leaf_"+t.Name)); err != nil {
			return fmt.Errorf("making the index of the leaves of table %q again: %w", t.Name, err)
		}
	}
	return nil
}

func (tx *tx) Leaf(leaf uint16, f func(replica.Listed) bool) error {
	var all []replica.Listed
	for _, t := range tx.tables {
		err := tx.conn.each(func(row *sqlite3.Stmt) error {
			if isGone(row, 0) {
				return fmt.Errorf("%w: the index of the leaves has a row that the versions lack", ErrDamaged)
			}
			listed := replica.Listed{
				Key:    replica.Key{Table: t.Name, Values: make([]replica.Value, len(t.Key))},
				Stamp:  replica.Stamp{At: row.ColumnInt64(0), Site: row.ColumnInt64(1), N: row.ColumnInt64(2)},
				Sum:    sumColumn(row, 3),
				Sealed: row.ColumnBool(4),
			}
			for i := range t.Key {
				listed.Key.Values[i] = canonicalKeyValue(columnValue(row, 5+i))
			}
			all = append(all, listed)
			return nil
		}, t.leaf, int64(leaf))
		if err != nil {
			return fmt.Errorf("reading a leaf of table %q: %w", t.Name, err)
		}
	}
	// f can write, so no statement may be open when it runs.
	for _, listed := range all {
		if !f(listed) {
			return nil
		}
	}
	return nil
}
