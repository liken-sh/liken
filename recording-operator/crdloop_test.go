package main

import (
	"strings"
	"testing"

	"github.com/liken-sh/liken/recording-operator/recording"
)

const noBarOfALoop = "is no bar of a loop: want one chord, two with one space between them, or an empty text when the chord before goes on. A chord is a letter from A to G, with # or b after it if it needs one, and its kind, as in Am, F#m7, C/E, or A5"

func TestTheSchemaOfALoop(t *testing.T) {
	t.Parallel()
	const at = "startAt: '2026-12-30T20:14:07Z'"
	bars := func(count int) string {
		return "[" + strings.TrimSuffix(strings.Repeat("Am, ", count), ", ") + "]"
	}
	cases := []struct{ name, loop, want string }{
		{"one bar", "bars: [Am]", ""},
		{"every field", "bars: [Am, F, C G, '', 'F#m7b5/C', 'Bb+ A5', Am], begins: {" + at + ", bar: 7}, learn: {" + at + ", bar: 15, length: 4, heard: [Am, '']}, listen: {" + at + ", enterAt: 42}, off: true", ""},
		{"what the keys leave behind", "off: true", ""},
		{"teaching before there is a loop", "learn: {" + at + ", bar: 1, length: 32}", ""},
		{"32 bars", "bars: " + bars(32), ""},
		{"33 bars", "bars: " + bars(33), "must have at most 32 items"},
		{"no bar", "bars: []", "should have at least 1 items"},
		{"a word", "bars: [Am, verse]", `"verse" ` + noBarOfALoop},
		{"the German B", "bars: [H7]", `"H7" ` + noBarOfALoop},
		{"a small letter", "bars: [am]", `"am" ` + noBarOfALoop},
		{"three chords", "bars: [C G Am]", `"C G Am" ` + noBarOfALoop},
		{"two spaces", "bars: ['C  G']", `"C  G" ` + noBarOfALoop},
		{"a space at the end", "bars: ['C ']", `"C " ` + noBarOfALoop},
		{"a word that somebody taught", "learn: {" + at + ", bar: 1, length: 4, heard: [what]}", `"what" ` + noBarOfALoop},
		{"more bars than the loop will have", "learn: {" + at + ", bar: 1, length: 1, heard: [Am, F]}", "heard has more bars than the loop: want at most length"},
		{"a loop that begins nowhere", "begins: {" + at + "}", "bar"},
		{"a loop that begins before the first bar", "begins: {" + at + ", bar: 0}", "bar"},
		{"a loop that begins in no start", "begins: {bar: 1}", "startAt"},
		{"a clock that waits for the first chord", "listen: {" + at + "}", ""},
		{"a first chord before the count-in", "listen: {" + at + ", enterAt: 0}", "enterAt"},
		{"a first chord in no start", "listen: {enterAt: 1}", "startAt"},
		{"a new loop without a length", "learn: {" + at + ", bar: 1}", "length"},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			next := withSpecYAML(t, "{"+minimalSpec+", clock: {loop: {"+c.loop+"}}}")
			next["kind"] = recording.RecorderKind
			expectErrors(t, validateObject(t, next, nil), c.want)
		})
	}
}
