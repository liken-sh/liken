package store

import (
	"fmt"
	"testing"

	"github.com/ncruces/go-sqlite3"

	"github.com/liken-sh/liken/sqlite-operator/replica"
)

// The manual finds a record with key = json_array(...), so SQLite itself
// says what each key has to be, from the row that a program wrote.
func TestTheKeyOfALostEditIsAJSONArrayOfSQLite(t *testing.T) {
	t.Parallel()
	oneGoroutine(t)
	for _, c := range []struct{ kind, value string }{
		{"TEXT", `'film-1'`},
		{"TEXT", `''`},
		{"TEXT", `'<a href="x">R&B</a>'`},
		{"TEXT", `'it''s \ / "quoted"'`},
		{"TEXT", `'tab' || char(9, 10, 13, 8, 12, 1, 31, 127) || 'end'`},
		{"TEXT", `'zero' || char(0) || 'end'`},
		{"TEXT", `'line' || char(8232, 8233, 233, 128512, 65533)`},
		{"TEXT", `'[1]'`},
		{"INTEGER", `0`},
		{"INTEGER", `-9223372036854775807 - 1`},
		{"INTEGER", `9223372036854775807`},
		{"REAL", `1`},
		{"REAL", `-0.0`},
		{"REAL", `0.1 + 0.2`},
		{"REAL", `1e300`},
		{"REAL", `-2.5e-300`},
		{"REAL", `9007199254740993`},
		{"REAL", `9e999`},
		{"NUMERIC", `1.0`},
		{"NUMERIC", `'1.50'`},
		{"NUMERIC", `'<b>'`},
		{"BLOB", `'text'`},
		{"BLOB", `7`},
	} {
		t.Run(c.kind+" "+c.value, func(t *testing.T) {
			dir := t.TempDir()
			s := openStore(t, dir, fmt.Sprintf(`CREATE TABLE t(k %s NOT NULL, part INTEGER NOT NULL, PRIMARY KEY (k, part)) WITHOUT ROWID`, c.kind))
			p := program(t, dir)
			must(t, p, `INSERT INTO t VALUES (`+c.value+`, 5)`)
			lose(t, s, changes(t, s, 0)[0].Row)
			if n := count(t, p, `SELECT count(*) FROM t JOIN liken_lost ON key = json_array(k, part)`); n != 1 {
				t.Errorf("the record has the key %s, and SQLite writes %s", textOf(t, p, `SELECT key FROM liken_lost`), textOf(t, p, `SELECT json_array(k, part) FROM t`))
			}
		})
	}
}

// json_array() refuses a blob, and a text that is not UTF-8 would give a
// text that is not JSON.
func TestAKeyThatJSONCannotHold(t *testing.T) {
	t.Parallel()
	oneGoroutine(t)
	for _, c := range []struct{ kind, value, want string }{
		{"BLOB", `x'00ff'`, `[{"blob":"00ff"},"<&>"]`},
		{"TEXT", `CAST(x'61ff' AS TEXT)`, `[{"text":"61ff"},"<&>"]`},
	} {
		t.Run(c.kind, func(t *testing.T) {
			dir := t.TempDir()
			s := openStore(t, dir, fmt.Sprintf(`CREATE TABLE t(k %s NOT NULL, b TEXT NOT NULL, PRIMARY KEY (k, b)) WITHOUT ROWID`, c.kind))
			p := program(t, dir)
			must(t, p, `INSERT INTO t VALUES (`+c.value+`, '<&>')`)
			lose(t, s, changes(t, s, 0)[0].Row)
			if got := textOf(t, p, `SELECT key FROM liken_lost WHERE json_valid(key)`); got != c.want {
				t.Errorf("got the key %s, want %s", got, c.want)
			}
		})
	}
}

func TestTheContentsOfALostEditAreJSON(t *testing.T) {
	t.Parallel()
	oneGoroutine(t)
	dir := t.TempDir()
	s := openStore(t, dir, `CREATE TABLE t(k TEXT NOT NULL PRIMARY KEY, a TEXT, b, c REAL DEFAULT 1, d TEXT DEFAULT 'x', e)`)
	p := program(t, dir)
	must(t, p, `INSERT INTO t VALUES ('one', 'text', x'00ff', -9e999, NULL, 1.5)`)
	lose(t, s, changes(t, s, 0)[0].Row)
	want := `{"a":"text","b":{"blob":"00ff"},"c":{"real":"-Inf"},"d":null,"e":1.5}`
	if got := textOf(t, p, `SELECT contents FROM liken_lost WHERE json_valid(contents)`); got != want {
		t.Errorf("got the contents %s, want %s", got, want)
	}
}

// A copy keeps the lost edits of a table that it does not have.
func TestALostEditOfAnUnknownTable(t *testing.T) {
	t.Parallel()
	oneGoroutine(t)
	dir := t.TempDir()
	s := openStore(t, dir, small)
	lose(t, s, replica.Row{Key: replica.Key{Table: "gone", Values: []replica.Value{str("<b>")}}, Version: replica.Version{Stamp: replica.Stamp{At: 1, Site: 2, N: 3}, From: 3}})
	if n := count(t, program(t, dir), `SELECT count(*) FROM liken_lost WHERE table_name = 'gone' AND key = json_array('<b>')`); n != 1 {
		t.Errorf("%d records have the key", n)
	}
}

func lose(t *testing.T, s *Store, row replica.Row) {
	t.Helper()
	if err := s.Update(func(tx replica.Tx) error {
		return tx.AddLost(replica.LostRecord{Row: row, Day: today(), Reason: replica.LostToLaterEdit})
	}); err != nil {
		t.Fatal(err)
	}
}

func textOf(t *testing.T, c *sqlite3.Conn, sql string) (text string) {
	t.Helper()
	if err := each(c, func(row *sqlite3.Stmt) error { text = row.ColumnText(0); return nil }, sql); err != nil {
		t.Fatal(err)
	}
	return text
}
