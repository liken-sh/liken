package main

import (
	"bytes"
	"strings"
	"testing"
)

func TestOnlyWhatBothHandledIsComparedAfterALimit(t *testing.T) {
	side := func(output string, items ...string) outcome {
		rows := map[string]map[string]string{}
		for _, item := range items {
			rows[`"`+item+`" "probe"`] = map[string]string{"item": `"` + item + `"`}
		}
		return outcome{Steps: []stepOutcome{{Name: "shows/probe", used: ended{Output: output}}}, Tables: map[string]map[string]map[string]string{"attempts": rows}}
	}
	found := []difference{{"files.width", `"media/shows" "a.mkv"`, "1", "2"}, {"files.width", `"media/shows" "b.mkv"`, "0", "2"}}
	for name, test := range map[string]struct {
		output string
		left   int
	}{
		"a limit":  {"the probe phase reached its time limit of 15m0s\n", 1},
		"no limit": {"", 2},
	} {
		t.Run(name, func(t *testing.T) {
			var out bytes.Buffer
			rest := withoutUnfinished(&out, side(test.output, "a.mkv"), side("", "a.mkv", "b.mkv"), found)
			if len(rest) != test.left || rest[0] != found[0] || strings.Contains(out.String(), "shows/probe reached") != (test.left == 1) {
				t.Errorf("rest = %+v, and it says %q", rest, out.String())
			}
		})
	}
}
