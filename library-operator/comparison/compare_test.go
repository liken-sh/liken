package main

import (
	"bytes"
	"maps"
	"slices"
	"strings"
	"testing"
	"time"
)

var testBegan = time.Date(2027, 3, 4, 5, 0, 0, 0, time.UTC)

// Two ways to write one value.
func TestTheSameValueIsTheSameText(t *testing.T) {
	for name, pair := range map[string][2]string{
		"JSON in another order":   {columnText(`{"a":1,"b":[1.5,"x"]}`, testBegan), columnText("{ \"b\": [1.50, \"\\u0078\"],\n \"a\": 1 }", testBegan)},
		"YAML with other quotes":  {contentText("a.yaml", []byte("a: x\nb: [1, 2]\n"), testBegan), contentText("a.yaml", []byte("b:\n  - 1\n  - 2\na: \"x\"\n"), testBegan)},
		"two times of this run":   {columnText(testBegan.Add(time.Second).UnixNano(), testBegan), columnText(testBegan.Add(time.Minute).UnixNano(), testBegan)},
		"a time in whole seconds": {columnText(testBegan.Unix(), testBegan), columnText(testBegan.Add(time.Hour).Unix(), testBegan)},
		"a time as a text":        {columnText("2027-03-04T05:00:01Z", testBegan), columnText("2027-03-04T05:07:00.5Z", testBegan)},
		"a time in YAML":          {contentText("a.yaml", []byte("at: 2027-03-04T05:00:01Z\n"), testBegan), contentText("a.yaml", []byte("at: 2027-03-04T06:00:00Z\n"), testBegan)},
	} {
		t.Run(name, func(t *testing.T) {
			if pair[0] != pair[1] {
				t.Errorf("%s is not %s", pair[0], pair[1])
			}
		})
	}
}

func TestAnotherValueIsAnotherText(t *testing.T) {
	for name, pair := range map[string][2]string{
		"a number and a text":             {columnText(int64(1), testBegan), columnText("1", testBegan)},
		"a whole number and a real one":   {columnText(int64(1), testBegan), columnText(1.0, testBegan)},
		"null and an empty text":          {columnText(nil, testBegan), columnText("", testBegan)},
		"a text and its bytes":            {columnText("a", testBegan), columnText([]byte("a"), testBegan)},
		"lists in another order":          {columnText(`[1,2]`, testBegan), columnText(`[2,1]`, testBegan)},
		"a time before and in this run":   {columnText(testBegan.Add(-time.Minute).Unix(), testBegan), columnText(testBegan.Unix(), testBegan)},
		"two times of the library":        {columnText(int64(1546791778), testBegan), columnText(int64(1546791779), testBegan)},
		"an .nfo file with another space": {contentText("a.nfo", []byte("<a/>"), testBegan), contentText("a.nfo", []byte("<a />"), testBegan)},
		"YAML with another type":          {contentText("a.yaml", []byte("a: true\n"), testBegan), contentText("a.yaml", []byte("a: \"true\"\n"), testBegan)},
		"two YAML files that are broken":  {contentText("a.yaml", []byte("a: [\n"), testBegan), contentText("a.yaml", []byte("a: [[\n"), testBegan)},
	} {
		t.Run(name, func(t *testing.T) {
			if pair[0] == pair[1] {
				t.Errorf("both are %s", pair[0])
			}
		})
	}
}

func TestTheFormOfJSONIsComparedApart(t *testing.T) {
	for name, pair := range map[string][2]string{
		"an escape":             {`{"a":"x \u0026 y"}`, `{"a":"x & y"}`},
		"a whole number":        {`{"a":7,"b":[1]}`, `{"a":7.0,"b":[1]}`},
		"another order":         {`{"a":1,"b":2}`, `{"b":2,"a":1}`},
		"a time and its spaces": {`{"a": 1804136400}`, `{"a":1804136401}`},
	} {
		t.Run(name, func(t *testing.T) {
			row := func(text string) map[string]map[string]string {
				return map[string]map[string]string{"x": {"body": cellText(text, testBegan)}}
			}
			found := compareTable("movies", row(pair[0]), row(pair[1]))
			if len(found) != 1 || found[0].Kind != "form of JSON in movies.body" {
				t.Errorf("compareTable = %+v, want one difference of the form", found)
			}
			if found := compareTable("movies", row(pair[0]), row(pair[0])); len(found) != 0 {
				t.Errorf("compareTable of a row with itself = %+v", found)
			}
		})
	}
}

