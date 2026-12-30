package main

// Which notes of the keyboard count for the chords of a loop.

import (
	"testing"
	"time"
)

func TestTheNotesThatCountForAChord(t *testing.T) {
	t.Parallel()
	began := time.Date(2026, 12, 30, 20, 0, 0, 0, time.UTC)
	note := func(key int, from, to time.Duration) heardNote {
		end := milliseconds(to)
		return heardNote{number: key, velocity: 80, start: milliseconds(from), end: &end}
	}
	for name, c := range map[string]struct {
		channel int
		// ago is how long the note is over.
		ago  time.Duration
		want int
	}{
		"a note":                       {1, time.Second, 1},
		"the drums":                    {drumsChannel, time.Second, 0},
		"half a bar of 32 beats at 40": {1, 24 * time.Second, 1},
		"long ago":                     {1, 31 * time.Second, 0},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			book, now := newNotebook(began), began.Add(time.Minute)
			book.remember(c.channel, note(60, 0, time.Minute-c.ago), now.Add(-c.ago))
			// The next note makes room.
			book.remember(1, note(76, time.Minute-time.Second, time.Minute), now)
			if got := len(book.keysPlayed(now)) - 1; got != c.want {
				t.Errorf("%d notes count, want %d", got, c.want)
			}
		})
	}
}
