package main

import (
	"bytes"
	"compress/gzip"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
	"testing/synctest"

	"github.com/liken-sh/liken/kubernetes/conditions"
)

// packed is the termination message of a container that read this list.
func packed(patterns ...pattern) string {
	message, _ := playlist{patterns: patterns}.pack(longestTermination)
	return message
}

// What the init container writes is what the matcher reads.
func TestThePatternsOfAnImage(t *testing.T) {
	cases := []struct {
		name, file string
		want       []pattern
		forms      []form
		reports    int
	}{
		{"a list", "patterns:\n  - { name: rock, style: rock, program: 1, beats: 4, unit: 4, quarterNotesPerMinute: 104 }\n  - { name: every-beat, program: 128 }\n",
			[]pattern{{Name: "rock", Style: "rock", Program: 1, meter: meter{4, 4}, QuarterNotesPerMinute: 104}, {Name: "every-beat", Program: 128}}, nil, 0},
		{"forms", "patterns:\n  - { name: rock, style: rock, program: 1, form: plain }\n  - { name: shuffle, program: 2 }\n" +
			"forms:\n  - { name: plain, number: 1 }\n  - { name: signpost, number: 127, beats: 4, unit: 4, defaultFor: [rock, pop] }\n",
			[]pattern{{Name: "rock", Style: "rock", Program: 1, Form: "plain"}, {Name: "shuffle", Program: 2}},
			[]form{{Name: "plain", Number: 1}, {Name: "signpost", Number: 127, meter: meter{4, 4}, DefaultFor: []string{"rock", "pop"}}}, 0},
		{"broken forms", "patterns:\n  - { name: rock, program: 1, form: a }\nforms:\n  - { name: a, number: 0 }\n  - { name: b, number: 128 }\n  - { number: 1 }\n" +
			"  - { name: c, number: 1, unit: 4 }\n  - { name: d, number: 2 }\n  - { name: d, number: 3 }\n",
			[]pattern{{Name: "rock", Program: 1}}, []form{{Name: "d", Number: 2}}, 6},
		{"forms without a pattern", "forms:\n  - { name: plain, number: 1 }\n", nil, nil, 1},
		{"broken entries", "patterns:\n  - { name: a, program: 0 }\n  - { program: 1 }\n  - { name: b, program: 1, beats: 4 }\n  - { name: c, program: 2 }\n  - { name: c, program: 3 }\n",
			[]pattern{{Name: "c", Program: 2}}, nil, 4},
		{"an empty file", "", nil, nil, 0},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			from, to := filepath.Join(t.TempDir(), "sequencer.yaml"), filepath.Join(t.TempDir(), "termination-log")
			must(t, os.WriteFile(from, []byte(c.file), 0o644))
			var reports []string
			must(t, readPatterns(from, to, func(line string) { reports = append(reports, line) }))
			message, _ := os.ReadFile(to)
			got, err := unpackPlaylist(string(message))
			must(t, err)
			if want := (playlist{c.want, c.forms}); !reflect.DeepEqual(got, want) || len(reports) != c.reports {
				t.Errorf("got %+v and the reports %q, want %+v and %d", got, reports, want, c.reports)
			}
		})
	}
}

func TestAnImageWithoutPatternsStillPlays(t *testing.T) {
	directory := t.TempDir()
	to := filepath.Join(directory, "termination-log")
	must(t, readPatterns(filepath.Join(directory, "none.yaml"), to, func(line string) { t.Errorf("reported %q", line) }))
	reports := 0
	must(t, readPatterns(directory, to, func(string) { reports++ }))
	if reports != 1 {
		t.Errorf("a file that can't be read made %d reports, want 1", reports)
	}
}

