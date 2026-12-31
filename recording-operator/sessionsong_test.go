package main

import (
	"encoding/json"
	"reflect"
	"strings"
	"testing"

	"github.com/liken-sh/liken/recording-operator/recording"
)

// roundTrips reads each line into T without a field that T doesn't have, writes
// it again, and compares the two.
func roundTrips[T any](t *testing.T, line string) T {
	t.Helper()
	var read T
	decoder := json.NewDecoder(strings.NewReader(line))
	decoder.DisallowUnknownFields()
	if err := decoder.Decode(&read); err != nil {
		t.Fatalf("%v in %s", err, line)
	}
	written, err := json.Marshal(read)
	if err != nil {
		t.Fatal(err)
	}
	var got, want any
	if err := json.Unmarshal(written, &got); err != nil {
		t.Fatal(err)
	}
	if err := json.Unmarshal([]byte(line), &want); err != nil {
		t.Fatal(err)
	}
	if !reflect.DeepEqual(got, want) {
		t.Errorf("the operator reads %s\nand has %s", line, written)
	}
	return read
}

// The song that the example of the recorder's session file comes from.
func TestTheSessionFileHasTheTakesOfItsSong(t *testing.T) {
	t.Parallel()
	file := roundTrips[sessionFile](t, readTestdata(t, "session-layers.json"))
	reel := recording.TakeRecording{Name: file.Name, UID: file.UID}
	frames := func(n int64) *int64 { return &n }
	song := &recording.Song{
		Metadata: recording.Metadata{Name: "practice-2026-12-21-190110"},
		Spec: recording.SongSpec{
			SampleRate: 48_000, Title: "Harbor Lights",
			Click: &recording.Click{BeatsPerMinute: 110, Beats: 4, Unit: 4}, Grid: &recording.Grid{BeatsPerMinute: 96},
			Sections: []recording.Section{{Letter: "A", Name: "chorus", At: 960_000}, {Letter: "B", At: 1_440_000}},
			Layers:   []recording.Layer{{ID: "l1", Name: "guitar", Take: "t1"}, {ID: "l2", Name: "vocal", Take: "t3"}, {ID: "l3", Name: "overheads", Take: "t4"}},
			Takes: []recording.Take{
				{ID: "t1", Number: 1, Layer: "l1", Inputs: []string{"guitar"}, Recording: reel, From: 960_000, Frames: frames(2_304_000)},
				{ID: "t2", Number: 1, Layer: "l2", Inputs: []string{"vocal"}, Recording: reel, From: 4_800_000, Frames: frames(2_424_000), At: -120_000},
				{ID: "t3", Number: 2, Layer: "l2", Inputs: []string{"vocal"}, Recording: reel, From: 9_600_000, Frames: frames(480_000), At: 960_000, Over: "t2"},
				{ID: "t4", Number: 1, Layer: "l3", Inputs: []string{"overhead-left", "overhead-right"}, Recording: reel, From: 354_000_000},
				{ID: "t5", Number: 2, Layer: "l3", Inputs: []string{"overhead-left"}, Recording: reel, From: 8_000_000, Frames: frames(1), ThrownAway: true},
				{ID: "t6", Number: 3, Layer: "l3", Inputs: []string{"overhead-left"}, Recording: recording.TakeRecording{UID: "another"}, From: 1},
			},
		},
	}
	got, want := songInSession(song, file.UID), file.Song
	written, wanted := marshaled(t, got), marshaled(t, want)
	if written != wanted {
		t.Errorf("the file has\n%s\nwant\n%s", written, wanted)
	}
	if none := songInSession(song, "nobody"); none != nil {
		t.Errorf("a session without a take has the song %+v", none)
	}
}

func marshaled(t *testing.T, value any) string {
	t.Helper()
	body, err := json.Marshal(value)
	if err != nil {
		t.Fatal(err)
	}
	return string(body)
}

func TestASessionFileHasTheSectionsUnderTheirNewName(t *testing.T) {
	t.Parallel()
	song := recording.Song{Spec: recording.SongSpec{
		Flags:  []recording.Section{{Letter: "A", Name: "chorus", At: 1_152_000}},
		Layers: []recording.Layer{{ID: "l1", Name: "guitar", Take: "t1"}},
		Takes:  []recording.Take{{ID: "t1", Number: 1, Layer: "l1", Inputs: []string{"guitar"}, Recording: recording.TakeRecording{Name: recordingName, UID: recordingUID}}},
	}}
	if got := songInSession(&song, recordingUID); got == nil || len(got.Sections) != 1 || got.Sections[0].Name != "chorus" {
		t.Errorf("the file has %+v, want the chorus", got)
	}
}
