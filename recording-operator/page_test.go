package main

import (
	"os"
	"path/filepath"
	"slices"
	"testing"
)

// The place of each key at the foot. Two keys with one place never come
// together.
var footPlaces = map[string]int{
	"enter": 60, "backspace": 340, "delete": 340, "↑ ↓": 340, "− =": 340, "b": 550, "l": 550,
	"m": 752, "r": 752, "g": 752, "← →": 850, "s": 904, "[ ]": 1056,
	"f": 1160, "n": 1160, "k": 1160, "j": 1356, "esc": 1400, "c": 1400, "/": 1860,
}

func TestThePagesOfTheScreenAreOnesThatControlCanSend(t *testing.T) {
	t.Parallel()
	examples, err := filepath.Glob("screen/testdata/page-*.json")
	if err != nil || len(examples) == 0 {
		t.Fatalf("the examples of the pages: %d, %v", len(examples), err)
	}
	for _, example := range examples {
		name := filepath.Base(example)
		t.Run(name, func(t *testing.T) {
			body, err := os.ReadFile(example)
			if err != nil {
				t.Fatal(err)
			}
			line := roundTrips[picture](t, string(body))
			page := line.Page
			if page == nil {
				t.Fatal("the line has no page")
			}
			if line.State == "ready" && line.Session != nil || line.State == "recording" && line.Session == nil {
				t.Errorf("an older screen can't read the state %s with the session %+v", line.State, line.Session)
			}
			if lit := litRows(page.Rows); lit > 1 {
				t.Errorf("%d rows are lit", lit)
			}
			if tracks := unknownTracks(line); len(tracks) > 0 {
				t.Errorf("the rows have the tracks %v, which the line doesn't have", tracks)
			}
			if keys := crowded(page.Foot); len(keys) > 0 {
				t.Errorf("the hints %v have no place of their own", keys)
			}
		})
	}
}

func litRows(rows []picturedRow) int {
	lit := 0
	for _, row := range rows {
		if row.Lit {
			lit++
		}
	}
	return lit
}

func unknownTracks(line picture) []string {
	var unknown []string
	for _, row := range line.Page.Rows {
		for _, name := range row.Tracks {
			if !slices.ContainsFunc(line.Tracks, func(t picturedTrack) bool { return t.Name == name }) {
				unknown = append(unknown, name)
			}
		}
	}
	return unknown
}

// crowded has the keys that have no place, or one that another key has.
func crowded(foot []picturedHint) []string {
	taken := map[int]bool{}
	var keys []string
	for _, hint := range foot {
		place, known := footPlaces[hint.Keys]
		if !known || taken[place] {
			keys = append(keys, hint.Keys)
		}
		taken[place] = true
	}
	return keys
}
