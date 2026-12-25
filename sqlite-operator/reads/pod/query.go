package pod

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"strings"

	"github.com/ncruces/go-sqlite3"

	"github.com/liken-sh/liken/sqlite-operator/reads"
	"github.com/liken-sh/liken/sqlite-operator/store"
)

// queryMemory limits what one statement can use, because the pod shares the
// memory of the node with the programs. A large sort is the usual reason to
// reach it: the root of the pod is read-only, so SQLite sorts in memory.
const queryMemory = 256 << 20

func query(ctx context.Context, dir, sql string, out io.Writer) (err error) {
	defer func() {
		// The driver panics when SQLite gets no memory, with a value that it
		// does not export. The process ends after this, so nothing closes the
		// connection.
		if p := recover(); p != nil {
			if text, ok := p.(error); !ok || text.Error() != "sqlite3: out of memory" {
				panic(p)
			}
			err = fmt.Errorf("the statement needs more than %d MiB of memory. Read fewer rows, or sort by an index", queryMemory>>20)
		}
	}()
	c, err := open(ctx, dir)
	if err != nil {
		return err
	}
	defer c.Close()
	stmt, err := only(c, sql)
	if err != nil {
		return err
	}
	defer stmt.Close()
	return rows(stmt, out)
}

// open gives a connection that can only read. The file is opened read-only, so
// the kernel refuses a write to it for root too. The log and the shared memory
// are not, because a reader marks its place there, so the authorizer refuses
// every statement that could reach them.
func open(ctx context.Context, dir string) (*sqlite3.Conn, error) {
	c, err := store.OpenReadOnly(sqlite3.WithMaxMemory(ctx, queryMemory), dir)
	if err != nil {
		return nil, notReady(err)
	}
	if err := configure(c); err != nil {
		return nil, errors.Join(fmt.Errorf("opening the copy: %w", err), c.Close())
	}
	return c, nil
}

func configure(c *sqlite3.Conn) error {
	if err := c.Exec(`PRAGMA busy_timeout = 10000; PRAGMA temp_store = MEMORY`); err != nil {
		return err
	}
	return c.SetAuthorizer(func(action sqlite3.AuthorizerActionCode, name, value, _, _ string) sqlite3.AuthorizerReturnCode {
		switch action {
		case sqlite3.AUTH_SELECT, sqlite3.AUTH_READ, sqlite3.AUTH_FUNCTION, sqlite3.AUTH_RECURSIVE:
			return sqlite3.AUTH_OK
		case sqlite3.AUTH_PRAGMA:
			if takesValue, known := pragmas[strings.ToLower(name)]; known && (takesValue || value == "") {
				return sqlite3.AUTH_OK
			}
		}
		return sqlite3.AUTH_DENY
	})
}

// pragmas has those that only read, and whether they can have a value.
// Without one, the others give a setting, and with one they would change it.
var pragmas = map[string]bool{
	"table_info": true, "table_xinfo": true, "table_list": true,
	"index_list": true, "index_info": true, "index_xinfo": true,
	"foreign_key_list": true, "foreign_key_check": true,
	"integrity_check": true, "quick_check": true,

	"application_id": false, "auto_vacuum": false, "collation_list": false,
	"compile_options": false, "data_version": false, "encoding": false,
	"freelist_count": false, "function_list": false,
	"module_list": false, "page_count": false, "page_size": false,
	"pragma_list": false, "schema_version": false, "user_version": false,
}

// only gives the one statement of the text.
func only(c *sqlite3.Conn, sql string) (*sqlite3.Stmt, error) {
	stmt, rest, err := prepare(c, sql)
	if err != nil {
		return nil, err
	}
	if stmt == nil {
		return nil, errors.New("the SQL has no statement")
	}
	// What follows can be a comment.
	second, _, err := prepare(c, rest)
	if second != nil {
		second.Close()
	}
	if second != nil || err != nil {
		stmt.Close()
		return nil, errors.New("the SQL has more than one statement")
	}
	// VACUUM INTO writes another file, and the authorizer does not see it.
	if !stmt.ReadOnly() {
		stmt.Close()
		return nil, errNotARead
	}
	return stmt, nil
}

var errNotARead = errors.New("only a statement that reads can run here, such as SELECT or PRAGMA table_info(<table>)")

// prepare gives no statement for a text of blanks and comments.
func prepare(c *sqlite3.Conn, sql string) (*sqlite3.Stmt, string, error) {
	// The driver drops what follows an empty statement.
	stmt, rest, err := c.Prepare(strings.TrimLeft(sql, "; \t\r\n"))
	if errors.Is(err, sqlite3.AUTH) {
		return nil, "", errNotARead
	}
	if err != nil {
		return nil, "", fmt.Errorf("reading the SQL: %w", err)
	}
	return stmt, rest, nil
}

func rows(stmt *sqlite3.Stmt, out io.Writer) error {
	columns := make([]string, stmt.ColumnCount())
	for i := range columns {
		columns[i] = stmt.ColumnName(i)
	}
	if err := send(out, reads.Line{Columns: columns}); err != nil {
		return err
	}
	var end reads.End
	row := make([]json.RawMessage, len(columns))
	for ; stmt.Step(); end.Rows++ {
		for i := range row {
			row[i] = reads.Value(value(stmt, i))
		}
		if err := send(out, reads.Line{Row: row}); err != nil {
			return err
		}
	}
	if err := stmt.Err(); err != nil {
		return fmt.Errorf("running the statement: %w", err)
	}
	return send(out, reads.Line{End: &end})
}

func value(stmt *sqlite3.Stmt, i int) any {
	switch stmt.ColumnType(i) {
	case sqlite3.INTEGER:
		return stmt.ColumnInt64(i)
	case sqlite3.FLOAT:
		return stmt.ColumnFloat(i)
	case sqlite3.TEXT:
		return stmt.ColumnText(i)
	case sqlite3.BLOB:
		return stmt.ColumnBlob(i, []byte{})
	}
	return nil
}
