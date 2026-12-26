// Package store keeps one copy of a database in a SQLite file. It checks
// the schema, writes the triggers that stamp each changed row, implements
// replica.Store, and reports the commits of other processes.
//
// plans/00-design.md describes the tables and the version of a row.
package store

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"strings"
	"time"

	"github.com/ncruces/go-sqlite3"

	"github.com/liken-sh/liken/sqlite-operator/replica"
)

const (
	// MaxSchema is how many bytes the text of a schema can have. The CRD has
	// the same limit. An object of the API server has at most about 1.5 MiB,
	// and a Database has its schema twice.
	MaxSchema = 128 << 10
	// maxSchemaMemory limits the in-memory database that runs the text.
	maxSchemaMemory = 128 << 20
	// schemaDeadline ends the check of a text that is slow on purpose, when
	// the caller has no earlier deadline.
	schemaDeadline = 10 * time.Second
)

// Schema is what a text of CREATE TABLE and CREATE INDEX statements
// defines, as SQLite reads it.
type Schema struct {
	Text    string
	Tables  []Table
	Indexes []Index
}

// Table is one table of a schema.
type Table struct {
	Name string
	// Key has the columns of the primary key, in the order of the key.
	Key []Column
	// Columns has the other columns, in the order of the table.
	Columns      []Column
	WithoutRowID bool
	Strict       bool

	// sql is the statement as SQLite keeps it.
	sql string
	// order has the names of all columns, in the order of the table.
	order []string
}

// Column is one column of a table.
type Column struct {
	Name      string
	Type      string
	NotNull   bool
	Collation string
	// Default is the value that a row has when it says nothing about the
	// column. It is nil when there is none: the column is NOT NULL with no
	// default, or its default is not a constant.
	Default *replica.Value

	defaultSQL string
	hasDefault bool
	affinity   string
}

// Index is one index of a schema that is not part of a table's definition.
type Index struct {
	Name  string
	Table string
	sql   string
	// columns has the names of its columns. An expression has none.
	columns []string
}

func (s *Schema) table(name string) *Table {
	for i := range s.Tables {
		if s.Tables[i].Name == name {
			return &s.Tables[i]
		}
	}
	return nil
}

// ReadSchema runs the text in an empty database in memory, and refuses
// what separated copies cannot keep true. It needs no file, so the
// operator uses it to check a Database.
func ReadSchema(ctx context.Context, text string) (*Schema, error) {
	if len(text) > MaxSchema {
		return nil, fmt.Errorf("the schema has %d bytes, and the most is %d", len(text), MaxSchema)
	}
	return schemaWith(ctx, text, refusals)
}

// schemaWith refuses what refuse lists. Without it, it takes every schema whose
// tables have a key.
func schemaWith(ctx context.Context, text string, refuse func(*sqlite3.Conn, *Schema) ([]string, error)) (_ *Schema, err error) {
	defer func() {
		if ranOut(recover()) {
			err = fmt.Errorf("checking the schema: %w", ErrMemory)
		}
	}()
	ctx, cancel := context.WithTimeout(ctx, schemaDeadline)
	defer cancel()
	c, err := runSchema(ctx, text)
	if err != nil {
		return nil, err
	}
	defer c.Close()

	s, err := inspect(c)
	if err != nil {
		return nil, fmt.Errorf("reading the schema back from SQLite: %w", err)
	}
	s.Text = text
	if len(s.Tables) == 0 {
		return nil, errors.New("the schema defines no table: write at least one CREATE TABLE")
	}
	if refuse == nil {
		refuse = withoutKey
	}
	problems, err := refuse(c, s)
	if err != nil {
		return nil, fmt.Errorf("reading the schema back from SQLite: %w", err)
	}
	if len(problems) > 0 {
		return nil, fmt.Errorf("the schema cannot be replicated: %s", strings.Join(problems, "; "))
	}
	if err := readDefaults(ctx, s); err != nil {
		return nil, fmt.Errorf("reading the defaults of the schema: %w", err)
	}
	return s, nil
}

func withoutKey(_ *sqlite3.Conn, s *Schema) (found []string, _ error) {
	for _, t := range s.Tables {
		if len(t.Key) == 0 {
			found = append(found, fmt.Sprintf("table %q has no primary key", t.Name))
		}
	}
	return found, nil
}

