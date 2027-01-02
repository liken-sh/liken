package main

import (
	"encoding/json"
	"os"
	"reflect"
	"testing"
)

// The messages of the progress topics, as this program writes them. The Rust
// crate progress reads the same file. Write it again with UPDATE_TESTDATA=1.
func progressMessages() map[string]any {
	start, end := 5420.5, 5500.25
	aliases := map[string]string{"imdb": "tt9002101", "tmdb": "2101"}
	marks := []titleMark{{Mark: markCleared}, {
		PositionVersion: "v1", Mark: markWatched, Player: "tv", People: []string{"ada"}, Aliases: aliases, Season: 1, Episode: 2,
		Position: 5400, Duration: 5400, At: 1_790_000_000,
		Episodes: []markedEpisode{{Season: 1, Episode: 2, Position: 5400, Duration: 5400}, {Mark: markCleared, Season: 2, Episode: 1, Duration: 60}},
	}}
	// The rows that each mark writes, by their names.
	rows := make([]map[string]outsidePlay, len(marks))
	for i, mark := range marks {
		rows[i] = map[string]outsidePlay{}
		for _, work := range mark.works("press") {
			rows[i][work.row] = mark.outside(work)
		}
	}
	return map[string]any{
		"topics": map[string]string{
			"audience":       playAudienceTopic("liken/library", "den", "film"),
			"outside":        playOutsideTopic("liken/library", "den", "film"),
			"mark":           playMarkTopic("liken/library", "den", "film"),
			"markSent":       playMarkSentTopic("liken/library", "den", "film"),
			"lastStatus":     playFinalTopic("liken/library", "den", "film"),
			"recorded":       playRecordedTopic("liken/library", "den", "film"),
			"recommendation": recommendationTopic("liken/library", "den", "film"),
			"forget":         personForgetTopic("liken/library", "ada"),
			"forgotten":      personForgottenTopic("liken/library", "ada", "den"),
			"availability":   progressAvailabilityTopic("liken/library", "den"),
			"totals":         progressTotalsTopic("liken/library", "den"),
			"store":          progressStoreTopic("liken/library", "den"),
			"status":         "liken/media/plays/den/film/" + mediaStatusKind,
		},
		"audience": []playAudience{{}, {
			PlayUID: "uid-1", Attempt: 2, Pod: "pod-1", Player: "tv", Library: "films", People: []string{"ada", "bo"},
			Aliases: aliases, Season: 1, Episode: 2, Credits: []creditsSpan{{Start: &start, End: &end}, {End: &end}, {}},
		}},
		"report": []mediaPlayStatus{{}, {
			PositionVersion: "v1", PlayUID: "uid-1", Attempt: 2, Pod: "pod-1", Item: 1, Position: "0:10:00", Duration: "1:30:00",
		}},
		"lastStatus": []playFinal{{}, {
			PositionVersion: "v1", PlayUID: "uid-1", Attempt: 2, Pod: "pod-1", Phase: playPhaseFinished, Item: 1,
			Position: "1:30:00", Duration: "1:30:00",
		}},
		"recorded": []playRecorded{{}, {
			PositionVersion: "v1", PlayUID: "uid-1", Attempt: 2, Duration: "1:30:00", Item: 1, Position: "1:30:00", Ended: true,
			At: "2026-01-02T03:04:05Z",
		}},
		"outside": []outsidePlay{{}, {
			PositionVersion: "v1", Player: "jellyfin", People: []string{"ada"}, Aliases: aliases, Season: 1, Episode: 2,
			Position: 600, Duration: 5400, Ended: true, At: 1_790_000_000,
		}},
		"mark":        marks,
		"markRows":    rows,
		"storeReport": []progressStoreReport{{}, {Database: "house-progress", WaitsForImport: true}},
		"totals":      []storeTotals{{Tables: map[string]int{}}, {Tables: map[string]int{"plays": 3, "play_people": 0}}},
	}
}

func TestTheProgressMessagesAreTheSharedOnes(t *testing.T) {
	const path = "progress/testdata/messages.json"
	written, err := json.MarshalIndent(progressMessages(), "", "  ")
	if err != nil {
		t.Fatal(err)
	}
	if os.Getenv("UPDATE_TESTDATA") != "" {
		if err := os.WriteFile(path, append(written, '\n'), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	held, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	var want, got any
	if err := json.Unmarshal(held, &want); err != nil {
		t.Fatal(err)
	}
	if err := json.Unmarshal(written, &got); err != nil {
		t.Fatal(err)
	}
	if !reflect.DeepEqual(got, want) {
		t.Errorf("%s has other messages. This program writes:\n%s", path, written)
	}
}
