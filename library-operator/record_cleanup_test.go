package main

// What these tests prove: the answer in programs/testdata/cleanup is that of
// this program: how many rows each library has in each table before and after
// a sweep of one of them. The rows are in rows.sql beside it, and the program
// in programs/ sweeps the same ones. RECORD=1 writes both.

import (
	"database/sql"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
)

// The library that goes, and libraries whose names are near to its name.
var recordedLibraries = []string{"house/films", "house/films2", "house/film", "house/Films", "house/films/", "house/films ", "other/films", "films", "house/", "", "house/%", "house/_ilms"}

// Parts of a key that SQL or a path could take for something else.
var recordedKeys = []string{"", "a", "A", "it''s", "100%", "_", "Film (1982)/Film.mkv", "caf\u00e9", "cafe\u0301", "東京", "a\nb", "house/films", "-1", "1.0", "x''00''"}

func TestTheRecordedCleanupIsCurrent(t *testing.T) {
	dir := testDatabase(t, catalogSchemaPath)
	db, err := sql.Open("sqlite", filepath.Join(dir, "database.sqlite"))
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	script := cleanupRows(t, db)
	path := filepath.Join("programs", "testdata", "cleanup", "rows.sql")
	if os.Getenv("RECORD") != "" {
		if err := os.WriteFile(path, []byte(script), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	if held, err := os.ReadFile(path); err != nil || string(held) != script {
		t.Fatalf("%s is not what this test makes (%v). RECORD=1 writes it again.", path, err)
	}
	if _, err := db.Exec(script); err != nil {
		t.Fatal(err)
	}
	before := rowsOfEachLibrary(t, db)
	kept := map[string][]string{}
	for _, table := range tablesWithALibrary(t, db) {
		kept[table] = slices.DeleteFunc(rowsAsText(t, db, table), func(row string) bool { return strings.HasPrefix(row, "'house/films',") })
	}
	catalog, agent := databaseCatalog(t, dir)
	agent.Changed()

	sweep := cleanupJob(t, catalog)
	sweep.library = "house/films"
	if err := sweep.runJob(t.Context()); err != nil {
		t.Fatal(err)
	}

	for table, rows := range kept {
		left := rowsAsText(t, db, table)
		if table == "confirmations" {
			left = slices.DeleteFunc(left, func(row string) bool { return strings.HasPrefix(row, "'house/films',") })
		}
		if !slices.Equal(left, rows) {
			t.Errorf("%s does not hold the rows of the other libraries as they were", table)
		}
	}
	keepRecorded(t, "cleanup/rows.json", map[string]any{"before": before, "after": rowsOfEachLibrary(t, db),
		"log": strings.Split(strings.TrimSpace(sweep.log.(*syncLog).String()), "\n")})
}

// The tables of the schema whose rows belong to a library.
func tablesWithALibrary(t *testing.T, db *sql.DB) []string {
	t.Helper()
	rows, err := db.Query(`SELECT name FROM sqlite_master AS held WHERE type = 'table' AND name NOT LIKE 'liken\_%' ESCAPE '\'
		AND EXISTS (SELECT 1 FROM pragma_table_info(held.name) WHERE name = 'library') ORDER BY name`)
	if err != nil {
		t.Fatal(err)
	}
	defer rows.Close()
	var tables []string
	for rows.Next() {
		var table string
		if err := rows.Scan(&table); err != nil {
			t.Fatal(err)
		}
		tables = append(tables, table)
	}
	return tables
}

// Rows of every library in every table, with each part of a key, and more
// files in the library that goes than two batches of a sweep take.
func cleanupRows(t *testing.T, db *sql.DB) string {
	t.Helper()
	var script strings.Builder
	parts := make([]string, len(recordedKeys))
	for at, key := range recordedKeys {
		parts[at] = fmt.Sprintf("(%d, '%s')", at, key)
	}
	libraries := make([]string, len(recordedLibraries))
	for at, library := range recordedLibraries {
		libraries[at] = "('" + library + "')"
	}
	fmt.Fprintf(&script, "CREATE TEMP TABLE parts AS SELECT column1 AS number, column2 AS part FROM (VALUES %s);\n", strings.Join(parts, ", "))
	fmt.Fprintf(&script, "CREATE TEMP TABLE libraries AS SELECT column1 AS library FROM (VALUES %s);\n", strings.Join(libraries, ", "))
	for _, table := range tablesWithALibrary(t, db) {
		rows, err := db.Query("SELECT name, type FROM pragma_table_info(?) WHERE pk > 1 ORDER BY pk", table)
		if err != nil {
			t.Fatal(err)
		}
		columns, values := []string{"library"}, []string{"library"}
		for rows.Next() {
			var name, kind string
			if err := rows.Scan(&name, &kind); err != nil {
				t.Fatal(err)
			}
			value := "part"
			if kind == "INTEGER" {
				value = "number - 3"
			} else if len(columns) > 1 {
				value = "'' || (number % 4)"
			}
			columns, values = append(columns, name), append(values, value)
		}
		rows.Close()
		fmt.Fprintf(&script, "INSERT INTO %s (%s) SELECT %s FROM libraries, parts;\n", table, strings.Join(columns, ", "), strings.Join(values, ", "))
	}
	const many = "WITH RECURSIVE counted(n) AS (SELECT 1 UNION ALL SELECT n + 1 FROM counted WHERE n < 1100) "
	script.WriteString(many + "INSERT INTO files (library, path) SELECT 'house/films', 'many/' || n FROM counted;\n")
	script.WriteString(many + "INSERT INTO streams (library, path, ordinal) SELECT 'house/films', 'many/' || n, n % 3 FROM counted;\n")
	script.WriteString(many + "INSERT INTO movies (library, id) SELECT 'house/films2', 'many:' || n FROM counted;\n")
	script.WriteString("DROP TABLE parts;\nDROP TABLE libraries;\n")
	return script.String()
}

func rowsOfEachLibrary(t *testing.T, db *sql.DB) map[string]map[string]int {
	t.Helper()
	counts := map[string]map[string]int{}
	for _, table := range tablesWithALibrary(t, db) {
		counts[table] = map[string]int{}
		rows, err := db.Query("SELECT library, count(*) FROM " + table + " GROUP BY library")
		if err != nil {
			t.Fatal(err)
		}
		for rows.Next() {
			var library string
			var count int
			if err := rows.Scan(&library, &count); err != nil {
				t.Fatal(err)
			}
			counts[table][library] = count
		}
		rows.Close()
	}
	return counts
}
