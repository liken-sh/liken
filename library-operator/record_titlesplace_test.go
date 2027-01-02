package main

// What this test proves: the results in programs/testdata/titles-place are
// those of this program. The program in programs/ has to give the same ones,
// and its own tests read the files. RECORD=1 writes them.

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"testing/synctest"
)

func TestTheRecordedPlacingsAreCurrent(t *testing.T) {
	type answer struct {
		// The message on the bus, and the rows after the run.
		Published json.RawMessage `json:"published"`
		Marks     []string        `json:"marks"`
		Runs      []string        `json:"runs"`
	}
	read := func(name string) string {
		held, err := os.ReadFile(filepath.Join("programs", "testdata", "titles-place", name))
		if err != nil {
			t.Fatal(err)
		}
		return string(held)
	}
	answers := map[string]answer{}
	for _, name := range []string{"placed", "no model", "a tool that fails", "no reading on the volume"} {
		synctest.Test(t, func(t *testing.T) {
			catalog, _ := newSQLiteCatalog(t)
			if _, err := catalog.apply(t.Context(), []statement{{sql: read("catalog.sql")}}); err != nil {
				t.Fatal(err)
			}
			root := t.TempDir()
			if name != "no model" {
				writeFile(t, filepath.Join(root, likenDirectory, titlesRecordsDirectory, titlesModelName), "{}")
			}
			if name != "no reading on the volume" {
				for _, film := range []string{"A/.liken/titles/a", "B/.liken/titles/b", "E/.liken/titles/e"} {
					writeFile(t, filepath.Join(root, film+".mkv.jsonl"), "")
				}
			}
			printed := strings.ReplaceAll(read("answers.jsonl"), "ROOT", root)
			if name == "a tool that fails" {
				printed = ""
			}
			installStandInPlace(t, printed)
			run, broker, _ := testTitlesPlace(t, catalog, root)
			run.namespace, run.name, run.languages = "house", "films", []string{"en"}
			if err := placeAndConfirm(t, run); err != nil {
				t.Fatal(err)
			}
			payload, _ := broker.retainedOn(titlesPlaceTopic(defaultTopicBase, "house", "films"))
			made := answer{Published: payload}
			var err error
			made.Marks, err = catalog.queryStrings(t.Context(), `SELECT path || ' ' || ordinal || ' ' || kind || ' ' || `+
				`IFNULL(start_ms, '-') || ' ' || IFNULL(end_ms, '-') || ' ' || source || ' ' || IFNULL(confidence, '-') `+
				`FROM marks ORDER BY path, ordinal`, nil)
			if err != nil {
				t.Fatal(err)
			}
			made.Runs, err = catalog.queryStrings(t.Context(), `SELECT worker || ' ' || job || ' ' || started || ' ' || finished || `+
				`' ' || failure FROM runs`, nil)
			if err != nil {
				t.Fatal(err)
			}
			answers[name] = made
		})
	}
	keepRecorded(t, "titles-place/results.json", answers)
}
