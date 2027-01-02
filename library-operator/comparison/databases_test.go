package main

import (
	"database/sql"
	"flag"
	"os"
	"path/filepath"
	"testing"

	"github.com/liken-sh/liken/sqlite-operator/store/storedump"
)

// The tests of the Rust programs make their databases from these files, so
// those have the tables and triggers that the agent of sqlite-operator makes.
// It also checks the rules of sqlite-operator for a schema.
var writeDatabases = flag.Bool("write-databases", false, "write testdata/databases again")

var databases = map[string]string{
	"../schema/catalog.sql":  "../testdata/databases/catalog.sql",
	"../schema/progress.sql": "../testdata/databases/progress.sql",
}

func readFile(t *testing.T, path string) string {
	t.Helper()
	text, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	return string(text)
}

func TestTheRecordedDatabasesHaveTheSchemas(t *testing.T) {
	for schema, path := range databases {
		made, err := storedump.Of(t.Context(), readFile(t, schema))
		if err != nil {
			t.Fatal(err)
		}
		if *writeDatabases {
			if err := os.WriteFile(path, []byte(made), 0o644); err != nil {
				t.Fatal(err)
			}
		}
		if readFile(t, path) != made {
			t.Errorf("%s is not what sqlite-operator makes of the schema: run go test . -run TestTheRecordedDatabases -write-databases in comparison/", path)
		}
	}
}

// sqlite-operator refuses a new column that is NOT NULL with no default, so a
// release with one could not go over an earlier one.
func TestEachColumnThatIsNotNullHasADefault(t *testing.T) {
	for schema := range databases {
		t.Run(filepath.Base(schema), func(t *testing.T) {
			db, err := sql.Open("sqlite", filepath.Join(t.TempDir(), "schema.sqlite"))
			if err != nil {
				t.Fatal(err)
			}
			defer db.Close()
			if _, err := db.Exec(readFile(t, schema)); err != nil {
				t.Fatal(err)
			}
			rows, err := db.Query(`SELECT t.name || '.' || c.name FROM sqlite_schema t, pragma_table_info(t.name) c
				WHERE t.type = 'table' AND c."notnull" AND NOT c.pk AND c.dflt_value IS NULL`)
			if err != nil {
				t.Fatal(err)
			}
			defer rows.Close()
			for rows.Next() {
				var column string
				if err := rows.Scan(&column); err != nil {
					t.Fatal(err)
				}
				t.Errorf("%s is NOT NULL with no default", column)
			}
		})
	}
}
