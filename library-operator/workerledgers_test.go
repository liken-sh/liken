package main

import (
	"encoding/json"
	"path/filepath"
	"strings"
	"testing"

	"gopkg.in/yaml.v3"
)

// The ledgers that the workers of the heavy facts write, which the scan
// reads. Each worker's own tests hold it to these files, so the scan and the
// workers agree on every byte.
func TestTheScanReadsTheLedgersOfTheWorkers(t *testing.T) {
	for _, fact := range []string{factTrickplay, factAppearances, factTitles} {
		t.Run(fact, func(t *testing.T) {
			var runs []struct {
				Name  string
				After []struct{ Path, Text string }
			}
			recorded := readFileString(t, filepath.Join(fact, "testdata", "worker.json"))
			if err := json.Unmarshal([]byte(recorded), &runs); err != nil {
				t.Fatal(err)
			}
			read := 0
			for _, run := range runs {
				for _, file := range run.After {
					if filepath.Base(file.Path) != fact+".yaml" || file.Text == "" {
						continue
					}
					text := strings.ReplaceAll(file.Text, "{now}", ledgerTime.Format("2006-01-02T15:04:05Z07:00"))
					folder := t.TempDir()
					writeFile(t, filepath.Join(folder, likenDirectory, fact+".yaml"), text)
					ledger, err := readLikenLedger(folder, fact)
					if err != nil {
						continue
					}
					again, err := yaml.Marshal(ledger)
					if err != nil {
						t.Fatal(err)
					}
					if string(again) != text {
						t.Errorf("%s: the scan reads\n%s\nas\n%s", run.Name, text, again)
					}
					read++
				}
			}
			if read == 0 {
				t.Error("no ledger of a run was read")
			}
		})
	}
}
