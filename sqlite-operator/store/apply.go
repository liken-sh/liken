package store

import (
	"context"
	"errors"
	"fmt"

	"github.com/ncruces/go-sqlite3"
)

// applySchema changes the tables from the schema that the file records to
// the new one, inside a transaction. A nil schema keeps the recorded one.
// It also puts back what a program removed: a table, an index, or a trigger.
func applySchema(ctx context.Context, c *conn, schema *Schema, proven bool) error {
	has, err := hasCopy(c)
	if err != nil {
		return err
	}
	if !has {
		if schema == nil {
			return errors.New("the copy is new, and it needs a schema")
		}
		if err := c.c.Exec(stateTables); err != nil {
			return err
		}
		if err := c.c.Exec(`INSERT INTO liken_state VALUES (1, 0, 0, 0, 0, 0, 0, 0)`); err != nil {
			return err
		}
		if err := do(c.c, `INSERT INTO liken_copy VALUES (1, ?, '', 0, '')`, int64(format)); err != nil {
			return err
		}
	}
	var old *Schema
	if has {
		if old, err = recordedSchema(ctx, c, schema, proven); err != nil {
			return err
		}
	}
	if schema == nil {
		schema = old
	}
	statements, err := Compare(ctx, old, schema)
	if err != nil {
		return err
	}
	if err := putBack(c, old); err != nil {
		return err
	}
	for _, sql := range statements {
		if err := c.c.Exec(sql); err != nil {
			return fmt.Errorf("running %q: %w", shorten(sql), err)
		}
	}
	if err := verifyTables(c, schema); err != nil {
		return err
	}
	if err := putCapture(c, schema); err != nil {
		return err
	}
	return do(c.c, `UPDATE liken_copy SET schema = ?1 WHERE schema IS NOT ?1`, schema.Text)
}

// storedSchema is the schema that the file records. The copy keeps it even when a rule of this release would refuse it now, because
// the programs use it.
func storedSchema(ctx context.Context, c *conn) (*Schema, error) {
	text := ""
	err := each(c.c, func(row *sqlite3.Stmt) error {
		text = row.ColumnText(0)
		return nil
	}, `SELECT schema FROM liken_copy`)
	if err != nil {
		return nil, err
	}
	s, err := schemaWith(ctx, text, nil)
	if err == nil {
		return s, nil
	}
	return nil, fmt.Errorf("reading the schema that the file records: %w", err)
}

// objects maps the kind and the name of what the file defines to its SQL.
func objects(c *conn) (map[string]string, error) {
	found := map[string]string{}
	return found, each(c.c, func(row *sqlite3.Stmt) error {
		found[row.ColumnText(0)+" "+row.ColumnText(1)] = row.ColumnText(2)
		return nil
	}, `SELECT type, name, sql FROM sqlite_schema`)
}

func putBack(c *conn, old *Schema) error {
	if old == nil {
		return nil
	}
	found, err := objects(c)
	if err != nil {
		return err
	}
	missing := func(kind, name string) bool { _, ok := found[kind+" "+name]; return !ok }
	for _, t := range old.Tables {
		if missing("table", t.Name) {
			if err := c.c.Exec(t.sql); err != nil {
				return fmt.Errorf("making table %q again: %w", t.Name, err)
			}
		}
	}
	for _, i := range old.Indexes {
		if missing("index", i.Name) {
			if err := c.c.Exec(i.sql); err != nil {
				return fmt.Errorf("making index %q again: %w", i.Name, err)
			}
		}
	}
	return nil
}

// verifyTables finds a table that a program altered.
func verifyTables(c *conn, want *Schema) error {
	found, err := objects(c)
	if err != nil {
		return err
	}
	got := &Schema{}
	for _, t := range want.Tables {
		is := Table{Name: t.Name, sql: found["table "+t.Name]}
		if err := inspectTable(c.c, &is); err != nil {
			return err
		}
		got.Tables = append(got.Tables, is)
	}
	return got.matches(want)
}

// putCapture makes the shadow tables, and the triggers that are missing or
// have another text. It changes nothing in a copy that is up to date.
func putCapture(c *conn, schema *Schema) error {
	found, err := objects(c)
	if err != nil {
		return err
	}
	for i := range schema.Tables {
		t := &schema.Tables[i]
		if _, ok := found["table "+shadowName(t.Name)]; !ok {
			if err := c.c.Exec(shadowTable(t)); err != nil {
				return fmt.Errorf("making the shadow of table %q: %w", t.Name, err)
			}
		}
		for _, index := range shadowIndexes(t) {
			if err := putIndex(c, found["index "+index.name], index); err != nil {
				return fmt.Errorf("making an index of the shadow of table %q: %w", t.Name, err)
			}
		}
		for _, trigger := range triggers(t) {
			is := found["trigger "+trigger.name]
			if is == trigger.sql {
				continue
			}
			if is != "" {
				if err := c.c.Exec(`DROP TRIGGER ` + quote(trigger.name)); err != nil {
					return err
				}
			}
			if err := c.c.Exec(trigger.sql); err != nil {
				return fmt.Errorf("making the trigger %q: %w", trigger.name, err)
			}
		}
	}
	return nil
}

// putIndex makes an index of a shadow table that is missing or has another text, as in a file
// of an earlier release.
func putIndex(c *conn, is string, index shadowIndex) error {
	if is == index.sql {
		return nil
	}
	if is != "" {
		if err := c.c.Exec(`DROP INDEX ` + quote(index.name)); err != nil {
			return err
		}
	}
	return c.c.Exec(index.sql)
}
