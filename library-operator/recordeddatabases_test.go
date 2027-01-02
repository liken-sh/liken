package main

import (
	goflag "flag"
	"os"
	"testing"

	"github.com/liken-sh/liken/sqlite-operator/store/storedump"
)

// The tests of the Rust programs make their databases from these files, so
// those have the tables and triggers that the agent of sqlite-operator makes.
var writeDatabases = goflag.Bool("write-databases", false, "write testdata/databases again")

func TestTheRecordedDatabasesHaveTheSchemas(t *testing.T) {
	for path, schema := range map[string]string{
		"testdata/databases/catalog.sql":  catalogSchema,
		"testdata/databases/progress.sql": progressSchema,
	} {
		made, err := storedump.Of(t.Context(), schema)
		if err != nil {
			t.Fatal(err)
		}
		if *writeDatabases {
			if err := os.WriteFile(path, []byte(made), 0o644); err != nil {
				t.Fatal(err)
			}
		}
		recorded, err := os.ReadFile(path)
		if err != nil {
			t.Fatal(err)
		}
		if string(recorded) != made {
			t.Errorf("%s is not what sqlite-operator makes of the schema: run go test . -run TestTheRecordedDatabases -write-databases", path)
		}
	}
}
