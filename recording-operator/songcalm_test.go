package main

// What the chord finder said about a song that somebody made up for it, and what the live
// view shows of it.

import (
	"bytes"
	"os"
	"slices"
	"strings"
	"testing"
	"time"
)

// Near a change, the finder isn't sure for a moment, and says the chord of before only
// when it knows where that ended. A person sees one chord after the other.
func TestARealSongIsCalm(t *testing.T) {
	t.Parallel()
	for name, want := range map[string][]string{
		// People hear the phone itself, and the finder never knows the next chord.
		"testdata/chords-direct.jsonl": strings.Fields(`>C|? >Am|? >F|? >C|? >G|? >Am|? >F|? >C|? >G|? >D|? >A|?`),
		"testdata/chords-split.jsonl":  strings.Fields(`>D|+Em >Em|+C >C|+Am >Am|+F >F|+C >C|+G >G|+Am >Am|+F >F|+C >C|+G`),
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			states := replayed(t, name)
			var got []string
			for _, state := range states {
				got = append(got, state.nowAndNext)
			}
			if !slices.Equal(got, want) {
				t.Errorf("somebody sees\n%q, want\n%q", got, want)
			}
			// The piece begins and ends in the middle of a chord.
			for _, state := range states[1 : len(states)-1] {
				if state.lasts < 500*time.Millisecond {
					t.Errorf("%q is there for %s", state.line, state.lasts)
				}
			}
		})
	}
}

type shownState struct {
	line, nowAndNext string
	lasts            time.Duration
}

// replayed gives what the page shows, in steps of 50 ms.
func replayed(t *testing.T, path string) []shownState {
	t.Helper()
	text, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	const step = 50 * time.Millisecond
	e, feed := newEvening(t), &chordFeed{}
	var states []shownState
	look := func(now time.Time) {
		e.f.now, e.f.chords = now, feed.take()
		line := e.drawn().Loop
		shown := loopLine(line)
		if last := len(states) - 1; last >= 0 && states[last].line == shown {
			states[last].lasts += step
			return
		}
		states = append(states, shownState{shown, strings.Join(strings.Split(shown, "|")[pastOnLine:], "|"), step})
	}
	now := time.Time{}
	for text := range bytes.Lines(text) {
		line, err := readChordLine(text)
		if err != nil {
			t.Fatal(err)
		}
		at := time.Unix(0, line.Time)
		for ; !now.IsZero() && now.Before(at); now = now.Add(step) {
			look(now)
		}
		feed.hear(line, at)
		now = at
	}
	return states
}
