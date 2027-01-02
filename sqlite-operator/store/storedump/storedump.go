// Package storedump writes the SQL that makes a copy as the store makes it,
// with its tables and triggers. The tests of programs in other languages make
// their databases from this text, so they write what a real agent reads.
package storedump

import (
	"context"
	"database/sql"
	"fmt"
	"os"
	"path/filepath"
	"strings"

	_ "modernc.org/sqlite" // the driver

	"github.com/liken-sh/liken/sqlite-operator/store"
)

// fixed has the columns that differ from one copy to the next. Site needs more
// bits than a JSON number has, as a real one does.
var fixed = map[string]string{
	"site":  "5077331094372291473",
	"boot":  "'00000000-0000-4000-8000-000000000001'",
	"inode": "0",
}

// Of makes an empty copy with this schema, and returns the SQL of it.
func Of(ctx context.Context, schema string) (string, error) {
	read, err := store.ReadSchema(ctx, schema)
	if err != nil {
		return "", err
	}
	dir, err := os.MkdirTemp("", "storedump-")
	if err != nil {
		return "", err
	}
	defer os.RemoveAll(dir)
	made, err := store.Open(ctx, store.Options{Dir: dir, Schema: read, BootID: strings.Trim(fixed["boot"], "'")})
	if err != nil {
		return "", err
	}
	if err := made.Close(); err != nil {
		return "", err
	}
	db, err := sql.Open("sqlite", filepath.Join(dir, store.FileName))
	if err != nil {
		return "", err
	}
	defer db.Close()
	return dump(ctx, db)
}

func dump(ctx context.Context, db *sql.DB) (string, error) {
	var out strings.Builder
	out.WriteString("-- What sqlite-operator makes of a schema. A test of the repository writes this file.\n")
	for _, pragma := range []string{"page_size", "journal_mode"} {
		value, err := texts(ctx, db, "PRAGMA "+pragma)
		if err != nil {
			return "", err
		}
		fmt.Fprintf(&out, "PRAGMA %s = %s;\n", pragma, value[0])
	}
	made, err := texts(ctx, db, "SELECT sql FROM sqlite_schema WHERE sql IS NOT NULL ORDER BY rowid")
	if err != nil {
		return "", err
	}
	for _, statement := range made {
		out.WriteString(statement + ";\n")
	}
	tables, err := texts(ctx, db, "SELECT name FROM sqlite_schema WHERE type = 'table' ORDER BY rowid")
	if err != nil {
		return "", err
	}
	for _, table := range tables {
		rows, err := insertions(ctx, db, table)
		if err != nil {
			return "", err
		}
		out.WriteString(rows)
	}
	return out.String(), nil
}

func insertions(ctx context.Context, db *sql.DB, table string) (string, error) {
	columns, err := texts(ctx, db, "SELECT name FROM pragma_table_info(?)", table)
	if err != nil {
		return "", err
	}
	quoted := make([]string, len(columns))
	for at, column := range columns {
		quoted[at] = `quote("` + column + `")`
		if value, held := fixed[column]; held {
			quoted[at] = "'" + strings.ReplaceAll(value, "'", "''") + "'"
		}
	}
	rows, err := texts(ctx, db, `SELECT `+strings.Join(quoted, ` || ', ' || `)+` FROM "`+table+`"`)
	if err != nil {
		return "", err
	}
	var out strings.Builder
	for _, row := range rows {
		fmt.Fprintf(&out, "INSERT INTO %s (%s) VALUES (%s);\n", table, strings.Join(columns, ", "), row)
	}
	return out.String(), nil
}

// texts returns the one column of a query.
func texts(ctx context.Context, db *sql.DB, query string, args ...any) ([]string, error) {
	rows, err := db.QueryContext(ctx, query, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var found []string
	for rows.Next() {
		var text string
		if err := rows.Scan(&text); err != nil {
			return nil, err
		}
		found = append(found, text)
	}
	return found, rows.Err()
}
