package main

import (
	"testing"
	"time"
)

// The gap the trickplay fact works from.

// The library every case below works on.
const trickplayLibrary = "house/movies"

// A feature with a length and no tiles is the gap. A video the probe has not
// reached, one that already carries tiles, a file that is not a video, and a
// video that is no feature are none of them.
// Tiles beside a trailer are a thumbnail track for a title that does not
// exist, so the gap reads the primary role alone.
func TestTheTrickplayGapAgainstTheRealSchema(t *testing.T) {
	catalog, _ := newSQLiteCatalog(t)
	seed := &walkResult{files: []fileRow{
		{Path: "A/a.mkv", Library: trickplayLibrary, Present: true, Type: fileTypeVideo, DurationMs: 6540000, VideoCodec: "h264",
			Role: fileRolePrimary, SizeBytes: 4096},
		{Path: "B/b.mkv", Library: trickplayLibrary, Present: true, Type: fileTypeVideo, Role: fileRolePrimary},
		{Path: "C/c.mkv", Library: trickplayLibrary, Present: true, Type: fileTypeVideo, DurationMs: 100, VideoCodec: "h264",
			Trickplay: "C/c.trickplay", Role: fileRolePrimary},
		{Path: "D/d.srt", Library: trickplayLibrary, Present: true, Type: fileTypeSubtitle, DurationMs: 100},
		{Path: "A/trailers/Official Trailer.mp4", Library: trickplayLibrary, Present: true,
			Type: fileTypeVideo, DurationMs: 120000, VideoCodec: "h264", Role: fileRoleTrailer},
	}}
	if err := upsertWalk(t.Context(), catalog, seed); err != nil {
		t.Fatal(err)
	}

	items, err := catalog.workItems(t.Context(), factTrickplay, trickplayLibrary, ledgerTime, reopenTime{})
	if err != nil {
		t.Fatal(err)
	}
	want := workItem{Path: "A/a.mkv", Size: 4096, DurationMs: 6540000, Listed: ledgerTime}
	if len(items) != 1 || items[0] != want {
		t.Fatalf("gap = %+v, want the one video with a length and no tiles, as %+v", items, want)
	}
}

// An attempt inside the retry window takes the file out of the gap, and the
// count the reporter reads is the same one the worker reads its gap from.
func TestATrickplayAttemptClosesItsOwnGapAgainstTheRealSchema(t *testing.T) {
	catalog, _ := newSQLiteCatalog(t)
	seed := &walkResult{
		files: []fileRow{{Path: "A/a.mkv", Library: trickplayLibrary, Present: true,
			Type: fileTypeVideo, Role: fileRolePrimary, DurationMs: 6540000, VideoCodec: "h264"}},
		attempts: []attemptRow{{Library: trickplayLibrary, Item: "A/a.mkv", Fact: factTrickplay,
			At: ledgerTime.Unix(), Result: attemptFound}},
	}
	if err := upsertWalk(t.Context(), catalog, seed); err != nil {
		t.Fatal(err)
	}

	cases := []struct {
		name string
		now  time.Time
		want int
	}{
		{name: "inside the retry window", now: ledgerTime.Add(time.Hour), want: 0},
		{name: "past the retry window", now: ledgerTime.Add(2 * defaultRetryInterval), want: 1},
	}
	for _, test := range cases {
		t.Run(test.name, func(t *testing.T) {
			gaps, err := catalog.gapCounts(t.Context(), trickplayLibrary, test.now, reopenTimes{})
			if err != nil {
				t.Fatal(err)
			}
			if gaps[factTrickplay] != test.want {
				t.Errorf("trickplay gap = %d, want %d", gaps[factTrickplay], test.want)
			}
		})
	}
}

// A gap read that fails is an error, so the worker fails and works no part of
// a gap it could not read whole.
func TestAGapReadThatIsRefusedIsAnError(t *testing.T) {
	catalog := refusingEverything()

	if _, err := catalog.workItems(t.Context(), factTrickplay, trickplayLibrary, ledgerTime, reopenTime{}); err == nil {
		t.Error("the gap read answered, want the refused read as an error")
	}
}

// A row the gap read cannot use is no work, so a short answer or a row with
// no path leaves the gap.
func TestARowTheTrickplayGapCannotUseIsNoWork(t *testing.T) {
	catalog := catalogOver(&stubCopy{read: func(statement) ([][]any, error) {
		return [][]any{{"", int64(5), int64(100)}, {"A/a.mkv", int64(5)}}, nil
	}})

	items, err := catalog.workItems(t.Context(), factTrickplay, trickplayLibrary, ledgerTime, reopenTime{})
	if err != nil {
		t.Fatal(err)
	}
	if len(items) != 0 {
		t.Errorf("gap = %+v, want neither row", items)
	}
}

// The file a crashed run left behind is tiled again after the error window
// and not on the next run. A file ffmpeg refused is a miss with a date and
// waits the long window.
func TestEveryAttemptKindGatesTheTrickplayGapAgainstTheRealSchema(t *testing.T) {
	for _, test := range attemptWindowCases {
		t.Run(test.name, func(t *testing.T) {
			catalog, _ := newSQLiteCatalog(t)
			seed := &walkResult{
				files: []fileRow{{Path: "A/a.mkv", Library: trickplayLibrary, Present: true,
					Type: fileTypeVideo, Role: fileRolePrimary, DurationMs: 6540000,
					VideoCodec: "h264"}},
				attempts: []attemptRow{{Library: trickplayLibrary, Item: "A/a.mkv",
					Fact: factTrickplay, At: ledgerTime.Add(-test.age).Unix(), Result: test.result}},
			}
			if err := upsertWalk(t.Context(), catalog, seed); err != nil {
				t.Fatal(err)
			}

			gaps, err := catalog.gapCounts(t.Context(), trickplayLibrary, ledgerTime, reopenTimes{})
			if err != nil {
				t.Fatal(err)
			}
			if gaps[factTrickplay] != test.wantGap {
				t.Errorf("trickplay gap = %d, want %d", gaps[factTrickplay], test.wantGap)
			}
		})
	}
}

// A file the probe found no video stream in has nothing to tile, so it is no
// gap, whatever length its container states.
func TestAFileWithNoVideoStreamIsNoTrickplayGap(t *testing.T) {
	catalog, _ := newSQLiteCatalog(t)
	seed := &walkResult{
		files: []fileRow{{Path: "A/a.mkv", Library: trickplayLibrary, Present: true,
			Type: fileTypeVideo, Role: fileRolePrimary, DurationMs: 200585000}},
	}
	if err := upsertWalk(t.Context(), catalog, seed); err != nil {
		t.Fatal(err)
	}

	gaps, err := catalog.gapCounts(t.Context(), trickplayLibrary, ledgerTime, reopenTimes{})
	if err != nil {
		t.Fatal(err)
	}
	if gaps[factTrickplay] != 0 {
		t.Errorf("trickplay gap = %d, want none for a file with no video stream", gaps[factTrickplay])
	}
}
