package store

import (
	"context"
	"errors"
	"fmt"
	"math"
	"strings"

	"github.com/ncruces/go-sqlite3"
)

// errContradiction means that two places of the file do not fit together. A
// program can write such a file, and SQLite reads it without an error, so it is
// no proof of damage. A refill could lose edits that no peer has. Open repairs the
// file in place when the check of the whole file finds nothing.
var errContradiction = errors.New("the tables of the agent contradict each other, and the next start of the copy repairs them")

var errNoState = fmt.Errorf("%w: the row of liken_state is missing", errContradiction)

// lastNumber is the highest counter of a row.
func (tx *tx) lastNumber() (last int64, err error) {
	for name := range tx.tables {
		if err := tx.conn.each(func(row *sqlite3.Stmt) error {
			last = max(last, row.ColumnInt64(0))
			return nil
		}, `SELECT max(liken_seq) FROM `+quote(shadowName(name))); err != nil {
			return 0, err
		}
	}
	return last, nil
}

// edits adds the numbers of edits of the rows with a counter over after, through
// the last one, as the indexes of the counter have them.
func (tx *tx) edits(after, through int64) (all int64, err error) {
	for name, t := range tx.tables {
		if err := tx.conn.each(func(row *sqlite3.Stmt) error {
			all += row.ColumnInt64(0)
			return nil
		}, t.edits, after, through); err != nil {
			return 0, fmt.Errorf("counting the edits of table %q: %w", name, err)
		}
	}
	return all, nil
}

// checkEdits finds a row that the index of the counter hides. Without it, the
// agent would send the counter without the edit, and call an edit durable that no
// other copy has. Every edit after sealed_through is in the count of its row, so
// the counts add up to the counter. An earlier row does not need this, because a
// comparison finds it without that index.
func (tx *tx) checkEdits() error {
	var stamps, through, sealed int64
	if err := tx.conn.each(func(row *sqlite3.Stmt) error {
		stamps, through, sealed = row.ColumnInt64(0), row.ColumnInt64(1), row.ColumnInt64(2)
		return nil
	}, `SELECT stamps, sealed_through, sealed_edits FROM liken_state`); err != nil {
		return err
	}
	found, err := tx.edits(through, math.MaxInt64)
	if err == nil && found != stamps-sealed {
		err = fmt.Errorf("%w: the index of the counter has %d edits after %d, and there were %d", errContradiction, found, through, stamps-sealed)
	}
	return err
}

// moveSealed comes before each change of sealed_through. It reads only the rows
// that the new place passes, so a seal of many rows in batches stays fast. A
// hidden row stays missing from the sum.
func (tx *tx) moveSealed(to int64) error {
	return tx.conn.each(func(row *sqlite3.Stmt) error {
		from := row.ColumnInt64(0)
		passed, err := tx.edits(min(from, to), max(from, to))
		if err != nil || passed == 0 {
			return err
		}
		if to < from {
			passed = -passed
		}
		return tx.conn.exec(`UPDATE liken_state SET sealed_edits = sealed_edits + ?`, passed)
	}, `SELECT sealed_through FROM liken_state`)
}

// checkCounter finds a counter that is lower than that of a row, because the next
// edits would use numbers a second time, and a row that an index hides. Programs
// can write while the agent starts, so everything has to come from one snapshot.
func (tx *tx) checkCounter() error {
	state, err := tx.State()
	if err != nil {
		return err
	}
	last, err := tx.lastNumber()
	if err != nil {
		return err
	}
	if state.Seq < last {
		return fmt.Errorf("%w: the change counter is %d, and a row has %d", errContradiction, state.Seq, last)
	}
	return tx.checkEdits()
}

// repairCounter builds the indexes again and makes a counter that is above every
// row. Two edits could have used one number, and the rows with no checksum could
// be the later ones, so each of those gets a new number. Everything counts as
// unsent, and the copy no longer says that it is whole. It needs a new site, because the present one could have used a
// number twice too.
func (tx *tx) repairCounter(recorded int64) error {
	var site, seq int64
	if err := tx.conn.each(func(row *sqlite3.Stmt) error {
		site, seq = row.ColumnInt64(0), row.ColumnInt64(1)
		return nil
	}, `SELECT site, seq FROM liken_state`); err != nil {
		return err
	}
	if err := rebuildShadowIndexes(tx.conn); err != nil {
		return err
	}
	last, err := tx.lastNumber()
	if err != nil {
		return err
	}
	seq = max(last, seq, recorded)
	for name, t := range tx.tables {
		// One statement would read the index while it writes to it.
		shadow := quote(shadowName(name))
		if err := tx.conn.exec(`CREATE TEMP TABLE liken_again AS SELECT ` + keyList(t.Table, "") + `, row_number() OVER (ORDER BY liken_seq) AS liken_i FROM ` + shadow + ` WHERE liken_sealed = 0`); err != nil {
			return err
		}
		if err := tx.conn.exec(`UPDATE `+shadow+` AS s SET liken_seq = ? + n.liken_i FROM temp.liken_again AS n WHERE `+keyEquals(t.Table, "s.", "n."), seq); err != nil {
			return err
		}
		seq += tx.conn.c.Changes()
		if err := tx.conn.exec(`DROP TABLE temp.liken_again`); err != nil {
			return err
		}
	}
	all, err := tx.edits(0, math.MaxInt64)
	if err != nil {
		return err
	}
	if err := tx.conn.exec(`DELETE FROM liken_state`); err != nil {
		return err
	}
	if err := tx.conn.exec(`INSERT INTO liken_state(id, site, seq, sealed_through, held_through, stamps, sealed_edits, whole) VALUES (1, ?1, ?2, 0, 0, ?2, ?2 - ?3, 0)`, site, seq, all); err != nil {
		return err
	}
	return tx.checkCounter()
}

