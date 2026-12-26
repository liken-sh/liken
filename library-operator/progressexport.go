package main

// progressexport.go is for the way back from a Database to Corrosion (plan 122).
// It prints what was recorded since the move, as a body for the write API of an
// agent of Corrosion. It writes nothing.

import (
	"context"
	"errors"
	"fmt"
	"io"
	"maps"
	"os"
	"os/signal"
	"slices"
	"strings"
	"syscall"
)

const progressExportMode = "progress-export"

func runProgressExport() {
	stopped, stop := signal.NotifyContext(context.Background(), syscall.SIGTERM, syscall.SIGINT)
	defer stop()
	if err := exportHere(stopped, os.Stdout, os.Stderr); err != nil {
		fmt.Fprintln(os.Stderr, "no export:", err)
		os.Exit(1)
	}
}

// exportHere takes the two stores from the environment of the container.
func exportHere(ctx context.Context, out, notes io.Writer) error {
	dir := os.Getenv(progressDatabaseVariable)
	if dir == "" {
		return errors.New("this container has no Database: the Catalog must have the annotation " + progressDatabaseAnnotation +
			" until the rows are in Corrosion")
	}
	store, err := openStoreFile(ctx, "the Database", dir, "")
	if err != nil {
		return err
	}
	defer store.close()
	return progressExport(ctx, progressAPIOf(os.Getenv(progressAPIVariable)), dir, store, out, notes)
}

// progressExport prints the writes that make the store in Corrosion equal to
// the Database in dir, which store has open.
func progressExport(ctx context.Context, corrosion, dir string, store storeCopy, out, notes io.Writer) error {
	ctx, done := context.WithTimeout(ctx, importReadWait)
	defer done()
	if _, err := store.catchUp(ctx); err != nil {
		return fmt.Errorf("the copy of the Database on this machine has not caught up: %w", err)
	}
	target, err := readProgressCopy(ctx, corrosion, false)
	if err != nil {
		return fmt.Errorf("reading the store in Corrosion: %w", err)
	}
	source, err := readProgressCopy(ctx, dir, false)
	if err != nil {
		return fmt.Errorf("reading the Database: %w", err)
	}
	if !target.corrosion || len(target.faults)+len(source.faults) > 0 {
		return errors.New("one of the stores has a fault, which progress-compare names")
	}
	var writes []lackedCell
	for _, shape := range progressShapes {
		held, wanted := target.tables[shape.table], source.tables[shape.table]
		deleted, err := shape.deletedKeys(ctx, store)
		if err != nil {
			return err
		}
		puts, drops := 0, 0
		for _, key := range slices.Sorted(maps.Keys(wanted)) {
			if row := held[key]; row == nil || !row.live || row.text != wanted[key].text {
				puts++
				writes = append(writes, lackedCell{sql: shape.put(wanted[key].text)})
			}
		}
		for _, key := range deleted {
			// A row that the Database merely does not have is no reason to delete
			// it in Corrosion.
			if row := held[key]; row != nil && row.live && wanted[key] == nil {
				drops++
				writes = append(writes, lackedCell{sql: shape.remove(key)})
			}
		}
		fmt.Fprintf(notes, "  %-24s %s to write, %d to delete\n", shape.table, counted(puts, "row"), drops)
	}
	if printStatements(writes, out, notes) != copiesEqual {
		return errors.New("the list is not whole")
	}
	return nil
}

// deletedKeys are the keys of the rows that somebody deleted in the Database.
func (s progressShape) deletedKeys(ctx context.Context, store storeCopy) ([]string, error) {
	var keys []string
	_, err := store.query(ctx, statement{sql: `SELECT ` + s.keyText("d") + ` FROM liken_sync_` + s.table + ` AS d WHERE d.liken_dead ORDER BY 1`},
		nil, func(cells []any) error {
			texts, err := cellTexts(cells, 1)
			keys = append(keys, texts...)
			return err
		})
	return keys, err
}

// remove is SQL that deletes the row with a key of keyText.
func (s progressShape) remove(key string) string {
	var parts []string
	values := strings.Split(key, "\x1f")
	for _, column := range s.columns {
		if column.key {
			parts = append(parts, column.name+" = "+values[len(parts)])
		}
	}
	return `DELETE FROM ` + s.table + ` WHERE ` + strings.Join(parts, " AND ")
}
