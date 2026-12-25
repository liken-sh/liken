package store

import (
	"strings"
	"testing"

	"github.com/ncruces/go-sqlite3"

	"github.com/liken-sh/liken/sqlite-operator/replica"
	"github.com/liken-sh/liken/sqlite-operator/store/storetest"
)

const testBoot = "boot-1"

func openStore(t testing.TB, dir, schema string) *Store {
	t.Helper()
	s, err := Open(t.Context(), Options{Dir: dir, Schema: readSchema(t, schema), BootID: testBoot})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		if err := s.Close(); err != nil {
			t.Error(err)
		}
	})
	return s
}

// openProgram is for a program whose container has no directory for temporary files.
// The manual tells programs to keep them in memory.
func openProgram(name string) (*sqlite3.Conn, error) {
	c, err := sqlite3.Open(name)
	if err != nil {
		return nil, err
	}
	return c, c.Exec(`PRAGMA temp_store = MEMORY`)
}

// program opens the file the way a program of the node does.
func program(t testing.TB, dir string) *sqlite3.Conn {
	t.Helper()
	c, err := openProgram(dir + "/" + FileName)
	if err != nil {
		t.Fatal(err)
	}
	if err := c.Exec(`PRAGMA busy_timeout = 30000`); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { c.Close() })
	return c
}

func must(t testing.TB, c *sqlite3.Conn, sql string) {
	t.Helper()
	if err := c.Exec(sql); err != nil {
		t.Fatalf("%s: %v", sql, err)
	}
}

// writeRow writes the columns of a row with an upsert, as a program does.
func writeRow(t testing.TB, c *sqlite3.Conn, table *table, key replica.Key, dead bool, columns []replica.Column) {
	t.Helper()
	sql, values := table.delete, key.Values
	if !dead {
		sql = table.write
		all, known := table.values(columns)
		if !known {
			t.Fatalf("unknown columns in %+v", columns)
		}
		for _, v := range all {
			values = append(values[:len(values):len(values)], *v)
		}
	}
	stmt, _, err := c.Prepare(sql)
	if err != nil {
		t.Fatal(err)
	}
	defer stmt.Close()
	for i, v := range values {
		if err := bindValue(stmt, i+1, v); err != nil {
			t.Fatal(err)
		}
	}
	if err := stmt.Exec(); err != nil {
		t.Fatalf("%s: %v", sql, err)
	}
}

func TestConformance(t *testing.T) {
	t.Parallel()
	oneGoroutine(t)
	storetest.Run(t, func(t *testing.T) storetest.Copy {
		dir := t.TempDir()
		s := openStore(t, dir, storetest.Schema)
		c := program(t, dir)
		return storetest.Copy{Store: s, Edit: func(key replica.Key, dead bool, columns []replica.Column) {
			t.Helper()
			writeRow(t, c, s.tables[key.Table], key, dead, columns)
		}}
	})
}

func TestLostRecordsAreReadableWithSQL(t *testing.T) {
	t.Parallel()
	oneGoroutine(t)
	dir := t.TempDir()
	s := openStore(t, dir, storetest.Schema)
	row := replica.Row{
		Key: replica.Key{Table: "b", Values: []replica.Value{{Type: replica.Integer, Integer: 5}, {Type: replica.Blob, Bytes: []byte{1}}}},
		Version: replica.Version{Stamp: replica.Stamp{At: 1, Site: 2, N: 3}, Columns: []replica.Column{
			{Name: "z", Value: replica.Value{Type: replica.Text, Bytes: []byte("it's")}}}},
	}
	if err := s.Update(func(tx replica.Tx) error {
		return tx.AddLost(replica.LostRecord{Row: row, Day: 20000, Reason: replica.LostToLaterEdit})
	}); err != nil {
		t.Fatal(err)
	}
	var got []string
	err := each(program(t, dir), func(r *sqlite3.Stmt) error {
		for i := range r.ColumnCount() {
			got = append(got, r.ColumnText(i))
		}
		return nil
	}, `SELECT table_name, key ->> 0, contents ->> 'z', key, reason, date(day * 86400, 'unixepoch') FROM liken_lost`)
	want := `b|5|it's|[5,{"blob":"01"}]|LostToLaterEdit|2024-10-04`
	if strings.Join(got, "|") != want || err != nil {
		t.Errorf("got %q and the error %v, want %q", strings.Join(got, "|"), err, want)
	}
}