func TestATimeOfAProgramIsNoFormOfJSON(t *testing.T) {
	if one, other := jsonForm(`{"a":1804136400,"b":1}`, testBegan), jsonForm(`{"a":1804136409,"b":1}`, testBegan); one != other || one != `{"a":a time,"b":1}` {
		t.Errorf("jsonForm = %s and %s", one, other)
	}
}

// sample is an outcome with one of each thing.
func sample() outcome {
	return outcome{
		Steps: []stepOutcome{{Name: "films/scan", Requests: []string{"GET https://a.example/1 -> 200", "GET https://a.example/2 -> 200"},
			Messages: []string{"topic retained=true {}"}, Tools: []string{"[\"ffprobe\"]"}}},
		Tables: map[string]map[string]map[string]string{"movies": {`"a"`: {"id": `"a"`, "title": `"A"`}, `"b"`: {"id": `"b"`, "title": `"B"`}}},
		Files:  map[string]file{`"a.nfo"`: {Kind: "file", Mode: "-rw-r--r--", Owner: "0:0", Time: "x", Content: "1 bytes: a"}},
	}
}

func TestCompareNamesEachDifference(t *testing.T) {
	for kind, change := range map[string]func(*outcome){
		"exit codes":        func(o *outcome) { o.Steps[0].Code = 1 },
		"containers":        func(o *outcome) { o.Steps = nil },
		"requests":          func(o *outcome) { o.Steps[0].Requests = o.Steps[0].Requests[1:] },
		"order of requests": func(o *outcome) { slices.Reverse(o.Steps[0].Requests) },
		"messages on the bus": func(o *outcome) {
			o.Steps[0].Messages = append(o.Steps[0].Messages, "other retained=false 1")
		},
		"calls of a tool": func(o *outcome) { o.Steps[0].Tools = append(o.Steps[0].Tools, "[\"ffmpeg\"]") },
		"rows of movies":  func(o *outcome) { delete(o.Tables["movies"], `"a"`) },
		"movies.title":    func(o *outcome) { o.Tables["movies"][`"a"`]["title"] = `"a"` },
		"files":           func(o *outcome) { o.Files[`"b.nfo"`] = file{Kind: "file"} },
		"kinds of files":  func(o *outcome) { o.changeFile(func(f *file) { f.Kind = "link" }) },
		"modes of files":  func(o *outcome) { o.changeFile(func(f *file) { f.Mode = "-rw-------" }) },
		"owners of files": func(o *outcome) { o.changeFile(func(f *file) { f.Owner = "1:1" }) },
		"times of files":  func(o *outcome) { o.changeFile(func(f *file) { f.Time = "y" }) },
		"bytes of files":  func(o *outcome) { o.changeFile(func(f *file) { f.Content = "1 bytes: b" }) },
	} {
		t.Run(kind, func(t *testing.T) {
			other := sample()
			change(&other)
			found := compare(sample(), other)
			if len(found) != 1 || found[0].Kind != kind {
				t.Errorf("compare = %+v, want one difference of the kind %q", found, kind)
			}
		})
	}
}

func TestAnItemThatOneSideLacksIsOneDifference(t *testing.T) {
	want := []string{"missing/0 retained=true a", "missing/1 retained=true b", "missing/2 retained=true c"}
	for name, test := range map[string]struct {
		got  []string
		kind string
	}{
		"one item less": {[]string{"missing/0 retained=true a", "missing/1 retained=true c"}, "messages on the bus"},
		"another order": {[]string{"missing/0 retained=true b", "missing/1 retained=true a", "missing/2 retained=true c"}, "order of messages on the bus"},
	} {
		t.Run(name, func(t *testing.T) {
			found := compareLists("messages on the bus", "films/close", inSequence(want), inSequence(test.got))
			if len(found) != 1 || found[0].Kind != test.kind {
				t.Errorf("compareLists = %+v, want one difference of the kind %q", found, test.kind)
			}
		})
	}
}

func TestTheOrderIsComparedWhereALineIsMissing(t *testing.T) {
	found := compareLists("requests", "films/nfo", []string{"a", "b", "c", "a"}, []string{"c", "a", "a"})
	if len(found) != 2 || found[0].Kind != "order of requests" || found[1].Want != "b" {
		t.Errorf("compareLists = %+v, want the order and the missing line", found)
	}
}

func (o *outcome) changeFile(change func(*file)) {
	held := o.Files[`"a.nfo"`]
	change(&held)
	o.Files[`"a.nfo"`] = held
}

