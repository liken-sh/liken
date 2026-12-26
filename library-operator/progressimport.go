package main

// progressimport.go is the command that moves the progress store into a
// Database (plan 122). It runs in the pod of the recorder, which has both
// stores and records nothing until the Database has the rows
// (progressdatabase.go). It only reads the store in Corrosion.

import (
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"os/signal"
	"slices"
	"syscall"
	"time"
)

const progressImportMode = "progress-import"

const (
	importReadWait    = 2 * time.Minute
	importDurableWait = 10 * time.Minute
)

// progressImport has the two stores. source and database are named as in a
// comparison (readProgressCopy), and store is the same Database for a write.
type progressImport struct {
	source, database string
	store            storeCopy
	out              io.Writer
}

func runProgressImport() {
	stopped, stop := signal.NotifyContext(context.Background(), syscall.SIGTERM, syscall.SIGINT)
	defer stop()
	if err := importHere(stopped, os.Stdout); err != nil {
		fmt.Fprintln(os.Stderr, "not imported:", err)
		os.Exit(1)
	}
}

// importHere takes the two stores from the environment of the container.
func importHere(ctx context.Context, out io.Writer) error {
	dir := os.Getenv(progressDatabaseVariable)
	if dir == "" {
		return errors.New("this container has no Database: set the annotation " + progressDatabaseAnnotation + " on the Catalog first")
	}
	store, err := openStoreFile(ctx, "the Database", dir, "")
	if err != nil {
		return err
	}
	defer store.close()
	return progressImport{source: progressAPIOf(os.Getenv(progressAPIVariable)), database: dir, store: store, out: out}.run(ctx)
}

func progressAPIOf(stated string) string {
	if stated == "" {
		return defaultProgressAPI
	}
	return stated
}

func (i progressImport) run(ctx context.Context) error {
	reading, done := context.WithTimeout(ctx, importReadWait)
	defer done()
	source, err := readProgressCopy(reading, i.source, false)
	if err != nil {
		return fmt.Errorf("reading the store in Corrosion: %w", err)
	}
	switch {
	case !source.corrosion:
		return errors.New("the source is no store of Corrosion")
	case len(source.faults) > 0:
		return errors.New("the store in Corrosion has faults, which progress-compare names")
	case source.awaited > 0:
		return fmt.Errorf("the copy of Corrosion in this pod lacks %s that its agent knows of; wait until it has them, and compare all copies again",
			counted(int(source.awaited), "change"))
	case !source.hasRows("plays"):
		return errors.New("the store in Corrosion has no play")
	}
	// Without this, a copy that is new on this machine looks like an empty
	// Database.
	if _, err := i.store.catchUp(reading); err != nil {
		return fmt.Errorf("the copy of the Database on this machine has not caught up: %w", err)
	}
	held, err := readProgressCopy(reading, i.database, false)
	if err != nil {
		return fmt.Errorf("reading the Database: %w", err)
	}
	switch {
	case !slices.ContainsFunc(progressTables, held.hasRows):
		if _, err = i.store.apply(ctx, source.inserts()); err != nil {
			return err
		}
	case !held.hasRowsOf(source):
		return errors.New("the Database has other rows already, and the import wrote nothing. An import needs a Database without a play. " +
			"To move once more after a way back, make a new Database and name it in the annotation " + progressDatabaseAnnotation)
	case source.sameRows(held):
		fmt.Fprintln(i.out, "the Database has these rows already")
	default:
		// The recorder starts when the rows are there, and adds its own.
		fmt.Fprintln(i.out, "the Database has these rows already, and others that are not in Corrosion")
	}
	for _, shape := range progressShapes {
		count, _ := tableSum(source.tables[shape.table])
		fmt.Fprintf(i.out, "  %-24s %8d rows\n", shape.table, count)
	}
	fmt.Fprintln(i.out, "waiting until the rows are on the other machines")
	// The wait is for everything that the copy holds, so a repeated import that
	// wrote nothing waits for the rows of the first one.
	written, err := i.store.query(ctx, statement{sql: `SELECT 1`}, nil, func([]any) error { return nil })
	if err != nil {
		return err
	}
	waiting, end := context.WithTimeout(ctx, importDurableWait)
	defer end()
	if err := i.store.waitDurable(waiting, written.unchanged(), func(storeRow) bool { return true }); err != nil {
		return fmt.Errorf("the rows are in the copy on this machine, and it is not certain that others have them; run the import again: %w", err)
	}
	fmt.Fprintln(i.out, "imported")
	return nil
}

func (c *progressCopy) hasRows(table string) bool {
	count, _ := tableSum(c.tables[table])
	return count > 0
}

// hasRowsOf says whether the copy has every row of the other with the same
// contents.
func (c *progressCopy) hasRowsOf(other *progressCopy) bool {
	for table, rows := range other.tables {
		for key, row := range rows {
			if held := c.tables[table][key]; row.live && (held == nil || !held.live || held.text != row.text) {
				return false
			}
		}
	}
	return true
}

func (c *progressCopy) sameRows(other *progressCopy) bool {
	return !slices.ContainsFunc(progressTables, func(table string) bool {
		_, mine := tableSum(c.tables[table])
		_, theirs := tableSum(other.tables[table])
		return mine != theirs
	})
}

// inserts are the rows of all tables. The plays go last: a Database with a play
// is one that has everything, and the recorder starts at the first play.
func (c *progressCopy) inserts() []statement {
	var statements []statement
	for _, shape := range slices.Backward(progressShapes) {
		for _, row := range c.tables[shape.table] {
			if row.live {
				statements = append(statements, statement{sql: shape.put(row.text)})
			}
		}
	}
	return statements
}
