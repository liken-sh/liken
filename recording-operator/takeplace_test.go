package main

import (
	"slices"
	"testing"
	"time"
)

func TestTheStretchesOfATake(t *testing.T) {
	t.Parallel()
	// The files began at the position 1000000, and the place 0 went out at the
	// position 1480000, 10 seconds later.
	files := filesClock{ID: 1, Cookie: 7, Position: 1480000, Frame: 480000}
	start := playerAnchor{ID: 1, Cookie: 7, Position: 1480000, Doubt: .1}
	at := func(place, moved int64, doubt float64) playerAnchor {
		return playerAnchor{At: place, ID: 1, Cookie: 7, Position: 1480000 + place + moved, Doubt: doubt}
	}
	other := start
	other.Cookie = 8
	cases := []struct {
		name    string
		placing placing
		begin   int64
		want    []stretch
	}{
		{"no break", placing{anchors: []playerAnchor{start}, clocks: []filesClock{files}}, 0, []stretch{{480000, 96000, 0}}},
		{"the round trip", placing{anchors: []playerAnchor{start}, clocks: []filesClock{files}, late: 6 * time.Millisecond}, 0, []stretch{{480288, 96000, 0}}},
		{"a beginning before the start", placing{anchors: []playerAnchor{start}, clocks: []filesClock{files}}, -48000, []stretch{{432000, 144000, -48000}}},
		{"a beginning before the files", placing{anchors: []playerAnchor{start}, clocks: []filesClock{files}}, -528000, []stretch{{0, 576000, -480000}}},
		{"another anchor that agrees", placing{anchors: []playerAnchor{start, at(48000, 20, .4)}, clocks: []filesClock{files}}, 0, []stretch{{480000, 96000, 0}}},
		{"another anchor that is surer", placing{anchors: []playerAnchor{start, at(48000, 20, .05)}, clocks: []filesClock{files}}, 0, []stretch{{480020, 96000, 0}}},
		{"an anchor after a break", placing{anchors: []playerAnchor{start, at(48000, 480, .1)}, clocks: []filesClock{files}}, 0, []stretch{{480000, 48000, 0}, {528480, 48000, 48000}}},
		{"files after a gap", placing{anchors: []playerAnchor{start}, clocks: []filesClock{files, {ID: 1, Cookie: 7, Position: 1528000, Frame: 528960}}}, 0, []stretch{{480000, 48000, 0}, {528960, 48000, 48000}}},
		{"another run of PipeWire", placing{anchors: []playerAnchor{other}, clocks: []filesClock{files}}, 0, nil},
		{"no anchor", placing{clocks: []filesClock{files}}, 0, nil},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			c.placing.fileRate, c.placing.songRate = songRate, songRate
			got := c.placing.stretches(c.begin, 96000)
			if !slices.Equal(got, c.want) {
				t.Errorf("the stretches are %+v, want %+v", got, c.want)
			}
		})
	}
}

func TestOnlyABreakIsANewClock(t *testing.T) {
	t.Parallel()
	first := filesClock{ID: 1, Cookie: 7, Position: 48000, Frame: 0}
	cases := []struct {
		name string
		next filesClock
		want int
	}{
		{"the next line", filesClock{ID: 1, Cookie: 7, Position: 96000, Frame: 48000}, 1},
		{"a gap of half a millisecond", filesClock{ID: 1, Cookie: 7, Position: 96000, Frame: 48024}, 1},
		{"a gap of 10 milliseconds", filesClock{ID: 1, Cookie: 7, Position: 96000, Frame: 48480}, 2},
		{"another clock", filesClock{ID: 2, Cookie: 7, Position: 96000, Frame: 48000}, 2},
		{"another run of PipeWire", filesClock{ID: 1, Cookie: 8, Position: 96000, Frame: 48000}, 2},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			p := placing{fileRate: songRate, songRate: songRate}
			p.hearClock(first)
			p.hearClock(c.next)
			if len(p.clocks) != c.want {
				t.Errorf("there are %d clocks, want %d", len(p.clocks), c.want)
			}
		})
	}
}

func TestTheTimeOfTheTwoLinesGivesAPlace(t *testing.T) {
	t.Parallel()
	files := filesClock{ID: 1, Cookie: 7, Position: 480000, Nanoseconds: 5_000_000_000, Frame: 96000}
	anchor, known := anchorByTime(playerState{Now: 5500, At: new(int64(1000))}, files, songRate)
	if !known || anchor.At != 1000 || anchor.Position != 504000 || anchor.Doubt <= surePlace {
		t.Errorf("the anchor is %+v, %v, want the position half a second later, and a doubt", anchor, known)
	}
	if _, known := anchorByTime(playerState{Now: 5500}, files, songRate); known {
		t.Error("a line without a place gives one")
	}
}
