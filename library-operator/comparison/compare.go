package main

// compare.go finds the differences between two outcomes.

import (
	"fmt"
	"io"
	"maps"
	"regexp"
	"slices"
	"strconv"
	"strings"
)

// difference is one thing that the reference and the candidate did in two
// ways. Kind groups the differences of a report.
type difference struct {
	Kind  string `json:"kind"`
	Where string `json:"where"`
	Want  string `json:"reference,omitempty"`
	Got   string `json:"candidate,omitempty"`
}

const absent = "(nothing)"

func compare(want, got outcome) []difference {
	found := compareSteps(want.Steps, got.Steps)
	for _, table := range union(want.Tables, got.Tables) {
		found = append(found, compareTable(table, want.Tables[table], got.Tables[table])...)
	}
	for _, path := range union(want.Files, got.Files) {
		found = append(found, compareFile(path, want.Files, got.Files)...)
	}
	return found
}

func union[V any](one, other map[string]V) []string {
	names := slices.Collect(maps.Keys(one))
	for name := range other {
		if _, held := one[name]; !held {
			names = append(names, name)
		}
	}
	slices.Sort(names)
	return names
}

func compareSteps(want, got []stepOutcome) []difference {
	var found []difference
	for at, step := range want {
		if at >= len(got) {
			return append(found, difference{"containers", step.Name, "it ran", "it did not run"})
		}
		other := got[at]
		if step.Code != other.Code {
			found = append(found, difference{"exit codes", step.Name, fmt.Sprint(step.Code), fmt.Sprint(other.Code)})
		}
		if step.Failure != other.Failure {
			found = append(found, difference{"failures of a phase", step.Name, step.Failure, other.Failure})
		}
		for _, line := range without(other.Named, step.Named) {
			found = append(found, difference{"names of the library in a log", step.Name, absent, line})
		}
		found = append(found, compareLists("requests", step.Name, step.Requests, other.Requests)...)
		found = append(found, compareLists("messages on the bus", step.Name, inSequence(step.Messages), inSequence(other.Messages))...)
		found = append(found, compareLists("calls of a tool", step.Name, step.Tools, other.Tools)...)
	}
	return found
}

// A Job publishes a list of work as one message for each item, with the
// number of the item at the end of the topic.
var numberedTopic = regexp.MustCompile(`^(\S*/)(\d+) `)

// inSequence writes "next" for a number that follows the one before it in the
// same list. So an item that only one side has is one difference, and not one
// for each item after it.
func inSequence(messages []string) []string {
	expected := map[string]int{}
	lines := slices.Clone(messages)
	for at, line := range lines {
		parts := numberedTopic.FindStringSubmatch(line)
		if parts == nil {
			continue
		}
		if parts[2] == strconv.Itoa(expected[parts[1]]) {
			lines[at] = parts[1] + "next " + strings.TrimPrefix(line, parts[0])
			expected[parts[1]]++
		}
	}
	return lines
}

// compareLists compares two lists whose order counts. The order is that of the
// lines that both have.
func compareLists(kind, where string, want, got []string) []difference {
	if slices.Equal(want, got) {
		return nil
	}
	missing, extra := without(want, got), without(got, want)
	var found []difference
	one, other := without(want, missing), without(got, extra)
	for at := range one {
		if one[at] != other[at] {
			found = append(found, difference{"order of " + kind, fmt.Sprintf("%s, number %d of %d", where, at+1, len(one)), one[at], other[at]})
			break
		}
	}
	// A line of one side and a line of the other that start with the same two
	// words are one thing that the programs did in two ways.
	for _, line := range missing {
		one := difference{kind, where, line, absent}
		if at := slices.IndexFunc(extra, func(other string) bool { return start(other) == start(line) }); at >= 0 {
			one.Got = extra[at]
			extra = slices.Delete(extra, at, at+1)
		}
		found = append(found, one)
	}
	for _, line := range extra {
		found = append(found, difference{kind, where, absent, line})
	}
	return found
}

func start(line string) string {
	words := strings.SplitN(line, " ", 3)
	first, _, _ := strings.Cut(strings.Join(words[:min(2, len(words))], " "), "?")
	return first
}

// without returns the lines of one list that the other does not have, or has
// fewer times.
func without(list, other []string) []string {
	count := map[string]int{}
	for _, line := range other {
		count[line]++
	}
	var left []string
	for _, line := range list {
		if count[line]--; count[line] < 0 {
			left = append(left, line)
		}
	}
	return left
}

