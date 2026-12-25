package store

import (
	"cmp"
	"fmt"
	"strings"

	"github.com/ncruces/go-sqlite3"
)

// quote writes a name so that SQL reads it as an identifier. SQLite
// accepts any character in one except NUL, which no name can have.
func quote(name string) string {
	return `"` + strings.ReplaceAll(name, `"`, `""`) + `"`
}

// each runs one statement and calls row for each row of its result.
func each(c *sqlite3.Conn, row func(*sqlite3.Stmt) error, sql string, args ...any) error {
	stmt, err := prepare(c, sql, 0)
	if err != nil {
		return err
	}
	err = run(stmt, row, args...)
	stmt.Close()
	return err
}

// prepare also reads the list of the tables when the connection does not have it.
func prepare(c *sqlite3.Conn, sql string, flags sqlite3.PrepareFlag) (*sqlite3.Stmt, error) {
	var stmt *sqlite3.Stmt
	err := loading(c, func() (err error) {
		stmt, _, err = c.PrepareFlags(sql, flags)
		return err
	})
	return stmt, err
}

// script runs statements that need next to no work besides the list of the tables.
func script(c *sqlite3.Conn, sql string) error {
	return loading(c, func() error { return c.Exec(sql) })
}

// do runs one statement that has no result.
func do(c *sqlite3.Conn, sql string, args ...any) error {
	return each(c, nil, sql, args...)
}

// run binds args, steps through stmt, and resets it for the next use. It has no
// defer, because of conn.guard.
func run(stmt *sqlite3.Stmt, row func(*sqlite3.Stmt) error, args ...any) error {
	outer := begin(stmt.Conn())
	err := steps(stmt, row, args)
	err = cmp.Or(err, stmt.Reset()) // Reset repeats the error of the last step.
	return end(stmt.Conn(), outer, err)
}

func steps(stmt *sqlite3.Stmt, row func(*sqlite3.Stmt) error, args []any) error {
	for i, a := range args {
		if err := bind(stmt, i+1, a); err != nil {
			return err
		}
	}
	for stmt.Step() {
		if err := row(stmt); err != nil {
			return err
		}
	}
	return stmt.Err()
}

func bind(stmt *sqlite3.Stmt, at int, a any) error {
	switch a := a.(type) {
	case int64:
		return stmt.BindInt64(at, a)
	case string:
		return stmt.BindText(at, a)
	case []byte:
		return stmt.BindBlob(at, a)
	case bool:
		return stmt.BindBool(at, a)
	}
	return fmt.Errorf("binding parameter %d of %q: no rule for the type %T", at, stmt.SQL(), a)
}
