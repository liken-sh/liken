package main

import (
	"bytes"
	"encoding/json"
	"reflect"
	"strings"
	"testing"
	"time"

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
		t.Errorf("control reads %s\nand has %s", line, written)
	}
	return read
}

func linesOf(t *testing.T, name string) []string {
	t.Helper()
	return strings.Split(strings.TrimSpace(readTestdata(t, name)), "\n")
}

func TestControlHasEveryFieldOfThePlayersExamples(t *testing.T) {
	t.Parallel()
	cases := []struct {
		name string
		read func(*testing.T, string)
	}{
		{"play-mix.jsonl", func(t *testing.T, line string) { roundTrips[playerMix](t, line) }},
		{"play-commands.jsonl", func(t *testing.T, line string) { roundTrips[playerCommand](t, line) }},
		{"play-state.jsonl", func(t *testing.T, line string) { roundTrips[playerState](t, line) }},
		{"play-waves.jsonl", func(t *testing.T, line string) { roundTrips[playerWaves](t, line) }},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			for _, line := range linesOf(t, c.name) {
				c.read(t, line)
			}
		})
	}
}

func TestTheExampleHasEveryStateOfThePlayer(t *testing.T) {
	t.Parallel()
	seen := map[string]bool{}
	for _, line := range linesOf(t, "play-state.jsonl") {
		state, err := readPlayerState([]byte(line))
		if err != nil {
			t.Fatal(err)
		}
		seen[state.State] = true
	}
	want := map[string]bool{}
	for _, state := range []string{playerIdle, playerLoading, playerReady, playerListening, playerCountIn, playerLeadIn, playerTaking, playerStopped, playerFailed} {
		want[state] = true
	}
	if !reflect.DeepEqual(seen, want) {
		t.Errorf("the example has the states %v, want %v", seen, want)
	}
}

func TestATakeBelongsWhereItsPlayerHeardTheSong(t *testing.T) {
	t.Parallel()
	files := filesClock{ID: 52, Cookie: 9, Position: 62_160_000, Frame: 14_400_000}
	anchor := playerAnchor{At: -120_000, ID: 52, Cookie: 9, Position: 62_160_000}
	later := files
	later.Position, later.Frame = files.Position+48_000, files.Frame+48_000
	restarted := files
	restarted.Cookie = 10
	cases := []struct {
		name     string
		files    filesClock
		fileRate int64
		late     time.Duration
		frame    int64
		place    int64
		known    bool
	}{
		{"the example of PLAYER.md", files, 48_000, 6 * time.Millisecond, 14_520_288, 0, true},
		{"nobody measured the round trip", files, 48_000, 0, 14_520_288, 288, true},
		{"a later line of the recorder", later, 48_000, 6 * time.Millisecond, 14_520_288, 0, true},
		{"before the song", files, 48_000, 0, 14_400_000, -120_000, true},
		{"files with half of the rate", files, 24_000, 0, 14_460_000, 0, true},
		{"PipeWire restarted", restarted, 48_000, 0, 0, 0, false},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			place, known := anchor.placeOf(c.frame, c.files, c.fileRate, 48_000, c.late)
			if place != c.place || known != c.known {
				t.Errorf("the place is %d (%t), want %d (%t)", place, known, c.place, c.known)
			}
			if frame, known := anchor.frameOf(c.place, c.files, c.fileRate, 48_000, c.late); frame != c.frame || known != c.known {
				t.Errorf("the frame is %d (%t), want %d (%t)", frame, known, c.frame, c.known)
			}
		})
	}
}

// The Song that the player's example comes from.
func TestThePlayerLoadsWhatEachLayerPlays(t *testing.T) {
	t.Parallel()
	frames := func(n int64) *int64 { return &n }
	reel := recording.TakeRecording{Name: "desk-2026-12-28-201400", UID: "5b0e6a1c-77d2-4b57-9a0e-3f4d5c6b7a80"}
	old := recording.TakeRecording{Name: "practice-2026-12-21-191502", UID: "c41d2e90-5f3b-4d18-b7a6-0e9f8a7b6c5d"}
	song := &recording.Song{
		Metadata: recording.Metadata{UID: "9d3c1f7e-0a44-4c7e-8a51-2b1f6f0f1d20", Generation: 9},
		Spec: recording.SongSpec{
			SampleRate: 48_000,
			Layers:     []recording.Layer{{ID: "l1", Take: "t2"}, {ID: "l2", Take: "t3"}, {ID: "l3", Take: "t4"}},
			Takes: []recording.Take{
				{ID: "t1", Layer: "l1", Inputs: []string{"guitar"}, Recording: reel, From: 960_000, Frames: frames(2_304_000)},
				{ID: "t2", Layer: "l1", Inputs: []string{"guitar"}, Recording: reel, From: 9_600_000, Frames: frames(480_000), At: 960_000, Over: "t1"},
				{ID: "t3", Layer: "l2", Inputs: []string{"kick", "overhead-left", "overhead-right"}, Recording: old, From: 882_000, Frames: frames(2_116_800), At: -48_000},
				{ID: "t4", Layer: "l3", Inputs: []string{"vocal"}, Recording: reel, From: 12_000_000},
			},
		},
		Status: recording.SongStatus{Recordings: []recording.SongRecording{
			{Name: reel.Name, UID: reel.UID, SampleRate: 48_000},
			{Name: old.Name, UID: old.UID, SampleRate: 44_100, Frames: 26_460_000, Archive: &recording.SongArchive{ClaimName: "recordings", Directory: "practice-room/2026-12-21-1915"}},
		}},
	}
	sides := func(_ *recording.Take, name string) (float64, float64) {
		switch {
		case strings.HasSuffix(name, "-left"):
			return 1, 0
		case strings.HasSuffix(name, "-right"):
			return 0, 1
		}
		return 1, 1
	}
	written, err := json.Marshal(loadOf(song, map[string]int64{reel.UID: 14_400_000}, "recordings", sides))
	if err != nil {
		t.Fatal(err)
	}
	var example bytes.Buffer
	if err := json.Compact(&example, []byte(readTestdata(t, "play-load.json"))); err != nil {
		t.Fatal(err)
	}
	if string(written) != example.String() {
		t.Errorf("the player loads\n%s\nwant\n%s", written, example.String())
	}
	if elsewhere := loadOf(song, nil, "another-claim", sides).Recordings; elsewhere[1].Directory != "" {
		t.Errorf("the player looks for %q in an archive that it doesn't mount", elsewhere[1].Directory)
	}
}
