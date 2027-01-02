package main

import (
	"bytes"
	"strings"
	"testing"
)

var leftOut = intended{Kind: "rows of movies", Where: `"a"`, Candidate: "(nothing)", Containers: []string{"films/scan", "films/arrival"}, Reason: "a name that isn't UTF-8"}

func TestOnlyTheExactDifferenceIsIntended(t *testing.T) {
	a := allowedBy([]intended{leftOut}, []string{"films/scan"}, true)
	found := []difference{{"rows of movies", `"a"`, "x", "(nothing)"}, {"rows of movies", `"a"`, "x", "y"}, {"rows of movies", `"b"`, "x", "(nothing)"}, {"movies.title", `"a"`, "x", "(nothing)"}}
	if got := a.rest(found); len(got) != 3 {
		t.Errorf("rest = %+v, want the other three", got)
	}
}

func TestAnEntryCountsForTheContainersThatItNames(t *testing.T) {
	for name, test := range map[string]struct {
		ran            []string
		complete       bool
		list, required int
	}{
		"none of them":       {[]string{"films/nfo"}, true, 0, 0},
		"one of them":        {[]string{"films/scan"}, true, 1, 0},
		"all of them":        {[]string{"films/scan", "films/arrival"}, true, 1, 1},
		"in another library": {[]string{"films/scan", "films/arrival"}, false, 1, 0},
	} {
		t.Run(name, func(t *testing.T) {
			a := allowedBy([]intended{leftOut}, test.ran, test.complete)
			if len(a.list) != test.list || len(a.required) != test.required {
				t.Errorf("allowedBy = %+v, want %d entries, %d of them required", a, test.list, test.required)
			}
		})
	}
}

func TestAnEntryThatIsGoneIsReported(t *testing.T) {
	var out bytes.Buffer
	a := allowedBy([]intended{leftOut}, leftOut.Containers, true)
	if a.gone(&out, nil) != 1 || !strings.Contains(out.String(), `rows of movies: "a"`) {
		t.Errorf("gone wrote %q, want the entry", out.String())
	}
	if a.gone(&out, []difference{{"rows of movies", `"a"`, "x", "(nothing)"}}) != 0 {
		t.Error("gone reports an entry that is there")
	}
}

func TestTheListOfTheRepositoryIsComplete(t *testing.T) {
	if _, err := readIntended(intendedText); err != nil {
		t.Error(err)
	}
	if _, err := readIntended([]byte(`[{"kind":"files","where":"\"a\"","containers":["films/nfo"]}]`)); err == nil {
		t.Error("an entry with no reason is accepted")
	}
}
