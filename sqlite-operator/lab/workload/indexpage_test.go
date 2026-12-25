package main

import (
	"database/sql"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestADamagedIndexKeyIsFoundOnlyByACheck(t *testing.T) {
	path := filepath.Join(t.TempDir(), "database.sqlite")
	run := func(statement string, args ...any) {
		t.Helper()
		db, err := sql.Open("sqlite", path)
		if err != nil {
			t.Fatal(err)
		}
		defer db.Close()
		if _, err := db.Exec(statement, args...); err != nil {
			t.Fatal(err)
		}
	}
	run("CREATE TABLE edits (id TEXT NOT NULL PRIMARY KEY, value TEXT NOT NULL)")
	run("INSERT INTO edits WITH RECURSIVE n(i) AS (SELECT 1 UNION ALL SELECT i+1 FROM n WHERE i<2000) SELECT printf('node-1-%d',i),'x' FROM n")
	run("INSERT INTO edits VALUES ('marker','whole')")

	at, err := indexOffset(path, "sqlite_autoindex_edits_1", "marker")
	if err != nil {
		t.Fatal(err)
	}
	data, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	data[at] ^= 1
	if err := os.WriteFile(path, data, 0o600); err != nil {
		t.Fatal(err)
	}

	db, err := sql.Open("sqlite", path)
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	var value, finding string
	if err := db.QueryRow("SELECT value FROM edits NOT INDEXED WHERE id='marker'").Scan(&value); err != nil {
		t.Fatal(err)
	}
	if err := db.QueryRow("PRAGMA integrity_check(edits)").Scan(&finding); err != nil {
		t.Fatal(err)
	}
	if got := fmt.Sprint(value, " ", finding); !strings.HasPrefix(got, "whole ") || !strings.Contains(got, "missing from index") {
		t.Fatalf("got %s", got)
	}
}
