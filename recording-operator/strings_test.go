package main

// Strings that somebody plucks and strums, with what the tuner and the chord finder said about
// them.

import (
	"encoding/json"
	"os"
	"slices"
	"strconv"
	"strings"
	"testing"
	"time"
)

// tunedStrings is what the tuner heard in a sound, 20 times a second. hertz is 0
// without a pitch, and several has the places in hertz whose pitch is the one of a chord.
//
// testdata/tuner-strings.jsonl has the answers of the detector that the tuner had in Go. No test of
// recorder/ makes these sounds, because they come from Go's random numbers. Its tests compare the
// detector there with the one in Go on the sounds of recorder/testdata/tuner-sounds.jsonl.
type tunedStrings struct {
	Sound   string    `json:"sound"`
	Hertz   []float64 `json:"hertz"`
	Several []int     `json:"several"`
}

func tunedStringsOf(t *testing.T, sound string) tunedStrings {
	t.Helper()
	body, err := os.ReadFile("testdata/tuner-strings.jsonl")
	if err != nil {
		t.Fatalf("reading what the tuner heard: %v", err)
	}
	for line := range strings.Lines(string(body)) {
		var each tunedStrings
		if err := json.Unmarshal([]byte(line), &each); err != nil {
			t.Fatalf("decoding what the tuner heard: %v", err)
		}
		if each.Sound == sound {
			return each
		}
	}
	t.Fatalf("nobody recorded what the tuner heard of %s", sound)
	return tunedStrings{}
}

// chordsOfStrings returns the lines of the chord finder about a sound. The time in them counts from
// its start. The program in recorder/ wrote the file (recorder/src/chords/tests/strings.rs).
func chordsOfStrings(t *testing.T, sound string) (lines []chordLine) {
	t.Helper()
	body, err := os.ReadFile("recorder/testdata/chords-of-strings.jsonl")
	if err != nil {
		t.Fatalf("reading what the chord finder said: %v", err)
	}
	for text := range strings.Lines(string(body)) {
		var each struct {
			Sound string          `json:"sound"`
			Says  json.RawMessage `json:"says"`
		}
		if err := json.Unmarshal([]byte(text), &each); err != nil {
			t.Fatalf("decoding what the chord finder said: %v", err)
		}
		if each.Sound != sound {
			continue
		}
		line, err := readChordLine(each.Says)
		if err != nil {
			t.Fatal(err)
		}
		lines = append(lines, line)
	}
	if len(lines) == 0 {
		t.Fatalf("the chord finder said nothing about %s", sound)
	}
	return lines
}

// placeAfter is what the tuner's place had from a time after the strike on.
type placeAfter struct {
	entry int
	since time.Duration
	what  string
}

// inThePlace has 2 seconds for each strum of a sound, and says what the tuner's place had.
func inThePlace(t *testing.T, name string) (had []placeAfter) {
	t.Helper()
	const block = time.Second / 20
	lines, began := chordsOfStrings(t, name), time.Unix(1_000_000, 0)
	tuner, feed, place, note, last := tunedStringsOf(t, name), &chordFeed{}, tunersPlace{}, 0, ""
	for index, hertz := range tuner.Hertz {
		since := time.Duration(index+1) * block
		now := began.Add(since)
		for len(lines) > 0 && time.Duration(lines[0].Time) <= since {
			feed.hear(lines[0], now)
			lines = lines[1:]
		}
		is := 0
		if hertz > 0 {
			note = pitchOf(hertz, 440, note).Note
			is = note
		}
		what, _, isNote := place.look(now, feed.take().of("guitar"), is, slices.Contains(tuner.Several, index))
		if isNote {
			what = strconv.Itoa(is)
		}
		if what != "" && what != last {
			last = what
			had = append(had, placeAfter{int(since / (2 * time.Second)), since % (2 * time.Second), what})
		}
	}
	return had
}

func TestStringsInTheTunersPlace(t *testing.T) {
	t.Parallel()
	for name, want := range map[string]string{
		"chords":               "Am F C G Em",
		"tuning all strings":   "40 45 50 55 59 64",
		"a melody":             "57 59 60 62 64",
		"strings after chords": "Am C 50 55",
		"chords after strings": "45 50 G C",
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			var names []string
			for _, had := range inThePlace(t, name) {
				names = append(names, had.what)
			}
			if got := strings.Join(names, " "); got != want {
				t.Errorf("the tuner's place had %q, want %q", got, want)
			}
		})
	}
}

// Somebody who changes chords each second reads each name while it still sounds. The first chord
// after a silence takes longer, because the finder isn't sure of it yet.
func TestAChordIsInTheTunersPlaceSoonAfterTheStrum(t *testing.T) {
	t.Parallel()
	had := inThePlace(t, "four chords")
	if len(had) != 4 {
		t.Fatalf("the place had %v, want one name for each chord", had)
	}
	for _, each := range had[1:] {
		if each.since > 400*time.Millisecond {
			t.Errorf("%s is there %v after the strum, want 0.4 s at most", each.what, each.since)
		}
	}
}
