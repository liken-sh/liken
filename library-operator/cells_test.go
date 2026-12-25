package main

// What these tests prove: a reader takes a number in each type that a copy
// of a store can answer it in, a float64 from JSON and an int64 from a SQLite
// file.

import (
	"context"
	"math"
	"reflect"
	"testing"
	"time"
)

func TestANumberReadsTheSameInEachTypeItArrivesIn(t *testing.T) {
	type numbers struct {
		whole     int64
		isWhole   bool
		real      float64
		isReal    bool
		number    int64
		hasMillis bool
		hasShare  bool
	}
	number := func(whole int64, real float64) numbers {
		return numbers{whole: whole, isWhole: true, real: real, isReal: true, number: whole, hasMillis: true, hasShare: true}
	}
	cases := []struct {
		name string
		cell any
		want numbers
	}{
		{name: "an integer of a file", cell: int64(42), want: number(42, 42)},
		{name: "an integer over HTTP", cell: float64(42), want: number(42, 42)},
		{name: "a negative integer of a file", cell: int64(-3), want: number(-3, -3)},
		{name: "a negative integer over HTTP", cell: float64(-3), want: number(-3, -3)},
		{name: "a zero of a file", cell: int64(0), want: number(0, 0)},
		{name: "a zero over HTTP", cell: float64(0), want: number(0, 0)},
		{name: "a fraction, which has one type", cell: 0.75, want: number(0, 0.75)},
		{name: "an integer that a float64 cannot hold", cell: int64(math.MaxInt64),
			want: number(math.MaxInt64, math.MaxInt64)},
		{name: "SQL NULL", cell: nil},
		{name: "a text", cell: "42"},
		{name: "a blob", cell: []byte("42")},
	}
	for _, test := range cases {
		t.Run(test.name, func(t *testing.T) {
			got := numbers{number: cellNumber(test.cell)}
			got.whole, got.isWhole = cellWhole(test.cell)
			got.real, got.isReal = cellReal(test.cell)
			millis, share := cellMillis(test.cell), cellShare(test.cell)
			got.hasMillis, got.hasShare = millis != nil, share != nil

			if got != test.want {
				t.Errorf("the cell reads as %+v, want %+v", got, test.want)
			}
			if millis != nil && *millis != test.want.whole {
				t.Errorf("milliseconds = %d, want %d", *millis, test.want.whole)
			}
			if share != nil && *share != test.want.real {
				t.Errorf("share = %v, want %v", *share, test.want.real)
			}
		})
	}
}

// wholeNumbers answers the integers of a copy in the type that a SQLite file
// gives them.
type wholeNumbers struct{ storeCopy }

func (w wholeNumbers) query(ctx context.Context, read statement,
	columns func([]string), row func([]any) error) (cursor, error) {
	return w.storeCopy.query(ctx, read, columns, func(cells []any) error {
		for at, cell := range cells {
			if number, held := cell.(float64); held && number == math.Trunc(number) {
				cells[at] = int64(number)
			}
		}
		return row(cells)
	})
}

