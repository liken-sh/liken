package store

import (
	"math"
	"testing"

	"github.com/ncruces/go-sqlite3"

	"github.com/liken-sh/liken/sqlite-operator/replica"
)

// A scrub compares what a program reads in liken_lost with the record. Each
// record here is as AddLost wrote it, so none is damaged. The copy gets the
// table of the first ones only later, and the text of a REAL key then changes.
func TestAWholeLostRecordIsNotDamaged(t *testing.T) {
	t.Parallel()
	oneGoroutine(t)
	const later = small + `;
		CREATE TABLE r (k REAL NOT NULL PRIMARY KEY, a TEXT);
		CREATE TABLE b (k BLOB NOT NULL, n INTEGER NOT NULL, a TEXT, PRIMARY KEY (k, n));`
	real := func(v float64) replica.Value { return replica.Value{Type: replica.Real, Real: v} }
	text := func(v string) replica.Value { return replica.Value{Type: replica.Text, Bytes: []byte(v)} }
	records := func(number int64) (all []replica.LostRecord) {
		for _, key := range []replica.Key{
			{Table: "r", Values: []replica.Value{canonicalKeyValue(real(1))}},
			{Table: "r", Values: []replica.Value{real(1.5)}},
			{Table: "r", Values: []replica.Value{real(1e300)}},
			{Table: "r", Values: []replica.Value{real(math.Inf(1))}},
			{Table: "t", Values: []replica.Value{text(`<a href="x">é & ` + "\u2028\x01" + `</a>`)}},
			{Table: "t", Values: []replica.Value{text("not \xff UTF-8")}},
			{Table: "b", Values: []replica.Value{{Type: replica.Blob, Bytes: []byte{0, 1}}, {Type: replica.Integer, Integer: math.MaxInt64}}},
		} {
			all = append(all, replica.LostRecord{Day: 20_000, Reason: replica.LostToLaterEdit, Row: replica.Row{Key: key, Version: replica.Version{
				Stamp: replica.Stamp{At: 1, Site: 1, N: number}, From: number,
				Columns: []replica.Column{{Name: "a", Value: text("<&>")}, {Name: "z", Value: real(0.1)}},
			}}})
		}
		return all
	}
	s := openStore(t, t.TempDir(), small)
	add := func(all []replica.LostRecord) {
		if err := s.Update(func(tx replica.Tx) error {
			for _, r := range all {
				if err := tx.AddLost(r); err != nil {
					return err
				}
			}
			return nil
		}); err != nil {
			t.Fatal(err)
		}
	}
	check := func(when string, want int) {
		checked := 0
		if err := s.View(func(tx replica.Tx) error {
			_, _, err := tx.CheckLost(nil, 100, func(r replica.CheckedRecord) {
				checked++
				if r.Damaged {
					t.Errorf("%s: the record of %v is damaged", when, r.Record.Row.Key)
				}
			})
			return err
		}); err != nil {
			t.Fatal(err)
		}
		if checked != want {
			t.Errorf("%s: checked %d records, want %d", when, checked, want)
		}
	}
	early := records(1)
	add(early)
	check("before the copy has the table", len(early))
	if err := s.Apply(t.Context(), readSchema(t, later)); err != nil {
		t.Fatal(err)
	}
	check("after the table came", len(early))
	add(records(2))
	check("with records from both times", 2*len(early))

	// The scrub still sees that the key of such a record changed.
	if err := s.writer.exec(`UPDATE liken_lost SET key = '[2]' WHERE key = '[1]'`); err != nil {
		t.Fatal(err)
	}
	damaged := 0
	if err := s.View(func(tx replica.Tx) error {
		_, _, err := tx.CheckLost(nil, 100, func(r replica.CheckedRecord) {
			if r.Damaged {
				damaged++
			}
		})
		return err
	}); err != nil {
		t.Fatal(err)
	}
	if damaged != 1 {
		t.Errorf("found %d damaged records, want 1", damaged)
	}
}

// A program finds the record of an edit with json_array().
func TestAProgramFindsALostRecordByItsKey(t *testing.T) {
	t.Parallel()
	oneGoroutine(t)
	const schema = `CREATE TABLE r (k REAL NOT NULL PRIMARY KEY, a TEXT);`
	s := openStore(t, t.TempDir(), schema)
	if err := s.Update(func(tx replica.Tx) error {
		return tx.AddLost(replica.LostRecord{Day: 20_000, Reason: replica.LostToLaterEdit, Row: replica.Row{
			Key:     replica.Key{Table: "r", Values: []replica.Value{{Type: replica.Integer, Integer: 1}}},
			Version: replica.Version{Stamp: replica.Stamp{At: 1, Site: 1, N: 1}, From: 1},
		}})
	}); err != nil {
		t.Fatal(err)
	}
	found := int64(0)
	if err := each(s.writer.c, func(row *sqlite3.Stmt) error { found = row.ColumnInt64(0); return nil },
		`SELECT count(*) FROM liken_lost WHERE key = json_array(CAST(1 AS REAL))`); err != nil {
		t.Fatal(err)
	}
	if found != 1 {
		t.Errorf("found %d records, want 1", found)
	}
}