func TestEqualOutcomesHaveNoDifference(t *testing.T) {
	if found := compare(sample(), sample()); len(found) != 0 {
		t.Errorf("compare = %+v, want none", found)
	}
}

func TestAFileThatIsWrittenAgainIsAChange(t *testing.T) {
	before, after := sample(), sample()
	after.changeFile(func(f *file) { f.exact = testBegan })
	if found := changes(before, after); len(found) != 1 || found[0].Kind != "files written again" {
		t.Errorf("changes = %+v, want the file", found)
	}
}

func TestReportShowsWhereTwoLongTextsDiffer(t *testing.T) {
	long := strings.Repeat("a", 1000)
	var out bytes.Buffer
	report(&out, []difference{{"movies.body", "x", long + "one", long + "two"}, {"movies.body", "y", "1", "2"}}, 1)
	for _, want := range []string{"movies.body: 2", "aone", "atwo", "and 1 more"} {
		if !strings.Contains(out.String(), want) {
			t.Errorf("the report has no %q:\n%s", want, out.String())
		}
	}
}

func TestARecordingHasOnlyWhatTheRunChanged(t *testing.T) {
	library, after := sample(), sample()
	library.Files[`"gone"`] = file{Kind: "file"}
	after.Files[`"new"`] = file{Kind: "file"}
	got := after.since(library).Files
	if names := slices.Sorted(maps.Keys(got)); !slices.Equal(names, []string{`"gone"`, `"new"`}) || got[`"gone"`].Kind != "removed" {
		t.Errorf("since = %v, want the new file and the removed one", got)
	}
}

func TestAFileThatOnlyTheRecordedProgramChangedIsComparedAsTheLibraryHasIt(t *testing.T) {
	library := outcome{Files: map[string]file{"a": {Kind: "file", Content: "old"}, "b": {Kind: "file"}}}
	want := outcome{Files: map[string]file{"a": {Kind: "file", Content: "new"}}}
	found := compare(want, outcome{Files: map[string]file{}}.unchangedIn(library, want))
	if len(found) != 1 || found[0].Kind != "bytes of files" {
		t.Errorf("compare = %+v, want the bytes of one file", found)
	}
}

func TestARecordingIsReadAsItWasWritten(t *testing.T) {
	made := recording{First: sample(), Again: sample().later(), Cleanup: sample()}
	made.First.changeFile(func(f *file) { f.Time, f.Content = inThisRun, strings.Repeat("long ", 200) })
	made.First = made.First.shortened()
	made.Again.Tables["movies"][`"a"`]["title"] = `"another"`
	delete(made.Again.Tables["movies"], `"b"`)
	made.Again.Files[`"new"`] = file{Kind: "file"}
	made.Cleanup.Tables["movies"] = nil
	delete(made.Cleanup.Files, `"a.nfo"`)
	path := t.TempDir() + "/recording.json.gz"
	if err := writeRecording(path, made); err != nil {
		t.Fatal(err)
	}
	held, err := readRecording(path)
	if err != nil {
		t.Fatal(err)
	}
	for name, pair := range map[string][2]outcome{"first": {made.First, held.First}, "again": {made.Again, held.Again}, "cleanup": {made.Cleanup, held.Cleanup}} {
		if found := compare(pair[0], pair[1]); len(found) != 0 {
			t.Errorf("the %s run of the recording differs: %+v", name, found)
		}
	}
}

func TestAShortenedTextKeepsTheDifference(t *testing.T) {
	one, other := sample(), sample()
	one.changeFile(func(f *file) { f.Content = strings.Repeat("a", 5000) + "x" })
	other.changeFile(func(f *file) { f.Content = strings.Repeat("a", 5000) + "y" })
	if found := compare(one.shortened(), other.shortened()); len(found) != 1 || found[0].Kind != "bytes of files" {
		t.Errorf("compare = %+v, want the file", found)
	}
}

func TestAFailedPhaseIsADifferenceWithItsLog(t *testing.T) {
	want := outcome{Steps: []stepOutcome{{Name: "films/arrival"}}}
	got := outcome{Steps: []stepOutcome{{Name: "films/arrival", Failure: "no volume", used: ended{Output: "started\nno volume\n"}}}}
	if found := compare(want, got); len(found) != 1 || found[0].Kind != "failures of a phase" {
		t.Errorf("compare = %+v, want the failure", found)
	}
	var out bytes.Buffer
	if !reportStopped(&out, want.Steps, got.Steps) || !strings.Contains(out.String(), "    started\n    no volume\n") {
		t.Errorf("reportStopped wrote %q, want the end of the log", out.String())
	}
}
