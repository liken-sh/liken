package store

import (
	"context"
	"fmt"
	"strings"

	"github.com/ncruces/go-sqlite3"
)

// runSchema runs the text in memory. An authorizer refuses each statement
// that is not a CREATE TABLE or a CREATE INDEX before it runs, so the text
// can read no file and compute nothing.
func runSchema(ctx context.Context, text string) (_ *sqlite3.Conn, err error) {
	c, err := sqlite3.OpenContext(sqlite3.WithMaxMemory(ctx, maxSchemaMemory), ":memory:")
	if err != nil {
		return nil, fmt.Errorf("opening a database in memory to check the schema: %w", err)
	}
	defer func() {
		if err != nil {
			c.Close()
		}
	}()
	c.SetInterrupt(ctx)
	// Without this, SQLite reads a misspelled "name" as the text 'name', and
	// a library that is stricter then cannot open the database.
	if _, err := c.Config(sqlite3.DBCONFIG_DQS_DDL, false); err != nil {
		return nil, err
	}
	refused := ""
	err = c.SetAuthorizer(func(action sqlite3.AuthorizerActionCode, a, _, schema, _ string) sqlite3.AuthorizerReturnCode {
		why := refusedAction(action, a, schema)
		if why == "" {
			return sqlite3.AUTH_OK
		}
		if refused == "" {
			refused = why
		}
		return sqlite3.AUTH_DENY
	})
	if err != nil {
		return nil, err
	}
	for n, rest := 1, text; strings.TrimSpace(rest) != ""; n++ {
		if err := ctx.Err(); err != nil {
			return nil, fmt.Errorf("checking statement %d of the schema: %w", n, context.Cause(ctx))
		}
		refused = ""
		stmt, tail, err := c.Prepare(rest)
		if err == nil && stmt != nil {
			err = stmt.Exec()
			stmt.Close()
		}
		if refused != "" {
			return nil, fmt.Errorf("statement %d of the schema, %q, has %s: a schema can have only CREATE TABLE and CREATE INDEX", n, shorten(rest), refused)
		}
		if err != nil {
			return nil, fmt.Errorf("running statement %d of the schema, %q: %w", n, shorten(rest), err)
		}
		rest = tail
	}
	return c, c.SetAuthorizer(nil)
}

// shorten gives enough of a statement to find it in the text.
func shorten(sql string) string {
	sql = strings.Join(strings.Fields(sql[:min(len(sql), 400)]), " ")
	if len(sql) <= 60 {
		return sql
	}
	return strings.ToValidUTF8(sql[:60], "") + "..."
}

// refusedAction names what a statement tried, or returns "" for a step of
// CREATE TABLE and CREATE INDEX. SQLite reports the writes that these make
// to its own table of the schema, and refuses such a write from the text.
func refusedAction(action sqlite3.AuthorizerActionCode, a, schema string) string {
	ownTable := schema == "main" && (a == "sqlite_master" || a == "sqlite_schema")
	switch action {
	case sqlite3.AUTH_CREATE_TABLE:
		if a == "sqlite_sequence" {
			return "AUTOINCREMENT, whose numbers two separated nodes both give out; use a random key"
		}
		return ""
	case sqlite3.AUTH_CREATE_INDEX, sqlite3.AUTH_READ, sqlite3.AUTH_FUNCTION, sqlite3.AUTH_REINDEX:
		return ""
	case sqlite3.AUTH_INSERT:
		if ownTable || schema == "temp" && a == "sqlite_temp_master" {
			return "" // CREATE_TEMP_TABLE follows, and has the better message.
		}
		return "an INSERT"
	case sqlite3.AUTH_UPDATE:
		if ownTable {
			return ""
		}
		return "an UPDATE"
	case sqlite3.AUTH_DELETE:
		if ownTable {
			return "a DROP"
		}
		return "a DELETE"
	case sqlite3.AUTH_CREATE_TEMP_TABLE:
		return "a temporary table"
	case sqlite3.AUTH_CREATE_TEMP_INDEX:
		return "a temporary index"
	case sqlite3.AUTH_CREATE_TRIGGER, sqlite3.AUTH_CREATE_TEMP_TRIGGER:
		return "a trigger"
	case sqlite3.AUTH_CREATE_VIEW, sqlite3.AUTH_CREATE_TEMP_VIEW:
		return "a view"
	case sqlite3.AUTH_CREATE_VTABLE:
		return "a virtual table"
	case sqlite3.AUTH_ALTER_TABLE:
		return "an ALTER TABLE; write the new column in the CREATE TABLE instead"
	case sqlite3.AUTH_SELECT, sqlite3.AUTH_RECURSIVE:
		return "a query"
	case sqlite3.AUTH_ATTACH, sqlite3.AUTH_DETACH:
		return "an ATTACH"
	case sqlite3.AUTH_PRAGMA:
		return "a PRAGMA"
	case sqlite3.AUTH_TRANSACTION, sqlite3.AUTH_SAVEPOINT:
		return "a transaction"
	case sqlite3.AUTH_ANALYZE:
		return "an ANALYZE"
	}
	return "a statement of another kind"
}
