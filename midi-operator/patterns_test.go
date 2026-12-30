package main

import (
	"fmt"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
	"testing/synctest"

	"github.com/liken-sh/liken/kubernetes/conditions"
)

// What the init container writes is what the matcher reads.
func TestThePatternsOfAnImage(t *testing.T) {
	cases := []struct {
		name, file string
		want       []pattern
		reports    int
	}{
		{"a list", "patterns:\n  - { name: rock, style: rock, program: 1, beats: 4, unit: 4, quarterNotesPerMinute: 104 }\n  - { name: every-beat, program: 128 }\n",
			[]pattern{{Name: "rock", Style: "rock", Program: 1, meter: meter{4, 4}, QuarterNotesPerMinute: 104}, {Name: "every-beat", Program: 128}}, 0},
		{"broken entries", "patterns:\n  - { name: a, program: 0 }\n  - { program: 1 }\n  - { name: b, program: 1, beats: 4 }\n  - { name: c, program: 2 }\n  - { name: c, program: 3 }\n",
			[]pattern{{Name: "c", Program: 2}}, 4},
		{"an empty file", "", nil, 0},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			from, to := filepath.Join(t.TempDir(), "sequencer.yaml"), filepath.Join(t.TempDir(), "termination-log")
			must(t, os.WriteFile(from, []byte(c.file), 0o644))
			var reports []string
			must(t, readPatterns(from, to, func(line string) { reports = append(reports, line) }))
			message, _ := os.ReadFile(to)
			got, err := unpackPatterns(string(message))
			must(t, err)
			if !reflect.DeepEqual(got, c.want) || len(reports) != c.reports {
				t.Errorf("got %+v and the reports %q, want %+v and %d", got, reports, c.want, c.reports)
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
	message, count := packPatterns(patterns)
	got, err := unpackPatterns(message)
	must(t, err)
	if len(message) > longestTermination || count == mostPatterns || count < 40 || !reflect.DeepEqual(got, patterns[:count]) {
		t.Errorf("%d patterns took %d bytes, want the first ones in at most %d", count, len(message), longestTermination)
	}
	for _, broken := range []string{"%", "aGVsbG8="} {
		if _, err := unpackPatterns(broken); err == nil {
			t.Errorf("%q was read as a list", broken)
		}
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