func rebuildShadowIndexes(c *conn) error {
	var shadows []string
	if err := each(c.c, func(row *sqlite3.Stmt) error {
		shadows = append(shadows, row.ColumnText(0))
		return nil
	}, `SELECT name FROM sqlite_schema WHERE type = 'table' AND substr(name, 1, 11) = 'liken_sync_'`); err != nil {
		return err
	}
	for _, shadow := range shadows {
		if err := rebuildIndexes(c, shadow); err != nil {
			return err
		}
	}
	return nil
}

// rebuildIndexes makes the indexes of a table from its rows. When SQLite cannot
// do that, or still finds a fault, the table itself is damaged.
func rebuildIndexes(c *conn, table string) error {
	if err := c.exec(`REINDEX ` + quote(table)); err != nil {
		if errors.Is(err, sqlite3.CONSTRAINT) {
			return fmt.Errorf("%w: two rows of %q have one key: %w", ErrDamaged, table, err)
		}
		return fmt.Errorf("building the indexes of %q again: %w", table, err)
	}
	return findDamage(c, `PRAGMA integrity_check(`+quote(table)+`)`)
}

// recordedSchema is the schema that the file records, and nil in a new file. The
// text can be unreadable or another one than that of the tables. Then the tables
// themselves have the schema. proven is whether a check found the file healthy.
func recordedSchema(ctx context.Context, c *conn, accepted *Schema, proven bool) (*Schema, error) {
	old, err := storedSchema(ctx, c)
	if errors.Is(err, context.Canceled) || errors.Is(err, context.DeadlineExceeded) || errors.Is(err, ErrMemory) || errors.Is(err, sqlite3.INTERRUPT) {
		return nil, err
	}
	if err == nil {
		if accepted != nil && verifyTables(c, old) != nil && verifyTables(c, accepted) == nil {
			return accepted, nil
		}
		return old, nil
	}
	if !proven {
		return nil, fmt.Errorf("%w: %w", errContradiction, err)
	}
	made, failed := schemaOfTables(ctx, c, accepted == nil)
	if failed != nil {
		return nil, fmt.Errorf("%w, and the tables do not give it either: %w", err, failed)
	}
	return made, nil
}

// schemaOfTables reads the definitions of the tables that have a shadow. With no
// accepted schema to compare them with, the triggers have to fit too, because a
// program could have altered a table.
func schemaOfTables(ctx context.Context, c *conn, strict bool) (*Schema, error) {
	const prefix = "liken_sync_"
	var parts []string
	if err := each(c.c, func(row *sqlite3.Stmt) error {
		parts = append(parts, row.ColumnText(0))
		return nil
	}, `SELECT sql FROM sqlite_schema WHERE sql IS NOT NULL AND type IN ('table', 'index') AND tbl_name IN
		(SELECT substr(name, 12) FROM sqlite_schema WHERE type = 'table' AND substr(name, 1, 11) = '`+prefix+`')
		ORDER BY type DESC, rowid`); err != nil {
		return nil, err
	}
	schema, err := schemaWith(ctx, strings.Join(parts, ";\n"), nil)
	if err != nil {
		return nil, err
	}
	if !strict {
		return schema, nil
	}
	found, err := objects(c)
	if err != nil {
		return nil, err
	}
	for name := range found {
		if table, ok := strings.CutPrefix(name, "table "+prefix); ok && schema.table(table) == nil {
			return nil, fmt.Errorf("table %q is missing", table)
		}
	}
	for i := range schema.Tables {
		for _, trigger := range triggers(&schema.Tables[i]) {
			if found["trigger "+trigger.name] != trigger.sql {
				return nil, fmt.Errorf("the trigger %q is not the one of its table", trigger.name)
			}
		}
	}
	return schema, nil
}