func compareTable(table string, want, got map[string]map[string]string) []difference {
	var found []difference
	for _, key := range union(want, got) {
		one, held := want[key]
		other, alsoHeld := got[key]
		switch {
		case !held:
			found = append(found, difference{"rows of " + table, key, absent, rowText(other)})
			continue
		case !alsoHeld:
			found = append(found, difference{"rows of " + table, key, rowText(one), absent})
			continue
		}
		for _, column := range union(one, other) {
			if one[column] == other[column] {
				continue
			}
			value, form, _ := strings.Cut(one[column], formMark)
			otherValue, otherForm, _ := strings.Cut(other[column], formMark)
			if value != otherValue {
				found = append(found, difference{table + "." + column, key, value, otherValue})
			} else {
				found = append(found, difference{"form of JSON in " + table + "." + column, key, form, otherForm})
			}
		}
	}
	return found
}

func rowText(row map[string]string) string {
	var parts []string
	for _, column := range union(row, nil) {
		value, _, _ := strings.Cut(row[column], formMark)
		parts = append(parts, column+"="+value)
	}
	return strings.Join(parts, " ")
}

func compareFile(path string, want, got map[string]file) []difference {
	one, held := want[path]
	other, alsoHeld := got[path]
	switch {
	case !held:
		return []difference{{"files", path, absent, other.Kind + " " + other.Content}}
	case !alsoHeld:
		return []difference{{"files", path, one.Kind + " " + one.Content, absent}}
	}
	var found []difference
	for _, part := range []difference{{"kinds of files", path, one.Kind, other.Kind}, {"modes of files", path, one.Mode, other.Mode},
		{"owners of files", path, one.Owner, other.Owner}, {"times of files", path, one.Time, other.Time}, {"bytes of files", path, one.Content, other.Content}} {
		if part.Want != part.Got {
			found = append(found, part)
		}
	}
	return found
}

// changes are what a run did to the state before it: the rows and the files,
// and a file that was written again with the same bytes.
func changes(before, after outcome) []difference {
	before.Steps, after.Steps = nil, nil
	var found []difference
	for _, one := range compare(before, after) {
		// Each run has a row of its own.
		if one.Kind != "rows of runs" && !strings.HasPrefix(one.Kind, "runs.") {
			found = append(found, one)
		}
	}
	for path, one := range before.Files {
		if other, held := after.Files[path]; held && !one.exact.Equal(other.exact) && one.Time == other.Time {
			found = append(found, difference{"files written again", path, one.exact.String(), other.exact.String()})
		}
	}
	return found
}

// report writes the differences by kind, with some of each.
func report(out io.Writer, found []difference, examples int) {
	kinds := map[string][]difference{}
	for _, one := range found {
		kinds[one.Kind] = append(kinds[one.Kind], one)
	}
	for _, kind := range union(kinds, nil) {
		fmt.Fprintf(out, "  %s: %d\n", kind, len(kinds[kind]))
		if examples == 0 {
			continue
		}
		for at, one := range kinds[kind] {
			if at == examples {
				fmt.Fprintf(out, "    and %d more\n", len(kinds[kind])-examples)
				break
			}
			want, got := around(one.Want, one.Got)
			fmt.Fprintf(out, "    %s\n      reference: %s\n      candidate: %s\n", one.Where, want, got)
		}
	}
}

// reportStopped prints why the candidate stopped early, where it did, because
// then every row and every file that it didn't write is a difference. It
// returns whether a container stopped.
func reportStopped(out io.Writer, want, got []stepOutcome) bool {
	stopped := false
	for at, one := range got {
		if at >= len(want) || one.Code == want[at].Code && one.Failure == want[at].Failure {
			continue
		}
		stopped = true
		lines := strings.Split(strings.TrimSpace(one.used.Output), "\n")
		fmt.Fprintf(out, "  %s of the candidate stopped with the exit code %d. The end of its log:\n", one.Name, one.Code)
		for _, line := range lines[max(0, len(lines)-5):] {
			fmt.Fprintf(out, "    %s\n", line)
		}
	}
	return stopped
}

// around cuts two long texts to the part where they start to differ.
func around(want, got string) (string, string) {
	const width = 300
	from := 0
	for from < min(len(want), len(got)) && want[from] == got[from] {
		from++
	}
	if from = max(0, from-60); len(want) <= width && len(got) <= width {
		from = 0
	}
	cut := func(text string) string {
		text = text[min(from, len(text)):]
		if len(text) > width {
			text = text[:width] + "..."
		}
		if from > 0 {
			text = "..." + text
		}
		return strings.ToValidUTF8(text, "?")
	}
	return cut(want), cut(got)
}