// inspect reads every table and index of a database that a schema made.
func inspect(c *sqlite3.Conn) (*Schema, error) {
	s := &Schema{}
	err := each(c, func(row *sqlite3.Stmt) error {
		s.Tables = append(s.Tables, Table{Name: row.ColumnText(0), sql: row.ColumnText(1)})
		return nil
	}, `SELECT name, sql FROM sqlite_schema WHERE type = 'table' AND name NOT LIKE 'sqlite\_%' ESCAPE '\' ORDER BY rowid`)
	if err != nil {
		return nil, err
	}
	for i := range s.Tables {
		if err := inspectTable(c, &s.Tables[i]); err != nil {
			return nil, fmt.Errorf("table %q: %w", s.Tables[i].Name, err)
		}
	}
	if err := each(c, func(row *sqlite3.Stmt) error {
		s.Indexes = append(s.Indexes, Index{Name: row.ColumnText(0), Table: row.ColumnText(1), sql: row.ColumnText(2)})
		return nil
	}, `SELECT name, tbl_name, sql FROM sqlite_schema WHERE type = 'index' AND sql IS NOT NULL ORDER BY rowid`); err != nil {
		return nil, err
	}
	for i := range s.Indexes {
		index := &s.Indexes[i]
		if err := each(c, func(row *sqlite3.Stmt) error {
			index.columns = append(index.columns, row.ColumnText(0))
			return nil
		}, `SELECT name FROM pragma_index_info(?) WHERE cid >= 0`, index.Name); err != nil {
			return nil, fmt.Errorf("index %q: %w", index.Name, err)
		}
	}
	return s, nil
}

func inspectTable(c *sqlite3.Conn, t *Table) error {
	err := each(c, func(row *sqlite3.Stmt) error {
		t.WithoutRowID, t.Strict = row.ColumnBool(0), row.ColumnBool(1)
		return nil
	}, `SELECT wr, strict FROM pragma_table_list WHERE schema = 'main' AND name = ?`, t.Name)
	if err != nil {
		return err
	}
	type keyed struct {
		place int
		Column
	}
	var key []keyed
	err = each(c, func(row *sqlite3.Stmt) error {
		column := Column{
			Name:       row.ColumnText(0),
			Type:       row.ColumnText(1),
			NotNull:    row.ColumnBool(2),
			hasDefault: row.ColumnType(3) != sqlite3.NULL,
			defaultSQL: row.ColumnText(3),
			affinity:   affinity(row.ColumnText(1), t.Strict),
		}
		var err error
		if _, column.Collation, _, _, _, err = c.TableColumnMetadata("main", t.Name, column.Name); err != nil {
			return err
		}
		t.order = append(t.order, column.Name)
		if place := row.ColumnInt(4); place > 0 {
			key = append(key, keyed{place, column})
		} else {
			t.Columns = append(t.Columns, column)
		}
		return nil
	}, `SELECT name, type, "notnull", dflt_value, pk FROM pragma_table_xinfo(?) ORDER BY cid`, t.Name)
	slices.SortFunc(key, func(a, b keyed) int { return a.place - b.place })
	for _, k := range key {
		t.Key = append(t.Key, k.Column)
	}
	return err
}

// readDefaults asks SQLite for the value of each default. ALTER TABLE ADD
// COLUMN accepts only a constant one, and gives the old rows its value.
func readDefaults(ctx context.Context, s *Schema) error {
	c, err := sqlite3.OpenContext(ctx, ":memory:")
	if err != nil {
		return err
	}
	defer c.Close()
	c.SetInterrupt(ctx)
	for i := range s.Tables {
		for j := range s.Tables[i].Columns {
			column := &s.Tables[i].Columns[j]
			if !column.hasDefault {
				if !column.NotNull {
					column.Default = &replica.Value{}
				}
				continue
			}
			column.Default, err = constant(c, s.Tables[i].Strict, *column)
			if err != nil {
				return fmt.Errorf("table %q, column %q: %w", s.Tables[i].Name, column.Name, err)
			}
		}
	}
	return ctx.Err()
}

func constant(c *sqlite3.Conn, strict bool, column Column) (value *replica.Value, err error) {
	options := ""
	if strict {
		options = " STRICT"
	}
	if err := c.Exec(`BEGIN; CREATE TABLE probe(x INT)` + options + `; INSERT INTO probe VALUES (1)`); err != nil {
		return nil, err
	}
	defer func() { err = errors.Join(err, c.Exec(`ROLLBACK`)) }()
	// The newline ends a comment at the end of the default.
	add := `ALTER TABLE probe ADD COLUMN value ` + column.Type + ` DEFAULT (` + column.defaultSQL + "\n)"
	if err := c.Exec(add); err != nil {
		if errors.Is(err, sqlite3.INTERRUPT) {
			return nil, err
		}
		return nil, nil
	}
	return value, each(c, func(row *sqlite3.Stmt) error {
		v := column.read(row, 0)
		value = &v
		return nil
	}, `SELECT value FROM probe`)
}
