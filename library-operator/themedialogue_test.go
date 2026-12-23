package main

// What these tests read: how many lines of a subtitle file name a theme, how
// far apart they are, and the points that gives.

import (
	"fmt"
	"strings"
	"testing"
	"time"
)

// A SubRip file of one hour with one line a minute. The minutes named hold
// the phrase.
func subripOf(phrase string, minutes ...int) []byte {
	var file strings.Builder
	for minute := range 61 {
		text := "We should go."
		for _, named := range minutes {
			if named == minute {
				text = phrase
			}
		}
		at := time.Duration(minute) * time.Minute
		fmt.Fprintf(&file, "%d\n%02d:%02d:00,000 --> %02d:%02d:02,000\n%s\n\n", minute+1,
			int(at.Hours()), minute%60, int(at.Hours()), minute%60, text)
	}
	return []byte(file.String())
}

func TestDialogueCountsTheLinesOfAThemeAndTheirSpread(t *testing.T) {
	cases := []struct {
		name   string
		file   []byte
		want   dialogueSpread
		points int
	}{
		{name: "through the whole film",
			file: subripOf("It's <i>Christmas</i> Eve!", 0, 7, 13, 14, 20, 26, 31, 38, 43, 49, 55, 60),
			want: dialogueSpread{Lines: 12, Tenths: 10}, points: 4},
		{name: "through half of it", file: subripOf("Merry Christmas.", 1, 2, 7, 8, 13, 14, 19, 25),
			want: dialogueSpread{Lines: 8, Tenths: 5}, points: 3},
		{name: "in three places", file: subripOf("Merry Christmas.", 1, 2, 13, 14, 25),
			want: dialogueSpread{Lines: 5, Tenths: 3}, points: 2},
		{name: "in one scene", file: subripOf("Merry Christmas.", 30, 31, 32, 33, 34, 35),
			want: dialogueSpread{Lines: 6, Tenths: 1}, points: 0},
		{name: "in a song", file: subripOf("♪ All I want for Christmas ♪", 30),
			want: dialogueSpread{Lines: 1, Tenths: 1}, points: 0},
		{name: "in no line", file: subripOf("Good night."), want: dialogueSpread{}, points: 0},
		{name: "in an empty file", file: nil, want: dialogueSpread{}, points: 0},
	}
	for _, test := range cases {
		t.Run(test.name, func(t *testing.T) {
			evidence := countDialogue(readSubtitleCues("Tower Nine.en.srt", test.file))
			got := evidence.Themes[themeChristmas]
			if got != test.want || got.points() != test.points {
				t.Errorf("spread = %+v for %d points, want %+v for %d", got, got.points(), test.want, test.points)
			}
			if evidence.Vocabulary != themeVocabularyVersion {
				t.Errorf("vocabulary = %d, want %d", evidence.Vocabulary, themeVocabularyVersion)
			}
		})
	}
}
