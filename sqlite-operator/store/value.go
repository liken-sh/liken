package store

import (
	"math"

	"github.com/ncruces/go-sqlite3"

	"github.com/liken-sh/liken/sqlite-operator/replica"
)

// columnValue reads a column of the present row. SQLite keeps the sign of
// a negative zero, but no comparison and no function of SQL shows it, so a
// trigger cannot see that it changed. Copies treat both zeros as one.
func columnValue(stmt *sqlite3.Stmt, at int) replica.Value {
	switch stmt.ColumnType(at) {
	case sqlite3.INTEGER:
		return replica.Value{Type: replica.Integer, Integer: stmt.ColumnInt64(at)}
	case sqlite3.FLOAT:
		return replica.Value{Type: replica.Real, Real: positiveZero(stmt.ColumnFloat(at))}
	case sqlite3.TEXT:
		return replica.Value{Type: replica.Text, Bytes: append([]byte{}, stmt.ColumnRawText(at)...)}
	case sqlite3.BLOB:
		return replica.Value{Type: replica.Blob, Bytes: append([]byte{}, stmt.ColumnRawBlob(at)...)}
	}
	return replica.Value{}
}

// read reads a value of the column as every copy has it. SQLite turns a real
// zero into an integer in a column of numbers, but keeps a negative zero as
// a real. The copy that merges it would have the integer.
func (c *Column) read(stmt *sqlite3.Stmt, at int) replica.Value {
	v := columnValue(stmt, at)
	if v.Type == replica.Real && v.Real == 0 && (c.affinity == "INTEGER" || c.affinity == "NUMERIC") {
		return replica.Value{Type: replica.Integer}
	}
	return v
}

func bindValue(stmt *sqlite3.Stmt, at int, v replica.Value) error {
	switch v.Type {
	case replica.Integer:
		return stmt.BindInt64(at, v.Integer)
	case replica.Real:
		return stmt.BindFloat(at, positiveZero(v.Real))
	case replica.Text:
		// A nil slice would bind NULL.
		return stmt.BindRawText(at, append([]byte{}, v.Bytes...))
	case replica.Blob:
		return stmt.BindBlob(at, append([]byte{}, v.Bytes...))
	}
	return stmt.BindNull(at)
}

func positiveZero(f float64) float64 {
	if f == 0 {
		return 0
	}
	return f
}

// canonicalKeyValue gives one form to the values that SQLite treats as one
// key. A column with no type accepts 1 and 1.0, and they are the same row,
// so two nodes that write one each must agree on its encoding.
func canonicalKeyValue(v replica.Value) replica.Value {
	if v.Type == replica.Real && v.Real == math.Trunc(v.Real) && v.Real >= math.MinInt64 && v.Real < math.MaxInt64 {
		return replica.Value{Type: replica.Integer, Integer: int64(v.Real)}
	}
	return v
}

func canonicalKey(k replica.Key) replica.Key {
	values := make([]replica.Value, len(k.Values))
	for i, v := range k.Values {
		values[i] = canonicalKeyValue(v)
	}
	return replica.Key{Table: k.Table, Values: values}
}