// The kubelet cuts a termination message at 4,096 bytes, so a list that is
// too long loses its end and not its form.
func TestALongListFitsTheTerminationMessage(t *testing.T) {
	var patterns []pattern
	for number := range mostPatterns {
		name := ""
		for part := range 7 {
			name += hashOf(fmt.Sprint(number, part))
		}
		patterns = append(patterns, pattern{Name: name, Program: number + 1})
	}
	long := playlist{patterns, []form{{Name: "plain", Number: 1}}}
	message, lost := long.pack(longestTermination)
	got, err := unpackPlaylist(message)
	must(t, err)
	count := len(got.patterns)
	if len(message) > longestTermination || lost == "" || count == mostPatterns || count < 40 || !reflect.DeepEqual(got, playlist{patterns[:count], long.forms}) {
		t.Errorf("%d patterns took %d bytes with the report %q, want the first ones in at most %d, and the form", count, len(message), lost, longestTermination)
	}
	for _, broken := range []string{"%", "aGVsbG8="} {
		if _, err := unpackPlaylist(broken); err == nil {
			t.Errorf("%q was read as a list", broken)
		}
	}
}

// Forms are worth less than patterns. Somebody's list can have a hundred of them.
func TestTooManyFormsLeaveRoomForThePatterns(t *testing.T) {
	list := playlist{patterns: []pattern{{Name: "rock", Program: 1}}}
	for number := range mostForms {
		name := ""
		for part := range 7 {
			name += hashOf(fmt.Sprint(number, part))
		}
		list.forms = append(list.forms, form{Name: name, Number: number + 1})
	}
	message, lost := list.pack(longestTermination)
	got, err := unpackPlaylist(message)
	must(t, err)
	if !strings.Contains(lost, "the forms") || !reflect.DeepEqual(got, playlist{patterns: list.patterns}) {
		t.Errorf("the list is %+v with the report %q, want the pattern alone", got, lost)
	}
	if message, lost := list.pack(8); message != "" || !strings.Contains(lost, "the whole list") {
		t.Errorf("a message of 8 bytes is %q with the report %q, want none", message, lost)
	}
}

// unpackAsTheLastRelease is unpackPatterns of the release 2027.01.01-001.
func unpackAsTheLastRelease(t *testing.T, message string) []map[string]any {
	t.Helper()
	packed, err := base64.StdEncoding.DecodeString(message)
	must(t, err)
	reader, err := gzip.NewReader(bytes.NewReader(packed))
	must(t, err)
	body, err := io.ReadAll(reader)
	must(t, err)
	var patterns []map[string]any
	must(t, json.Unmarshal(body, &patterns))
	return patterns
}

// After a rollback, the last release reads the message of a container that this
// one ran. It wants a list with an entry for each pattern and nothing else.
func TestTheLastReleaseReadsAListWithForms(t *testing.T) {
	message, _ := playlist{
		[]pattern{{Name: "rock", Program: 1, Form: "plain"}, {Name: "shuffle", Program: 2}}, []form{{Name: "plain", Number: 1}},
	}.pack(longestTermination)
	got := unpackAsTheLastRelease(t, message)
	if len(got) != 2 || got[0]["name"] != "rock" || got[0]["program"] != 1.0 || got[1]["name"] != "shuffle" || got[1]["program"] != 2.0 {
		t.Errorf("the last release reads %+v, want the two patterns", got)
	}
}

// The file is somebody else's, and the init container has 64 MiB.
func TestAListThatIsRefused(t *testing.T) {
	entry := "  - { name: a, program: 1 }\n"
	cases := []struct{ name, file, want string }{
		{"too large", "patterns:\n" + strings.Repeat(entry, largestList/len(entry)+1), "65536"},
		{"no YAML", "patterns: [", "yaml"},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				from, to := filepath.Join(t.TempDir(), "sequencer.yaml"), filepath.Join(t.TempDir(), "termination-log")
				must(t, os.WriteFile(from, []byte(c.file), 0o644))
				must(t, readPatterns(from, to, func(string) {}))
				message, err := os.ReadFile(to)
				must(t, err)
				w := cast(t, nil)
				w.runPod(t, "drums")
				w.setPodStatus("drums", runs(0, up, string(message)))
				w.expectReady(t, conditions.False, reasonPatternsRefused, "/sequencer.yaml", c.want)
			})
		})
	}
}
