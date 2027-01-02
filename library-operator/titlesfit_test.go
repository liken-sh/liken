package main

import (
	"testing"
)

func TestWhenALibraryFitsAModel(t *testing.T) {
	cases := []struct {
		name   string
		marked titlesMarked
		fitted int
		due    bool
	}{
		{name: "too few videos", marked: titlesMarked{Videos: 99, Groups: 60}},
		{name: "one long series", marked: titlesMarked{Videos: 400, Groups: 1}},
		{name: "the first fit", marked: titlesMarked{Videos: 100, Groups: 30}, due: true},
		{name: "a model of nearly as many", marked: titlesMarked{Videos: 149, Groups: 40}, fitted: 100},
		{name: "half as many again", marked: titlesMarked{Videos: 150, Groups: 40}, fitted: 100, due: true},
	}
	for _, test := range cases {
		t.Run(test.name, func(t *testing.T) {
			if due := titlesFitDue(test.marked, test.fitted); due != test.due {
				t.Errorf("due = %v, want %v", due, test.due)
			}
		})
	}
}

// A report wakes a pass when the count passes the floor of a first fit and
// each time it has grown by a quarter, and not for each video between.
func TestTheMarkedCountWakesAPassAtEachStep(t *testing.T) {
	cases := []struct {
		name          string
		before, after titlesMarked
		acts          bool
	}{
		{name: "under the floor", before: titlesMarked{Videos: 40, Groups: 12}, after: titlesMarked{Videos: 41, Groups: 12}},
		{name: "over the floor", before: titlesMarked{Videos: 99, Groups: 30}, after: titlesMarked{Videos: 100, Groups: 30},
			acts: true},
		{name: "one more video", before: titlesMarked{Videos: 100, Groups: 30}, after: titlesMarked{Videos: 101, Groups: 30}},
		{name: "a quarter more", before: titlesMarked{Videos: 124, Groups: 30}, after: titlesMarked{Videos: 126, Groups: 30},
			acts: true},
	}
	for _, test := range cases {
		t.Run(test.name, func(t *testing.T) {
			acts := actsOn(libraryReport{TitlesMarked: test.before}, libraryReport{TitlesMarked: test.after})
			if acts != test.acts {
				t.Errorf("acts = %v, want %v", acts, test.acts)
			}
		})
	}
}
