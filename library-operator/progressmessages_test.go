package main

import (
	"encoding/json"
	"maps"
	"os"
	"reflect"
	"testing"
)

// The messages that the operator writes and reads on the progress topics. The
// Rust crate progress reads the same file, which also has the messages that
// only Rust programs use. Write the operator's again with UPDATE_TESTDATA=1.
func progressMessages() map[string]any {
	start, end := 5420.5, 5500.25
	return map[string]any{
		"topics": map[string]string{
			"audience":     playAudienceTopic("liken/library", "den", "film"),
			"lastStatus":   playFinalTopic("liken/library", "den", "film"),
			"recorded":     playRecordedTopic("liken/library", "den", "film"),
			"forget":       personForgetTopic("liken/library", "ada"),
			"forgotten":    personForgottenTopic("liken/library", "ada", "den"),
			"availability": progressAvailabilityTopic("liken/library", "den"),
			"totals":       progressTotalsTopic("liken/library", "den"),
			"store":        progressStoreTopic("liken/library", "den"),
		},
		"audience": []playAudience{{}, {
			PlayUID: "uid-1", Attempt: 2, Pod: "pod-1", Player: "tv", Library: "films", People: []string{"ada", "bo"},
			Aliases: map[string]string{"imdb": "tt9002101", "tmdb": "2101"}, Season: 1, Episode: 2,
			Credits: []creditsSpan{{Start: &start, End: &end}, {End: &end}, {}},
		}},
		"lastStatus": []playFinal{{}, {
			PositionVersion: "v1", PlayUID: "uid-1", Attempt: 2, Pod: "pod-1", Phase: playPhaseFinished, Item: 1,
			Position: "1:30:00", Duration: "1:30:00",
		}},
		"recorded": []playRecorded{{}, {
			PositionVersion: "v1", PlayUID: "uid-1", Attempt: 2, Duration: "1:30:00", Item: 1, Position: "1:30:00", Ended: true,
			At: "2026-01-02T03:04:05Z",
		}},
		"storeReport": []progressStoreReport{{}, {Database: "house-progress", WaitsForImport: true}},
		"totals":      []storeTotals{{Tables: map[string]int{}}, {Tables: map[string]int{"plays": 3, "play_people": 0}}},
	}
}

func TestTheProgressMessagesAreTheSharedOnes(t *testing.T) {
	const path = "progress/testdata/messages.json"
	text, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	var held, want map[string]any
	for _, into := range []*map[string]any{&held, &want} {
		if err := json.Unmarshal(text, into); err != nil {
			t.Fatal(err)
		}
	}
	written, err := json.Marshal(progressMessages())
	if err != nil {
		t.Fatal(err)
	}
	// Decoding into the map of the file replaces what the operator writes, and
	// keeps the rest.
	topics := maps.Clone(held["topics"].(map[string]any))
	if err := json.Unmarshal(written, &want); err != nil {
		t.Fatal(err)
	}
	maps.Copy(topics, want["topics"].(map[string]any))
	want["topics"] = topics
	all, err := json.MarshalIndent(want, "", "  ")
	if err != nil {
		t.Fatal(err)
	}

	if os.Getenv("UPDATE_TESTDATA") != "" {
		if err := os.WriteFile(path, append(all, '\n'), 0o644); err != nil {
			t.Fatal(err)
		}
	} else if !reflect.DeepEqual(held, want) {
		t.Errorf("%s has other messages. With those of this program it is:\n%s", path, all)
	}
}
