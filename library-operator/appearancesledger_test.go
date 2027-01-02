package main

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// The appearances ledger as a person reads it: one line per face, per person,
// and per model, and the same entry read back.

// One entry with a face named over a runner-up, a face named in a gallery of
// one, and a person with no headshot.
func sampleAppearances() appearancesEntry {
	return appearancesEntry{
		Path: "Paper Lanterns (1961).mkv", Size: 4831838208,
		Embedder:  detectionsModel{Name: "face_recognition_sface_2021dec", SHA256: "0ba9fbfa"},
		Threshold: 0.363, Margin: 0.05,
		Gallery: []appearancesPerson{
			{Contributor: ".contributors/ad/ada-quill", Name: "Ada Quill", Headshot: "found", SHA256: "ab12"},
			{Contributor: ".contributors/bo/bo-reyes", Name: "Bo Reyes", Headshot: "missing"},
		},
		Unmatched: []appearancesPerson{{Contributor: ".contributors/bo/bo-reyes", Name: "Bo Reyes", Headshot: "missing"}},
		Named:     appearancesNamed{Headshot: 4210, Film: 1037}, People: 12,
	}
}

func TestTheAppearancesLedgerHoldsTheCountsAndNoFace(t *testing.T) {
	folder := t.TempDir()
	writeFile(t, filepath.Join(folder, sampleAppearances().Path), "video")
	writer := newVolumeWriter("movies-appearances")

	err := writer.updateLikenLedger(folder, factAppearances, func(ledger *likenLedger) {
		ledger.Appearances = []appearancesEntry{sampleAppearances()}
	})

	if err != nil {
		t.Fatal(err)
	}
	data, err := os.ReadFile(filepath.Join(folder, likenDirectory, "appearances.yaml"))
	if err != nil {
		t.Fatal(err)
	}
	text := string(data)
	for _, line := range []string{
		"embedder: {name: face_recognition_sface_2021dec, sha256: 0ba9fbfa}",
		"- {contributor: .contributors/bo/bo-reyes, name: Bo Reyes, headshot: missing}",
		"named: {headshot: 4210, film: 1037}",
		"people: 12",
	} {
		if !strings.Contains(text, line) {
			t.Errorf("ledger holds no line %q in:\n%s", line, text)
		}
	}
	if strings.Contains(text, "observations") {
		t.Errorf("ledger holds observations:\n%s", text)
	}
	read, err := readLikenLedger(folder, factAppearances)
	if err != nil {
		t.Fatal(err)
	}
	if len(read.Appearances) != 1 || !sameAppearances(read.Appearances[0], sampleAppearances()) {
		t.Errorf("read back %+v, want %+v", read.Appearances, sampleAppearances())
	}
}

func sameAppearances(a, b appearancesEntry) bool {
	left, _ := json.Marshal(a)
	right, _ := json.Marshal(b)
	return string(left) == string(right)
}