// Each reader of the catalog that takes a number, over the same rows in both
// types.
func TestTheReadersOfTheCatalogTakeTheNumbersOfAFile(t *testing.T) {
	overHTTP, _ := newSQLiteCatalog(t)
	started := time.Unix(1_700_000_000, 0).UTC()
	start, end, sure, whole := int64(5_400_000), int64(5_700_000), 0.75, float64(1)
	video := fileRow{Library: estimateLibrary, Path: "One/one.mkv", Type: fileTypeVideo, Role: fileRolePrimary, Present: true,
		SizeBytes: 7_000_000_000, DurationMs: 5_800_000, Modified: 1_690_000_000, CreditsChapterMs: 5_500_000,
		Items: []fileItem{{Item: "movie:tmdb:1"}}}
	if err := upsertWalk(t.Context(), overHTTP, &walkResult{
		movies: []movieRow{{Library: estimateLibrary, Id: "movie:tmdb:1", Path: "One", Title: "One", Added: 1_680_000_000, SetID: "set:tmdb:9"}},
		files:  []fileRow{video},
		marks: []markRow{
			{Library: estimateLibrary, Path: video.Path, Ordinal: 0, Kind: markKindCredits, Start: &start, End: &end},
			{Library: estimateLibrary, Path: video.Path, Ordinal: 1, Kind: markKindPreview, Start: &end},
			{Library: estimateLibrary, Path: video.Path, Ordinal: titlesPlacementOrdinal, Kind: markKindCreditsPlacement,
				Source: markSourceTitles, Start: &start, Confidence: &sure},
			{Library: estimateLibrary, Path: "Two/two.mkv", Ordinal: titlesPlacementOrdinal, Kind: markKindCreditsPlacement,
				Source: markSourceTitles, Start: &start, Confidence: &whole},
		},
	}); err != nil {
		t.Fatal(err)
	}
	if _, _, err := overHTTP.UpsertRun(t.Context(), estimateLibrary, libraryRun{Worker: "scan", Job: "scan-1",
		Started: started, Finished: started.Add(time.Minute), Unidentified: 2, Removed: 3, Version: 12}); err != nil {
		t.Fatal(err)
	}
	counted := newTallies(overHTTP, estimateLibrary, "scan", "scan-1", "scan", started)
	counted.add(tallyAttempts, 4, "fact", factCredits, "result", attemptFound)
	if err := counted.flush(t.Context()); err != nil {
		t.Fatal(err)
	}
	ofAFile := &Catalog{copy: wholeNumbers{overHTTP.copy}}

	readers := []struct {
		name string
		read func(c *Catalog) (any, error)
	}{
		{"a count", func(c *Catalog) (any, error) { return c.countItems(t.Context(), estimateLibrary) }},
		{"the rows of the tables", func(c *Catalog) (any, error) { return c.countTables(t.Context(), catalogTables) }},
		{"the runs", func(c *Catalog) (any, error) { return c.Runs(t.Context()) }},
		{"the tallies", func(c *Catalog) (any, error) { return c.Tallies(t.Context(), estimateLibrary) }},
		{"the videos before a walk", func(c *Catalog) (any, error) { return c.videoStates(t.Context(), estimateLibrary) }},
		{"the files of the estimate", func(c *Catalog) (any, error) { return c.estimateFiles(t.Context(), estimateLibrary) }},
		{"the marks of the estimate", func(c *Catalog) (any, error) {
			provided, held, err := c.estimateMarks(t.Context(), estimateLibrary)
			return []any{provided, held}, err
		}},
		{"the placements", func(c *Catalog) (any, error) { return c.titlesPlacements(t.Context(), estimateLibrary) }},
		{"the earliest member of a set", func(c *Catalog) (any, error) {
			member, _, err := c.earliestSetMember(t.Context(), estimateLibrary, "set:tmdb:9")
			return member, err
		}},
	}
	for _, reader := range readers {
		t.Run(reader.name, func(t *testing.T) {
			want, err := reader.read(overHTTP)
			if err != nil {
				t.Fatal(err)
			}
			got, err := reader.read(ofAFile)
			if err != nil {
				t.Fatal(err)
			}
			if !reflect.DeepEqual(got, want) {
				t.Errorf("the rows of a file read as %+v, want %+v", got, want)
			}
			if reflect.ValueOf(want).IsZero() {
				t.Error("the catalog holds no row that this reader reads")
			}
		})
	}
}

// The recorder compares numbers of the row before it writes. An older
// message must not win because the row's numbers read as 0.
func TestTheRecorderComparesTheNumbersOfAFile(t *testing.T) {
	overHTTP, db := newSQLiteProgressStore(t)
	store := &progressStore{copy: wholeNumbers{overHTTP.copy}}
	held := outsidePlay{Player: "jellyfin", Position: 900, Duration: 3600, At: testRecordedAt.Unix(), Ended: true}
	if err := store.recordOutside(t.Context(), "outside-1", held); err != nil {
		t.Fatal(err)
	}

	for _, late := range []outsidePlay{
		{Player: "jellyfin", Position: 1800, Duration: 3600, At: held.At - 1},
		{Player: "jellyfin", Position: 1800, Duration: 3600, At: held.At},
		{Player: "jellyfin", Position: 600, Duration: 3600, At: held.At, Ended: true},
	} {
		if err := store.recordOutside(t.Context(), "outside-1", late); err != nil {
			t.Fatal(err)
		}
	}

	if row := heldPlay(t, db, "outside-1"); row.Position != 900 || row.Ended != held.At {
		t.Errorf("row = %+v, want the position and the end it had", row)
	}
	if alive, err := store.peersAlive(t.Context()); err != nil || !alive {
		t.Errorf("peersAlive = %v, %v, want the one peer", alive, err)
	}
}
