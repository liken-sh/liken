package main

import (
	"database/sql"
	"path/filepath"
	"testing"
)

func TestEarlyRows(t *testing.T) {
	path := filepath.Join(t.TempDir(), "database.sqlite")
	db, err := sql.Open("sqlite", "file:"+path)
	must(t, err)
	defer db.Close()
	_, err = db.Exec(`CREATE TABLE liken_sync_edits(id TEXT PRIMARY KEY, liken_sealed INTEGER);
 INSERT INTO liken_sync_edits VALUES('early-1',0),('early-2',1),('early-3',0),('hot-1',0)`)
	must(t, err)
	rows, unsealed, err := earlyRows(path)
	must(t, err)
	if rows != 3 || unsealed != 2 {
		t.Fatal(rows, unsealed)
	}
}
