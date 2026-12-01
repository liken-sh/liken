package main

// workgap.go is one heavy fact's gap as the close container of a library Job
// lists it: the videos that still need the fact, read from the Job's copy of
// the catalog with the gap query the reporter counts the gap with. The gap is
// sorted newest arrival first, so a video imported during a long backlog is
// near the front of the next list and does not wait for the whole backlog
// (worklist.go). Videos that arrived in the same second keep path order, so
// the episodes of one import sit at neighboring indexes. The arrival phase of
// the same Job stamps every video before the close container reads the gap,
// so a video with no arrival is one whose stamp failed, and it goes last.

import (
	"cmp"
	"context"
	"fmt"
	"slices"
	"strings"
	"time"
)

// One video of a gap, and the payload of its message on the bus. The size is
// the size the walk read, which is the size the probe recorded wherever the
// length comes from a probe record, because the walk takes no length from a
// record of another size. The worker compares it with the file on the volume
// before it opens the file. Listed is the time the gap counts from, so the
// worker can tell an attempt that the catalog had not read when the gap was
// taken from one the gap already took into account. The worker reads it from
// its Job, so the message does not carry it. arrived is the time the arrival
// ledger holds for the video, in Unix seconds, which orders the gap. No
// worker reads it, so the message does not carry it either.
type workItem struct {
	Path       string    `json:"path"`
	Size       int64     `json:"size"`
	DurationMs int64     `json:"durationMs"`
	Listed     time.Time `json:"-"`
	arrived    int64
}

// The length of the video, which says how many thumbnails cover it.
func (i workItem) duration() time.Duration {
	return time.Duration(i.DurationMs) * time.Millisecond
}

// One fact's gap out of the local copy of the catalog. A worker fact's gap
// query selects the path, the size, the length, and the arrival of each
// video, in that order.
func (c *Catalog) workItems(ctx context.Context, fact, library string, now time.Time,
	reopen reopenTime) ([]workItem, error) {
	var items []workItem
	err := c.stream(ctx, gapQueries[fact], gapParams(fact, library, now, reopen), func(cells []any) error {
		if len(cells) < 4 {
			return nil
		}
		path, _ := cells[0].(string)
		if path == "" {
			return nil
		}
		items = append(items, workItem{
			Path:       path,
			Size:       cellNumber(cells[1]),
			DurationMs: cellNumber(cells[2]),
			Listed:     now,
			arrived:    cellNumber(cells[3]),
		})
		return nil
	})
	if err != nil {
		return nil, fmt.Errorf("reading the %s gap of %s: %w", fact, library, err)
	}
	slices.SortFunc(items, func(a, b workItem) int {
		return cmp.Or(cmp.Compare(b.arrived, a.arrived), strings.Compare(a.Path, b.Path))
	})
	return items, nil
}
