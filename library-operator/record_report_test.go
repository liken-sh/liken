package main

// What these tests prove: the reports in programs/testdata/report are those of
// this program. The program in programs/ has to give the same ones, and its own
// tests read the files. RECORD=1 writes them.
//
// The operator reads the reports too, so the second test reads the same files.

import (
	"bytes"
	"encoding/json"
	"io"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"testing/synctest"
	"time"
)

// recordedStep is one change of a catalog. After it, the reporter
// reports every library.
type recordedStep struct {
	At      time.Time              `json:"at"`
	SQL     string                 `json:"sql"`
	Refresh map[string]reopenTimes `json:"refresh"`
}

func readRecorded(t *testing.T, name string, into any) {
	t.Helper()
	held, err := os.ReadFile(filepath.Join("programs", "testdata", "report", name))
	if err != nil {
		t.Fatal(err)
	}
	if text, isText := into.(*string); isText {
		*text = string(held)
		return
	}
	if err := json.Unmarshal(held, into); err != nil {
		t.Fatal(err)
	}
}

func TestTheRecordedReportsAreCurrent(t *testing.T) {
	type answer struct {
		Totals  storeTotals              `json:"totals"`
		Reports map[string]libraryReport `json:"reports"`
	}
	var steps []recordedStep
	readRecorded(t, "steps.json", &steps)
	synctest.Test(t, func(t *testing.T) {
		catalog, _ := newSQLiteCatalog(t)
		report := &reporter{catalog: catalog, database: "catalog", log: io.Discard, published: map[string]libraryReport{}}
		answers := []answer{}
		for _, step := range steps {
			time.Sleep(time.Until(step.At))
			var sql string
			readRecorded(t, step.SQL, &sql)
			if _, err := catalog.apply(t.Context(), []statement{{sql: sql}}); err != nil {
				t.Fatal(err)
			}
			report.refresh = step.Refresh
			libraries, err := catalog.LibraryKeys(t.Context())
			if err != nil {
				t.Fatal(err)
			}
			made := answer{Reports: map[string]libraryReport{}}
			for _, library := range report.withEmptyLibraries(libraries) {
				if !strings.Contains(library, "/") {
					continue
				}
				built, err := report.buildReport(t.Context(), library)
				if err != nil {
					t.Fatal(err)
				}
				report.published[library], made.Reports[library] = built, built
			}
			if made.Totals.Tables, err = catalog.countTables(t.Context(), catalogTables); err != nil {
				t.Fatal(err)
			}
			answers = append(answers, made)
		}
		keepRecorded(t, "report/reports.json", answers)
	})
}

// The operator takes every field of a report, and loses nothing of it.
func TestTheOperatorReadsTheRecordedReports(t *testing.T) {
	var answers []struct {
		Reports map[string]json.RawMessage `json:"reports"`
	}
	readRecorded(t, "reports.json", &answers)
	for _, answer := range answers {
		for library, recorded := range answer.Reports {
			var held libraryReport
			decoder := json.NewDecoder(bytes.NewReader(recorded))
			decoder.DisallowUnknownFields()
			if err := decoder.Decode(&held); err != nil {
				t.Fatalf("%s: %v", library, err)
			}
			again, _ := json.Marshal(held)
			var one, other any
			if json.Unmarshal(recorded, &one) != nil || json.Unmarshal(again, &other) != nil {
				t.Fatal(library)
			}
			want, _ := json.Marshal(one)
			if got, _ := json.Marshal(other); !bytes.Equal(got, want) {
				t.Errorf("%s: the operator reads\n%s\nof\n%s", library, got, want)
			}
		}
	}
}
