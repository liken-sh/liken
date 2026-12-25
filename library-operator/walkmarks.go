package main

// walkmarks.go is where the marks of a walk live (prune.go).
//
// In a Corrosion agent's file they are a table that does not gossip. The file
// of sqlite-operator can have no such table, because its schema is that of the
// Database, and every library of the machine writes it. So a Job that walks
// keeps its marks in a file of its own, on an emptyDir that ends with the
// pod, and its reads of the catalog attach that file.

import (
	"context"
	"fmt"
	"os"
)

// markStore keeps the table seen.
type markStore interface {
	apply(ctx context.Context, statements []statement) (writeMade, error)
}

// walkMarks is a markStore in a SQLite file that only the containers of one
// pod use.
type walkMarks struct{ writer *fileWriter }

// openWalkMarks makes the file at path if there is none. Several containers
// of the pod can do that at the same time.
//
// Nobody needs the marks after a crash of the machine, because the pod is
// gone then too. So no write waits for the disk.
func openWalkMarks(path string) (*walkMarks, error) {
	made, err := os.OpenFile(path, os.O_CREATE|os.O_WRONLY, 0o600)
	if err != nil {
		return nil, fmt.Errorf("making the file of the walk's marks: %w", err)
	}
	made.Close()
	return &walkMarks{writer: newFileWriter(path, `journal_mode(WAL)`, `synchronous(OFF)`)}, nil
}

func (m *walkMarks) apply(ctx context.Context, statements []statement) (writeMade, error) {
	var made writeMade
	err := m.writer.transact(ctx, func(run runner) error {
		var err error
		made.applied, err = run.all(ctx, statements)
		return err
	})
	if err != nil {
		return writeMade{}, fmt.Errorf("writing the walk's marks: %w", err)
	}
	return made, nil
}

// openCatalogFile is the catalog in the volume of a Database at dir. marks is
// the path of the file for the marks of a walk, and is empty for a program
// that does not walk. The caller calls the function that it returns when it
// is done with the catalog.
func openCatalogFile(ctx context.Context, dir, marks string) (*Catalog, func(), error) {
	catalog := &Catalog{}
	end := func() {}
	if marks != "" {
		file, err := openWalkMarks(marks)
		if err != nil {
			return nil, nil, err
		}
		catalog.marks, end = file, file.writer.close
		if err := catalog.ensureSeen(ctx); err != nil {
			end()
			return nil, nil, err
		}
	}
	store, err := openStoreFile(ctx, "catalog", dir, marks)
	if err != nil {
		end()
		return nil, nil, err
	}
	catalog.copy = store
	return catalog, func() { store.close(); end() }, nil
}
